package campaign

// Retry a unit: a failed unit, or one that ended without a
// result, runs once more. Like steering it is an event
// appended to the campaign's log, which the runner that drives the
// campaign applies at its next step; a campaign that has ended needs a
// runner started, which is the caller's.

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pool"
)

// HollowNote is what the agent of a unit that ended without a result
// reads on its next attempt when no note was given.
const HollowNote = "Your previous attempt ended without writing summary.md. Write your answer there before you finish."

// FeedFile keeps, in a campaign's dir, the discoveries it had when it
// ended, so its view needs nothing from Modal afterwards.
const FeedFile = "feed.json"

// KeptFeed is the discoveries campaign id kept when it ended; none for a
// campaign from before lattice kept them, or one that has not ended.
func KeptFeed(home, id string) []pool.Discovery {
	b, err := os.ReadFile(filepath.Join(Dir(home, id), FeedFile))
	if err != nil {
		return nil
	}
	var ds []pool.Discovery
	if json.Unmarshal(b, &ds) != nil {
		return nil
	}
	for i := range ds {
		if ds[i].ID == "" { // kept before records had ids
			ds[i].ID = strings.TrimSuffix(pool.FeedName(ds[i].Agent, ds[i].At), ".json")
		}
	}
	return ds
}

// RetryRequest is which units of a campaign to run again: those named,
// and with Hollow or Failed every such unit. Force also runs a done unit
// that left a result. Note, when set, is added to each unit's steer file.
type RetryRequest struct {
	Units          []string
	Hollow, Failed bool
	Force          bool
	Note           string
}

// Requeued is a unit queued again, and the attempt it runs next.
type Requeued struct {
	Unit    string
	Attempt int
}

// NoteFunc adds each unit's note (by unit) to its steer file, where its
// next attempt reads it: LocalSteer, and the unit's folder on the volume.
type NoteFunc func(notes map[string]string) error

// LocalSteer adds note to unit's steer file in the laptop's copy of the
// campaign, which a local attempt reads.
func LocalSteer(home, id, unit, note string) error {
	path := SteerPath(LocalRoot(home, id), id, unit)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("steer: %w", err)
	}
	return AppendSteer(path, note)
}

// WriteNotes adds notes (by unit) to the units' steer files on this
// laptop and, through volume when it is not nil, in their folders on the
// volume: the next attempt may run on either, whichever ran the last.
func WriteNotes(home, id string, notes map[string]string, volume func(path, note string) error) error {
	units := slices.Sorted(maps.Keys(notes))
	for _, u := range units {
		if err := LocalSteer(home, id, u, notes[u]); err != nil {
			return err
		}
	}
	if volume == nil {
		return nil
	}
	for _, u := range units {
		if err := volume(SteerPath(pool.Root, id, u), notes[u]); err != nil {
			return err
		}
	}
	return nil
}

// Refused is a named unit a retry left out, and why.
type Refused struct{ Unit, Why string }

// Retry queues the units req names again: their notes are written through
// note first, then one EvRetry each is appended. Nothing is appended when
// a named unit cannot run again, or the notes fail.
func Retry(home, id string, req RetryRequest, note NoteFunc, now time.Time) ([]Requeued, *State, error) {
	q, _, st, err := requeue(home, id, req, false, note, now)
	return q, st, err
}

