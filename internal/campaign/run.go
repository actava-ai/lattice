package campaign

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/pool"
)

// Pool is what the runner needs from a pool: poolctl on Modal, a fake in
// tests. Boxes are lattice's names for worker pods.
type Pool interface {
	Index(ctx context.Context) ([]pool.Status, error)
	// IndexFresh is Index on a view of the pool read anew, whatever Index
	// read a moment ago: the second look before an attempt counts as never
	// started (heal.go).
	IndexFresh(ctx context.Context) ([]pool.Status, error)
	Ready() map[string]time.Time // boxes whose pod has written its file
	Live(box string) bool
	Workers() map[string]int // this campaign's worker boxes and their slots
	// Mem is each box's memory as its pod last reported it.
	Mem() map[string]pool.Mem
	// StartWorkers starts n worker pods of up to slots agents, each
	// expected to need agentMiB.
	StartWorkers(ctx context.Context, first, n, slots, agentMiB int) ([]string, error)
	// Assign starts agents in box. With reload, it first refreshes the box's
	// view of the volume: a long-lived worker pod does not see what other
	// pods wrote, and a unit with needs must read their output.
	Assign(ctx context.Context, box string, agents []pool.Agent, reload bool) error
	RemoveBoxes(ctx context.Context, boxes []string) (int, error)
	// StopAgent ends one attempt in box, leaving its other agents running:
	// a duplicate of a unit's current attempt (heal.go).
	StopAgent(ctx context.Context, box, agent string) error
	RouteMail(ctx context.Context) error
	// Sync is one round of the shared workspace: refresh the
	// given boxes' view of the volume, and move the laptop's files both
	// ways. It runs once a pool.SyncEvery.
	Sync(ctx context.Context, boxes []string) error
	// Publish puts on the volume what only the laptop writes for the
	// campaign: units (runs/<id>/units.json) and, with records,
	// its change records. The pool skips what has not changed.
	Publish(ctx context.Context, units []byte, records bool) error
}

// assignParallel is how many worker pods are assigned to at once.
const assignParallel = 16

// Runner drives one campaign: observe the pool, record what ended, start
// what is ready in free slots, start worker pods when slots run short.
type Runner struct {
	ID      string
	Spec    Spec
	Log     Log
	Pool    Pool
	Slots   int // agents per worker pod at most; memory decides below it
	MaxPods int
	// PodMiB is a worker pod's memory, AgentMiB the expected size of an
	// agent until the campaign has measured its own; zero leaves
	// memory out and Slots alone decides.
	PodMiB, AgentMiB int
	// LocalRoot is the laptop's stand-in for the volume, where the local
	// box's units read and write.
	LocalRoot string
	// UnitsLocal is where a worker pod's units keep their own folders when
	// the pool's volume cannot rename: pool.LocalUnits, mirrored
	// to the volume by the pod. Empty: on the volume.
	UnitsLocal string
	// MaxRunning caps attempts running at once (0: none): a login's own
	// limit, below what rate limits teach (ratelimit.go).
	MaxRunning int
	// Accounts spreads goal units over the user's Claude accounts, and
	// AccountsHome is where their shared parks are and where
	// units' quota readings are kept; nil Accounts runs every
	// cell under the box's own login.
	Accounts     *accounts.Balancer
	AccountsHome string
	// Ships says whether a worker pod may run a cell under account a now
	// (accounts.Shippable); nil ships all. The local box takes any.
	Ships func(a accounts.Account) bool
	// Stale says whether worker box lacks the account secrets pods get
	// now (an account added or signed in again since it started): it takes
	// no new attempts and stops once idle (stale.go). Nil: none is.
	Stale   func(box string) bool
	OnStall func(unit, text string) // hears of a unit stalled between turns, once an attempt (stall.go)
	// Report, when set, sends the campaign's owner a report through the
	// campaign report mail: state is the mail's ("progress",
	// "blocked"). Findings, when set, reads the campaign's discoveries for
	// a wave's digest.
	Report   func(state, text string)
	Findings func(ctx context.Context) ([]pool.Discovery, error)
	// Deadline is when the provider ends the campaign's sandboxes (E2B
	// Hobby's hour, hour.go); zero is never.
	Deadline Deadline
	Now      func() time.Time
	Out      io.Writer

	st      *State
	seen    int64 // log bytes checked for a stop from another process
	podSeq  int
	lastOut string
	peaks   map[string]int // finished agents' peak memory, MiB
	holds   map[string]int // running agents' memory now, MiB
	// idleSince is when each worker pod last ran nothing (reap.go).
	idleSince map[string]time.Time
	synced    time.Time // the last sync round (sync.go)
	published []byte    // the units file the pool last took (sync.go)
	pubFailed time.Time // when a publish last failed (sync.go)
	// cap is how many attempts may run at once after a rate limit; 0 is no
	// cap (ratelimit.go).
	cap int
	// poolMax is the pool's MaxRunning, kept while a campaign's ceiling
	// (`lattice campaign scale`) overrides it (ceilingOn).
	poolMax   int
	ceilingOn bool
	// readErr is the pool read that failed last step, if it did; strays
	// are the duplicate attempts asked to stop (heal.go).
	readErr string
	strays  map[string]bool
	w       *watcher // the watch over the running campaign (watch.go)
	// quotaAt is when the reading last kept under each account was taken
	// (quota.go).
	quotaAt map[string]time.Time
}

