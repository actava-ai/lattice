package campaign

// The runner watches a running campaign so its owner need not poll it:
// it stops an attempt past its hard time limit, pauses on the
// file's rules, and tells the owner through the campaign's report mail of
// overtime units, a burst of failures and each wave's end (digest.go).

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

const (
	// BurstWindow is the span a failure burst is counted over, and
	// BurstQuiet how long the next burst report waits after one.
	BurstWindow = 10 * time.Minute
	BurstQuiet  = 30 * time.Minute
	// rateWindow is the attempts a failure share is taken over.
	rateWindow = 10
	// reportLines caps the lines of one report: the rest are counted.
	reportLines = 5
)

// Report states, as the campaign's report mail files them.
const (
	reportProgress = "progress"
	reportBlocked  = "blocked" // the campaign paused itself: the owner decides
)

// attemptEnd is one attempt that ended done or failed (an account's
// refusal is not counted), as the burst and rate rules read them.
type attemptEnd struct {
	at     time.Time
	failed bool
	us     UnitState // its note and account, which Cause reads
}

// watcher is what the runner remembers between steps for its watch.
type watcher struct {
	units    map[string]Unit
	ids      map[string]bool // UnitIDs, which Cause takes out
	overtime map[string]bool // attempts (agents) already reported overtime
	stalled  map[string]bool // attempts whose stall was told (stall.go)
	ends     []attemptEnd    // recent ends, oldest first
	burstAt  time.Time       // the last burst report
	waves    waves
	told     map[string]bool // waves whose digest was sent, or that had ended before this runner
}

// newWatcher starts the watch over a campaign replayed from evs: the ends
// it holds are the log's, what the owner was told once stays told, and a
// wave that had already ended gets no digest.
func newWatcher(s Spec, st *State, evs []Event, now time.Time) *watcher {
	w := &watcher{units: make(map[string]Unit, len(s.Units)), ids: UnitIDs(s), overtime: map[string]bool{}, stalled: map[string]bool{},
		waves: wavesOf(s), told: map[string]bool{}}
	for _, u := range s.Units {
		w.units[u.ID] = u
	}
	for _, e := range evs {
		w.noteEnd(e, st)
		w.noteTold(e)
	}
	w.prune(now)
	for _, name := range w.waves.order {
		w.told[name] = waveEnded(st, w.waves.units[name])
	}
	return w
}

func (w *watcher) noteEnd(e Event, st *State) {
	if e.Ev != EvDone && (e.Ev != EvFailed || e.Refused || e.Cut) {
		return
	}
	w.ends = append(w.ends, attemptEnd{at: e.At, failed: e.Ev == EvFailed, us: UnitState{Note: e.Note, Account: st.Units[e.Unit].Account}})
}

// noteTold takes from the log what the owner was already told (EvTold).
func (w *watcher) noteTold(e Event) {
	if e.Ev != EvTold {
		return
	}
	switch e.Note {
	case toldOvertime:
		w.overtime[e.Agent] = true
	case toldStalled:
		w.stalled[e.Agent] = true
	case toldBurst:
		w.burstAt = e.At
	}
}

// remember writes to the log what the owner was just told once (EvTold),
// after it was sent: a runner that stops between the two tells it once
// more when it starts again, which costs less than never telling it. A log
// that cannot be written costs the same, and is said.
func (r *Runner) remember(told ...Event) {
	if err := r.record(told...); err != nil {
		fmt.Fprintln(r.Out, "lattice campaign: note what was reported (a runner started again may report it once more):", err)
	}
}

// prune keeps the ends the rules can still read: the last rateWindow, and
// any within BurstWindow.
func (w *watcher) prune(now time.Time) {
	keep := max(0, len(w.ends)-rateWindow)
	for keep > 0 && now.Sub(w.ends[keep-1].at) <= BurstWindow {
		keep--
	}
	w.ends = slices.Delete(w.ends, 0, keep)
}

// endsAfter is the ends after t.
func (w *watcher) endsAfter(t time.Time) []attemptEnd {
	i := slices.IndexFunc(w.ends, func(e attemptEnd) bool { return e.at.After(t) })
	if i < 0 {
		return nil
	}
	return w.ends[i:]
}