// requeue is Retry; partial, the named units that cannot run again are
// left out and returned with why, where Retry refuses the whole request.
func requeue(home, id string, req RetryRequest, partial bool, note NoteFunc, now time.Time) ([]Requeued, []Refused, *State, error) {
	s, log, err := Load(home, id)
	if err != nil {
		return nil, nil, nil, err
	}
	evs, err := log.Read()
	if err != nil {
		return nil, nil, nil, err
	}
	st := Replay(s, evs)
	switch {
	case st.Stopped:
		return nil, nil, st, fmt.Errorf("campaign %s was stopped, and a stopped campaign starts nothing again; run its file again under a new id", id)
	case st.BudgetStop:
		return nil, nil, st, fmt.Errorf("campaign %s stopped at its budget ($%.2f of $%.2f); a retry could not start", id, st.SpentUSD, s.Budget)
	}
	hollow := hollowUnits(home, id, s, st)
	units, refused, err := pick(s, st, req, hollow, partial)
	if err != nil {
		return nil, refused, st, err
	}
	var out []Requeued
	var add []Event
	notes := map[string]string{}
	for _, u := range units {
		text := strings.TrimSpace(req.Note)
		if text == "" && hollow[u] {
			text = HollowNote
		}
		if text != "" {
			notes[u] = SteerNote(text, now)
		}
		add = append(add, Event{At: now.UTC(), Ev: EvRetry, Unit: u})
		out = append(out, Requeued{Unit: u, Attempt: st.Units[u].Attempts + 1})
	}
	if len(notes) > 0 && note != nil {
		if err := note(notes); err != nil {
			return nil, refused, st, fmt.Errorf("retry notes: %w", err)
		}
	}
	if err := log.Append(add...); err != nil {
		return nil, refused, st, err
	}
	for _, e := range add {
		st.Apply(e)
	}
	return out, refused, st, nil
}

// pick is the units req asks for, in file order, or why one named cannot
// run again; partial, such a unit is left out and returned with why.
func pick(s Spec, st *State, req RetryRequest, hollow map[string]bool, partial bool) ([]string, []Refused, error) {
	want := map[string]bool{}
	var refused []Refused
	for _, u := range req.Units {
		us, ok := st.Units[u]
		err := fmt.Errorf("no unit %s in this campaign", u)
		if ok {
			err = retryable(u, us, hollow[u], req.Force)
		}
		switch {
		case err == nil:
			want[u] = true
		case partial:
			refused = append(refused, Refused{Unit: u, Why: err.Error()})
		default:
			return nil, nil, err
		}
	}
	for u, us := range st.Units {
		if req.Failed && us.State == Failed || req.Hollow && hollow[u] {
			want[u] = true
		}
	}
	if len(want) == 0 {
		if len(refused) > 0 {
			return nil, refused, errors.New(refused[0].Why)
		}
		return nil, nil, errors.New(noneToRetry(req))
	}
	var out []string
	for _, u := range s.Units {
		if want[u.ID] {
			out = append(out, u.ID)
		}
	}
	return out, refused, nil
}

// retryable says why unit us cannot run again, or nil.
func retryable(unit string, us UnitState, hollow, force bool) error {
	switch {
	case us.State == Failed, hollow, us.State == Done && force:
		return nil
	case us.State == Done:
		return fmt.Errorf("unit %s is done and left a result; it runs again only when forced (lattice campaign retry --force)", unit)
	case us.State == Pending:
		return fmt.Errorf("unit %s is pending: it runs when a slot is free", unit)
	}
	return fmt.Errorf("unit %s is %s; only a failed unit or one that ended without a result runs again", unit, us.State)
}

func noneToRetry(req RetryRequest) string {
	switch {
	case req.Hollow && req.Failed:
		return "no unit failed or ended without a result"
	case req.Hollow:
		return "no unit ended without a result"
	case req.Failed:
		return "no unit failed"
	}
	return "name units, or --hollow or --failed"
}

// hollowUnits are the units that ended done without an answer
// and filed no finding that stands. A unit is judged by its latest
// attempt: what its pod saw as it ended (NoAnswer), when its done event
// says (Checked). The results on this machine say only for a unit that
// ended before lattice recorded that: after a retry they still hold the
// earlier attempt's files until results come home again.
// Findings are the ones the campaign kept when it ended: a running
// campaign's are on its hub, which a retry does not ask.
func hollowUnits(home, id string, s Spec, st *State) map[string]bool {
	found := map[string]bool{}
	for _, f := range FoldFeed(st, KeptFeed(home, id)) {
		if f.Status == findings.Open {
			found[f.Unit] = true
		}
	}
	out := map[string]bool{}
	for _, u := range s.Units {
		us := st.Units[u.ID]
		if us.State != Done || found[u.ID] {
			continue
		}
		if us.NoAnswer || !us.Checked && CameHomeEmpty(filepath.Join(ResultsDir(home, id), u.ID)) {
			out[u.ID] = true
		}
	}
	return out
}