// Load replays the log; call it once before Step.
func (r *Runner) Load() error {
	evs, seen, err := r.Log.ReadWithOffset()
	if err != nil {
		return err
	}
	// Control events written after this read are the next step's: seen is
	// where this read stopped, so none falls between the two.
	r.st, r.seen = Replay(r.Spec, evs), seen
	r.applyCeiling()
	if r.Now == nil {
		r.Now = time.Now
	}
	if r.Out == nil {
		r.Out = io.Discard
	}
	r.w = newWatcher(r.Spec, r.st, evs, r.Now())
	r.Slots = max(r.Slots, 1)
	r.MaxPods = max(r.MaxPods, 1)
	return nil
}

// State is the campaign as the runner sees it now.
func (r *Runner) State() *State { return r.st }

func (r *Runner) record(evs ...Event) error {
	if len(evs) == 0 {
		return nil
	}
	if err := r.Log.Append(evs...); err != nil {
		return err
	}
	for _, e := range evs {
		r.st.Apply(e)
	}
	return nil
}

// Step runs one round. It reports whether the campaign has finished.
func (r *Runner) Step(ctx context.Context) (bool, error) {
	defer r.publish(ctx, false)
	r.beat()
	if err := r.control(); err != nil {
		return false, err
	}
	if err := r.liftTimeUp(); err != nil {
		return false, err
	}
	if Finished(r.st) {
		return true, nil
	}
	sts, err := r.Pool.Index(ctx)
	if r.readFailed(err) {
		// No unit ends on a failed read; the next step reads again. The
		// deadline needs no read: past its cut, what runs is stopped now,
		// as the hub's reads fail when its sandboxes are near their end.
		if err := r.deadline(ctx, r.Now().UTC()); err != nil {
			return false, err
		}
		return Finished(r.st), nil
	}
	r.learn(sts)
	now, by := r.Now().UTC(), byAgent(sts)
	r.keepQuota(by)
	ended := r.observe(ctx, by, now)
	r.markRefused(ended, now)
	if err := r.record(ended...); err != nil {
		return false, err
	}
	r.throttle(ended, now)
	r.reportStalls(by, now)
	if err := r.watch(ctx, by, ended, now); err != nil {
		return false, err
	}
	r.stopStrays(ctx, sts)
	if err := r.deadline(ctx, now); err != nil {
		return false, err
	}
	// Before the schedule: a unit that combines others reloads its box on
	// Assign, and must find their units.json entries Done by then.
	r.publish(ctx, false)
	if Finished(r.st) {
		return true, nil
	}
	if err := r.schedule(ctx, now); err != nil {
		return false, err
	}
	if err := r.reap(ctx, now); err != nil {
		fmt.Fprintln(r.Out, "lattice campaign: stop idle worker pods:", err)
	}
	if err := r.sync(ctx, now); err != nil {
		fmt.Fprintln(r.Out, "lattice campaign: sync the shared workspace:", err)
	}
	if err := r.Pool.RouteMail(ctx); err != nil {
		return false, fmt.Errorf("route mail: %w", err)
	}
	r.progress()
	return Finished(r.st), nil
}

// control applies what `lattice campaign stop|pause|resume|scale` appended
// from their own process since the last step; without it the
// runner would keep retrying units on new pods after a stop (techstocks).
func (r *Runner) control() error {
	evs, seen, err := r.Log.ControlAfter(r.seen)
	if err != nil {
		return err
	}
	r.seen = seen
	for _, e := range evs {
		r.st.Apply(e)
	}
	r.applyCeiling()
	return nil
}

// applyCeiling makes the campaign's ceiling, when it has one, the cap on
// attempts running at once in place of the pool's.
func (r *Runner) applyCeiling() {
	switch {
	case r.st.Ceiling > 0:
		if !r.ceilingOn {
			r.poolMax, r.ceilingOn = r.MaxRunning, true
		}
		r.MaxRunning = r.st.Ceiling
	case r.ceilingOn:
		r.MaxRunning, r.ceilingOn = r.poolMax, false
	}
}