// watch is the step's watch, after it recorded what ended: time limits,
// overtime, the pause rules, a failure burst and the waves that ended.
func (r *Runner) watch(ctx context.Context, by map[string]pool.Status, ended []Event, now time.Time) error {
	timedOut := r.enforceLimits(ctx, by, now)
	if err := r.record(timedOut...); err != nil {
		return err
	}
	ended = append(slices.Clip(ended), timedOut...)
	for _, e := range ended {
		r.w.noteEnd(e, r.st)
	}
	r.w.prune(now)
	r.reportOvertime(by, now)
	paused, err := r.pauseRules(ended, now)
	if err != nil {
		return err
	}
	r.reportBurst(now, paused)
	r.reportWaves(ctx, now)
	return nil
}

// enforceLimits stops each attempt past its unit's unit_time_max and
// returns it ended failed, "timed out after 3h"; the retry policy applies
// as to any failure. A stop that fails is tried again next step.
func (r *Runner) enforceLimits(ctx context.Context, by map[string]pool.Status, now time.Time) []Event {
	var out []Event
	for _, u := range r.Spec.Units {
		us := r.st.Units[u.ID]
		if us.State != Running || u.TimeMax <= 0 || now.Sub(us.Started) < u.TimeMax {
			continue
		}
		if err := r.Pool.StopAgent(ctx, us.Box, us.Agent); err != nil {
			fmt.Fprintf(r.Out, "lattice campaign: stop %s, past its unit_time_max of %s: %v\n", us.Agent, Span(u.TimeMax), err)
			continue
		}
		if r.strays == nil {
			r.strays = map[string]bool{}
		}
		r.strays[us.Agent] = true // stopped here: not a duplicate for stopStrays
		note := "timed out after " + Span(u.TimeMax)
		fmt.Fprintf(r.Out, "lattice campaign: unit %s %s; stopped %s in %s\n", u.ID, note, us.Agent, us.Box)
		out = append(out, Event{At: now, Ev: EvFailed, Unit: u.ID, Attempt: us.Attempts, Agent: us.Agent, Box: us.Box,
			SpendUSD: by[us.Agent].SpendUSD, Note: note})
	}
	return out
}

// reportOvertime tells the owner, once an attempt, of each unit running
// past its unit_time, with the last line its agent showed.
func (r *Runner) reportOvertime(by map[string]pool.Status, now time.Time) {
	var (
		lines []string
		told  []Event
	)
	n := 0
	for _, u := range r.Spec.Units {
		us := r.st.Units[u.ID]
		ran, over := Overtime(u, us, now)
		if !over || r.w.overtime[us.Agent] {
			continue
		}
		r.w.overtime[us.Agent] = true
		told = append(told, Event{At: now, Ev: EvTold, Unit: u.ID, Attempt: us.Attempts, Agent: us.Agent, Note: toldOvertime})
		if n++; len(lines) == reportLines {
			continue
		}
		line := fmt.Sprintf("overtime: %s running %s of %s", u.ID, Span(ran), Span(u.Time))
		if l := strings.Join(strings.Fields(by[us.Agent].Line), " "); l != "" {
			line += "; " + clipText(l, 160)
		}
		lines = append(lines, line)
	}
	if n > len(lines) {
		lines = append(lines, fmt.Sprintf("and %d more units overtime", n-len(lines)))
	}
	r.tell(reportProgress, lines)
	r.remember(told...)
}

// pauseRules pauses the campaign, as `lattice campaign pause` does, when
// a unit matching pause_on_fail failed out of retries this step, or more
// than pause_on_fail_rate of the last 10 attempts since the last resume
// failed; it reports whether it paused.
func (r *Runner) pauseRules(ended []Event, now time.Time) (bool, error) {
	if r.st.Paused || r.st.Stopped || len(ended) == 0 {
		return false, nil
	}
	why := r.pauseWhy(ended, now)
	if why == "" {
		return false, nil
	}
	if err := r.record(Event{At: now, Ev: EvPaused, Note: why}); err != nil {
		return false, err
	}
	r.tell(reportBlocked, []string{fmt.Sprintf("paused: %s. Running units go on to their end; lattice campaign resume %s starts new ones again", why, r.ID)})
	return true, nil
}