// CameHomeEmpty says a unit's results are on this machine, in dir, and
// hold no answer of its own.
func CameHomeEmpty(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir() && !HasAnswer(dir)
}

// retry is EvRetry's fold: the unit is pending again, and its allowance
// grows so that a unit out of retries runs once more. Fails stays, so a
// later success reads as recovered.
func (st *State) retry(unit string, us *UnitState) {
	if st.retries == nil {
		st.retries = map[string]int{}
	}
	us.State, us.NoAnswer = Pending, false
	st.retries[unit] = max(st.retries[unit], us.Fails)
	st.checks = true // a retry is newer than the done event's no_answer
}

// RetryLines is Retry, said: a line for each unit queued again, then what
// takes them up; start says a runner must be started for them.
func RetryLines(home, id string, req RetryRequest, note NoteFunc, now time.Time) (text string, start bool, err error) {
	q, st, err := Retry(home, id, req, note, now)
	if err != nil {
		return "", false, err
	}
	start, line := retryRunner(home, id, st)
	return retryText(q) + "\n" + line, start, nil
}

// RetryGroup is Retry for the units one line of the grid stands for, said
// in one line: "70 units queued again". Some may have moved on since the
// line was drawn; those are left out and counted with the first one's
// reason, "68 units queued again, 2 could not be: <why>", and only when
// none can run again is the request refused. A paused campaign says what
// starts them. start says a runner must be started for them.
func RetryGroup(home, id string, units []string, text string, note NoteFunc, now time.Time) (line string, start bool, err error) {
	q, refused, st, err := requeue(home, id, RetryRequest{Units: units, Note: text}, true, note, now)
	if err != nil {
		return "", false, err
	}
	line = unitsWord(len(q)) + " queued again"
	if len(refused) > 0 {
		line += fmt.Sprintf(", %d could not be: %s", len(refused), refused[0].Why)
	}
	start, runner := retryRunner(home, id, st)
	if st.Paused {
		line += "; " + runner
	}
	return line, start, nil
}

// unitsWord is "1 unit" or "70 units".
func unitsWord(n int) string {
	if n == 1 {
		return "1 unit"
	}
	return fmt.Sprintf("%d units", n)
}

// retryText is one line a unit queued again.
func retryText(q []Requeued) string {
	lines := make([]string, len(q))
	for i, r := range q {
		lines[i] = fmt.Sprintf("%s: queued again (attempt %d)", r.Unit, r.Attempt)
	}
	return strings.Join(lines, "\n")
}

// retryRunner says what takes the retried units up: the runner that
// drives campaign id, or none while it is paused; start is true when a
// runner must be started for them.
func retryRunner(home, id string, st *State) (start bool, line string) {
	alive := RunnerAlive(home, id)
	switch {
	case alive && st.Paused:
		return false, fmt.Sprintf("campaign %s is paused: they start once it is resumed", id)
	case alive:
		return false, fmt.Sprintf("a runner drives campaign %s: they start at its next step", id)
	case st.Paused:
		return false, fmt.Sprintf("campaign %s is paused and no runner drives it: resume it to start them", id)
	}
	return true, fmt.Sprintf("no runner drives campaign %s: starting one", id)
}

// RetryUnitsArg reads the MCP form of which units to retry: unit ids,
// "hollow" or "failed", separated by spaces or commas.
func RetryUnitsArg(arg string) RetryRequest {
	var req RetryRequest
	for _, f := range strings.FieldsFunc(arg, func(r rune) bool { return r == ',' || r == ' ' }) {
		switch f {
		case "hollow":
			req.Hollow = true
		case "failed":
			req.Failed = true
		default:
			if !slices.Contains(req.Units, f) {
				req.Units = append(req.Units, f)
			}
		}
	}
	return req
}