func (r *Runner) schedule(ctx context.Context, now time.Time) error {
	skip, start := Next(r.Spec, r.st, len(r.Spec.Units))
	var evs []Event
	for _, u := range skip {
		evs = append(evs, Event{At: now, Ev: EvSkipped, Unit: u, Note: "a unit it depends on failed"})
	}
	if err := r.record(evs...); err != nil {
		return err
	}
	n := Affordable(r.Spec, r.st, start)
	if n == 0 && len(start) > 0 && Counts(r.st)[Running] == 0 {
		return r.record(Event{At: now, Ev: EvBudget, Note: fmt.Sprintf("spent $%.2f of $%.2f; the next unit would pass it", r.st.SpentUSD, r.Spec.Budget)})
	}
	start = start[:n]
	if room := r.room(); room >= 0 && room < len(start) {
		start = start[:room] // rate limits (ratelimit.go)
	}
	start = r.withAccounts(start, now)
	if len(start) == 0 {
		return nil
	}
	free, pending := r.capacity()
	if err := r.grow(ctx, start, free, pending); err != nil {
		fmt.Fprintln(r.Out, "lattice campaign: start worker pods:", err)
	}
	return r.assign(ctx, start, free, now)
}

// assign fills free slots in box order and records each attempt started.
func (r *Runner) assign(ctx context.Context, start []Unit, free map[string]int, now time.Time) error {
	batches := map[string][]pool.Agent{}
	reload := map[string]bool{}
	forced := false
	boxes := placeOrder(free)
	left := maps.Clone(free)
	busy := r.accountsBusy()
	for _, u := range start {
		box := ""
		for _, b := range boxes {
			// A unit that combines others' output may run anywhere: the
			// local box pulls its inputs down before it starts.
			if left[b] > 0 {
				box = b
				break
			}
		}
		if box == "" {
			continue
		}
		var acct *accounts.Account
		if prov := accounts.ProviderOf(u.Tool); r.Accounts != nil && u.Goal != "" && r.Accounts.Has(prov) {
			a, ok := r.pickAccount(busy, now, r.st.Units[u.ID], func(a accounts.Account) bool {
				return a.Provider() == prov && (box == LocalBox || r.Ships == nil || r.Ships(a))
			})
			if !ok {
				continue // its accounts are parked or full here: it waits
			}
			busy[a.Name]++
			acct = &a
		}
		left[box]--
		batches[box] = append(batches[box], r.UnitAgent(u, r.st.Units[u.ID].Attempts+1, box, acct))
		// A retry sees its earlier attempts' findings only if its box reloads
		// the volume (short ids count a unit's findings, R34); the laptop's
		// own records of a local attempt reach the volume by a forced publish.
		prev := r.st.Units[u.ID]
		reload[box] = reload[box] || len(u.Needs) > 0 || prev.Attempts > 0
		forced = forced || (prev.Attempts > 0 && prev.Box == LocalBox)
	}
	if forced {
		r.publish(ctx, true)
	}
	var (
		mu   sync.Mutex
		evs  []Event
		errs []error
		wg   sync.WaitGroup
		sem  = make(chan struct{}, assignParallel)
	)
	for box, agents := range batches {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			err := r.Pool.Assign(ctx, box, agents, reload[box])
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			for _, a := range agents {
				evs = append(evs, Event{At: now, Ev: EvStarted, Unit: a.Unit, Attempt: a.Attempt, Agent: a.Name, Box: box, Account: a.Env["LATTICE_ACCOUNT"]})
			}
		})
	}
	wg.Wait()
	return errors.Join(r.record(evs...), errors.Join(errs...))
}

// LocalBox is the laptop's box: units run there as processes
// under the user's own Claude login, before any worker pod is used.
const LocalBox = "local"

// placeOrder is the boxes to fill, the laptop first: it costs nothing and
// starts at once.
func placeOrder(free map[string]int) []string {
	boxes := slices.Sorted(maps.Keys(free))
	if i := slices.Index(boxes, LocalBox); i > 0 {
		boxes = append([]string{LocalBox}, slices.Delete(boxes, i, i+1)...)
	}
	return boxes
}