func (r *Runner) pauseWhy(ended []Event, now time.Time) string {
	for _, e := range ended {
		us := r.st.Units[e.Unit]
		if e.Ev != EvFailed || us.State != Failed {
			continue
		}
		if g, ok := r.Spec.Watch.pausesOnFail(r.w.units[e.Unit]); ok {
			return fmt.Sprintf("%s failed out of retries (pause_on_fail %q): %s", e.Unit, g, Cause(us, r.w.ids, now))
		}
	}
	rate := r.Spec.Watch.PauseOnFailRate
	if rate <= 0 {
		return ""
	}
	last := lastN(r.w.endsAfter(r.st.ResumedAt), rateWindow)
	if failed := failedEnds(last); len(last) == rateWindow && float64(len(failed)) > rate*rateWindow {
		return fmt.Sprintf("%d of the last %d attempts failed (pause_on_fail_rate %g): %s", len(failed), rateWindow, rate, r.causes(failed, now))
	}
	return ""
}

// reportBurst tells the owner of a burst of failures since the last burst
// report: fail_burst of them within BurstWindow, or more than half the
// last 10 attempts. After one it keeps quiet for BurstQuiet; a pause this
// step has already said it.
func (r *Runner) reportBurst(now time.Time, paused bool) {
	n := r.Spec.Watch.FailBurst
	if n <= 0 || (!r.w.burstAt.IsZero() && now.Sub(r.w.burstAt) < BurstQuiet) {
		return
	}
	since := r.w.endsAfter(r.w.burstAt)
	recent := failedEnds(slices.DeleteFunc(slices.Clone(since), func(e attemptEnd) bool { return now.Sub(e.at) > BurstWindow }))
	last := lastN(since, rateWindow)
	var text string
	switch failed := failedEnds(last); {
	case len(recent) >= n:
		text = fmt.Sprintf("failure burst: %d attempts failed in the last %s: %s", len(recent), Span(BurstWindow), r.causes(recent, now))
	case len(last) == rateWindow && 2*len(failed) > rateWindow:
		text = fmt.Sprintf("failure burst: %d of the last %d attempts failed: %s", len(failed), rateWindow, r.causes(failed, now))
	default:
		return
	}
	r.w.burstAt = now
	if !paused {
		r.tell(reportProgress, []string{text + fmt.Sprintf(" (next burst report no sooner than %s)", Span(BurstQuiet))})
	}
	r.remember(Event{At: now, Ev: EvTold, Note: toldBurst})
}

// causes groups failed ends by Cause, most first: "4× exit status 1;
// 2× timed out after …", at most three.
func (r *Runner) causes(ends []attemptEnd, now time.Time) string {
	uss := make([]UnitState, len(ends))
	for i, e := range ends {
		uss[i] = e.us
	}
	return topCauses(uss, r.w.ids, now)
}

func topCauses(uss []UnitState, ids map[string]bool, now time.Time) string {
	n := map[string]int{}
	for _, us := range uss {
		n[Cause(us, ids, now)]++
	}
	keys := slices.SortedFunc(maps.Keys(n), func(a, b string) int { return cmp.Or(cmp.Compare(n[b], n[a]), strings.Compare(a, b)) })
	var parts []string
	for _, k := range keys[:min(3, len(keys))] {
		parts = append(parts, fmt.Sprintf("%d× %s", n[k], k))
	}
	if len(keys) > 3 {
		parts = append(parts, fmt.Sprintf("%d other causes", len(keys)-3))
	}
	return strings.Join(parts, "; ")
}

func failedEnds(ends []attemptEnd) []attemptEnd {
	return slices.DeleteFunc(slices.Clone(ends), func(e attemptEnd) bool { return !e.failed })
}

func lastN[T any](s []T, n int) []T { return s[max(0, len(s)-n):] }

// tell sends the owner one report of lines, and prints its first.
func (r *Runner) tell(state string, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(r.Out, "%s  campaign %s: %s\n", r.Now().Format("15:04:05"), r.ID, lines[0])
	if r.Report != nil {
		r.Report(state, strings.Join(lines, "\n"))
	}
}

// clipText cuts s to n runes, with "…".
func clipText(s string, n int) string {
	if rs := []rune(s); len(rs) > n {
		return string(rs[:n-1]) + "…"
	}
	return s
}