// UnitAgent is the pool agent for one attempt in box: the unit's shell
// line, or a headless Claude (or Codex) on its goal through
// `lattice pod meter`, told where its findings go and how to flag one.
func (r *Runner) UnitAgent(u Unit, attempt int, box string, acct *accounts.Account) pool.Agent {
	a := pool.Agent{Name: AgentName(r.ID, u.ID, attempt), Campaign: r.ID, Unit: u.ID, Attempt: attempt, Peers: boardPeers(u)}
	if u.Cmd != "" {
		a.Argv = []string{"bash", "-lc", u.Cmd}
		return a
	}
	if u.Tool == ToolCodex {
		return r.codexAgent(a, u, box, acct)
	}
	model := u.Model
	if model == "" {
		model = r.Spec.Model
	}
	flags := ""
	if model != "" {
		flags += " --model " + model
	}
	if u.Budget > 0 {
		flags += fmt.Sprintf(" --max-budget-usd %.4f", u.Budget)
	}
	pick := ""
	a.Env = map[string]string{"LATTICE_GOAL": r.Prompt(u, r.rootOf(box))}
	if acct != nil {
		pick = accounts.Shell // its account's secret, into the variable claude reads
		maps.Copy(a.Env, accounts.CellEnv(*acct))
	}
	a.Argv = []string{"bash", "-lc", pick + `set -o pipefail; claude -p "$LATTICE_GOAL" --permission-mode bypassPermissions --output-format stream-json --verbose` + flags + ` | lattice pod meter`}
	return a
}

// codexAgent is a goal unit's attempt on Codex CLI: `codex exec --json`
// without its own sandbox (the box is the sandbox, as Claude's units run
// with bypassPermissions), ignoring the user's Codex config so their MCP
// servers and profiles stay out, through the same meter. Codex reports
// tokens, not dollars, so unit_budget_usd does not cap it.
func (r *Runner) codexAgent(a pool.Agent, u Unit, box string, acct *accounts.Account) pool.Agent {
	flags := ""
	if u.Model != "" {
		flags = " -m " + shellQuote(u.Model)
	}
	a.Env = map[string]string{"LATTICE_GOAL": r.Prompt(u, r.rootOf(box))}
	if acct != nil {
		maps.Copy(a.Env, accounts.CellEnv(*acct))
	}
	a.Argv = []string{"bash", "-lc", accounts.CodexShell + `set -o pipefail; codex exec --json --skip-git-repo-check --ephemeral --ignore-user-config ` +
		`--dangerously-bypass-approvals-and-sandbox` + flags + ` "$LATTICE_GOAL" </dev/null | lattice pod meter`}
	return a
}

// shellQuote quotes s for bash.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// rootOf is where box sees the shared files: the volume in a worker pod,
// LocalRoot on the laptop.
func (r *Runner) rootOf(box string) string {
	if box == LocalBox && r.LocalRoot != "" {
		return r.LocalRoot
	}
	return pool.Root
}

func (r *Runner) progress() {
	c := Counts(r.st)
	line := fmt.Sprintf("%d done · %d running · %d pending · %d failed · $%.2f", c[Done], c[Running], c[Pending], c[Failed], r.st.SpentUSD)
	if line != r.lastOut {
		fmt.Fprintf(r.Out, "%s  campaign %s: %s\n", r.Now().Format("15:04:05"), r.ID, line)
		r.lastOut = line
	}
}

// Finish stops the campaign's worker pods and says how it ended; an error
// when units failed or were skipped.
func (r *Runner) Finish(ctx context.Context) error {
	// The laptop's change records reach the volume only through a forced
	// publish; one made after the last sync would be lost from the kept feed.
	r.publish(ctx, true)
	n, err := r.Pool.RemoveBoxes(ctx, slices.Collect(maps.Keys(r.Pool.Workers())))
	if err != nil {
		return err
	}
	c := Counts(r.st)
	how := "finished"
	switch {
	case r.st.Stopped:
		how = "stopped"
	case r.st.BudgetStop:
		how = "stopped at its budget"
	case r.st.TimeUp != "":
		how = "stopped: " + r.st.TimeUp
	}
	fmt.Fprintf(r.Out, "campaign %s %s: %d done, %d failed, %d skipped, %d pending; $%.2f spent; %d worker pods stopped\n",
		r.ID, how, c[Done], c[Failed], c[Skipped], c[Pending], r.st.SpentUSD, n)
	if r.st.Stopped {
		return nil
	}
	if r.st.TimeUp != "" && c[Pending] > 0 {
		fmt.Fprintf(r.Out, "lattice campaign resume %s runs the %d units left, on new sandboxes\n", r.ID, c[Pending])
	}
	if c[Failed] > 0 || c[Skipped] > 0 {
		return fmt.Errorf("campaign %s: %d failed, %d skipped", r.ID, c[Failed], c[Skipped])
	}
	return nil
}
