// Package pod is `lattice pod`, the supervisor that runs inside a pool
// sandbox. It starts the sandbox's agents in tmux as
// the agent user, reads their screens, delivers their mail, takes new
// agents from its inbox (a worker pod), and writes one status file for
// all of them to the shared volume. The laptop never runs a process per
// agent; it reads what the pods write.
package pod

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/status"
)

// Defaults for the loop. Idle is how long a screen must stay still before
// a running agent counts as idle; MinWrite spaces out status writes (each
// is a commit of the volume); Heartbeat rewrites an unchanged status so
// the laptop can tell a live pod from a dead one; Captures caps the
// screens read per tick, round-robin, so a pod of 100 agents stays cheap.
const (
	DefaultTick      = 2 * time.Second
	DefaultIdle      = 10 * time.Second
	DefaultMinWrite  = 3 * time.Second
	DefaultHeartbeat = 30 * time.Second
	DefaultCaptures  = 16
	settle           = 4 * time.Second // a still screen this long takes the first prompt
	defaultLinger    = 5 * time.Second // after the last agent ends, before a non-worker pod exits
)

// Pod runs one sandbox's spec.
type Pod struct {
	Spec  pool.Spec
	Root  string // the volume's mount; pool.Root in a sandbox
	Local string // local scratch: inbox and spend files; pool.PodLocal in a sandbox
	Tmux  Launcher
	// Chown hands a path to the agent user; nil leaves ownership alone.
	Chown func(path string) error
	// Owner is the agent user's ids, for what a relay pool's pulls write
	// (relay.go); nil leaves ownership alone.
	Owner    *Owner
	Tick     time.Duration
	Idle     time.Duration
	MinWrite time.Duration
	Beat     time.Duration
	Linger   time.Duration
	Captures int
	Now      func() time.Time
	Log      *slog.Logger
	// Sets are lattice's status patterns (status.Load); an agent whose spec
	// names a set has its screen classified the way the laptop does it.
	Sets status.Sets
	// Gauge reads the box's memory; nil is NewGauge on the
	// spec's memory.
	Gauge *Gauge
	// ReserveMiB is memory the pod never starts an agent into: the sandbox's
	// own processes, or what the laptop's user keeps for themselves.
	ReserveMiB int
	// SyncEvery is how often running cells' work is snapshotted into the
	// shared workspace (snapshot.go); 0 is pool.SyncEvery.
	SyncEvery time.Duration
	// Units holds units' own folders when the volume cannot rename
	// (mirror.go); "" is pool.LocalUnits. Vol is where the mirror writes;
	// nil is the volume at Root.
	Units string
	Vol   volumeWriter

	agents   []*tracked
	byName   map[string]*tracked
	written  time.Time
	seq      int64
	dirty    bool
	rr       int
	mem      pool.Mem
	snapped  time.Time    // the last snapshot
	mirrorRR int          // the unit the next mirror tick starts at
	ends     mirrorBudget // this tick's end copies so far (finalMirror)
	relay    *relayState  // the store's sync on a relay pool (relay.go); nil elsewhere
}

type tracked struct {
	spec     pool.Agent
	st       pool.Status
	screen   string
	moved    time.Time // the screen last changed
	prompted bool
	queued   bool                   // assigned, waiting for memory to start
	sigs     map[string]fileSig     // its working files as last snapshotted
	logSize  int64                  // its step log's size at the last snapshot
	deadAt   time.Time              // its pane was first seen dead with no exit status yet
	missing  bool                   // its session was not listed at the last step (sessionGone)
	mirror   map[string]*mirrorFile // its local unit folder's files; nil: not mirrored
	endHeld  time.Time              // its end first waited for its files to reach the volume
	ending   *ending                // its end as first seen, while finalMirror holds it
}

func (p *Pod) defaults() {
	for _, d := range []struct {
		v   *time.Duration
		def time.Duration
	}{{&p.Tick, DefaultTick}, {&p.Idle, DefaultIdle}, {&p.MinWrite, DefaultMinWrite}, {&p.Beat, DefaultHeartbeat}, {&p.Linger, defaultLinger}} {
		if *d.v == 0 {
			*d.v = d.def
		}
	}
	if p.Captures == 0 {
		p.Captures = DefaultCaptures
	}
	if p.Now == nil {
		p.Now = time.Now
	}
	if p.Log == nil {
		p.Log = slog.Default().With("component", "pod")
	}
	if p.Local == "" {
		p.Local = pool.PodLocal
	}
	if p.Gauge == nil {
		g := NewGauge(p.Spec.MemoryMiB)
		p.Gauge = &g
	}
	if p.ReserveMiB == 0 {
		p.ReserveMiB = pool.DefaultReserveMiB
	}
	if p.SyncEvery == 0 {
		p.SyncEvery = pool.SyncEvery
	}
	if p.Units == "" {
		p.Units = pool.LocalUnits
	}
	p.byName = map[string]*tracked{}
}

// Run starts the spec's agents and supervises them. A worker pod runs
// until ctx ends; any other returns nil once every agent has finished.
func (p *Pod) Run(ctx context.Context) error {
	p.defaults()
	if err := p.prepare(ctx); err != nil {
		return err
	}
	p.relayStart(ctx)   // a relay pod's first pull, before any agent starts
	p.measure(ctx, nil) // the box's memory before the first assignment
	for _, a := range p.Spec.Agents {
		p.start(ctx, a)
	}
	p.flush(true)
	t := time.NewTicker(p.Tick)
	defer t.Stop()
	var allDone time.Time
	for {
		p.drainInbox(ctx)
		all := p.step(ctx)
		p.mirrorAll()
		p.snapshotAll(p.Now())
		p.flush(false)
		p.relayTick(ctx)
		if all && !p.Spec.Worker {
			if allDone.IsZero() {
				allDone = p.Now()
			}
			if p.Now().Sub(allDone) >= p.Linger {
				p.flush(true)
				p.relayEnd(ctx)
				return nil
			}
		}
		select {
		case <-ctx.Done():
			p.flush(true)
			p.relayEnd(ctx)
			return ctx.Err()
		case <-t.C:
		}
	}
}

func (p *Pod) prepare(ctx context.Context) error {
	if err := p.volumeDirs(); err != nil {
		return err
	}
	for _, d := range []string{"inbox", "spend", "logs"} {
		dir := filepath.Join(p.Local, d)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("pod: make %s: %w", dir, err)
		}
		if d != "inbox" {
			if err := p.own(dir); err != nil {
				return err
			}
		}
	}
	if err := p.Tmux.Boot(ctx); err != nil {
		return fmt.Errorf("pod: start tmux: %w", err)
	}
	return nil
}

// start launches one agent; a name already in this pod is ignored.
func (p *Pod) start(ctx context.Context, a pool.Agent) {
	if _, dup := p.byName[a.Name]; dup {
		p.Log.Warn("agent already in this pod", "agent", a.Name)
		return
	}
	now := p.Now()
	tr := &tracked{spec: a, moved: now, queued: true, st: pool.Status{
		Name: a.Name, Pool: p.Spec.Pool, Sandbox: p.Spec.Sandbox, State: pool.Starting, Since: now, Updated: now,
		Campaign: a.Campaign, Unit: a.Unit, Attempt: a.Attempt,
	}}
	p.agents = append(p.agents, tr)
	p.byName[a.Name] = tr
	p.dirty = true
	if !p.fits() { // it is queued, so fits does not count it against itself
		tr.st.Line = "waiting for memory in this box"
		return
	}
	p.run(ctx, tr)
}

// run launches a tracked agent.
func (p *Pod) run(ctx context.Context, tr *tracked) {
	tr.queued = false
	if err := p.launch(ctx, tr); err != nil {
		p.Log.Error("start agent", "agent", tr.spec.Name, "err", err)
		code := -1
		tr.st.State, tr.st.Exit, tr.st.Line = pool.Failed, &code, "start failed: "+err.Error()
	}
}

func (p *Pod) launch(ctx context.Context, tr *tracked) error {
	a := tr.spec
	dir := a.Dir
	if dir == "" {
		dir = pool.WorkDir(a.Name)
	}
	if err := p.mkdirOwned(dir); err != nil {
		return err
	}
	env := map[string]string{
		"LATTICE_POOL": p.Spec.Pool, "LATTICE_POOL_AGENT": a.Name, "LATTICE_POOL_ROOT": p.Root,
		"LATTICE_SPEND_FILE": filepath.Join(p.Local, "spend", a.Name),
	}
	if v := p.Spec.Traits().Env(); v != "" {
		env[pool.VolumeEnv] = v // for the agent's `lattice pod mail` and `discover`
	}
	if a.Unit != "" {
		if err := p.unitEnv(tr, env); err != nil {
			return err
		}
	}
	maps.Copy(env, a.Env)
	argv := a.Argv
	if a.Unit != "" {
		// A unit's output also goes to a local log: tmux loses what a command
		// prints just before it exits (S4), and the log keeps its last line.
		// pipefail keeps the unit's own exit code.
		env["LATTICE_LOG_FILE"] = p.logPath(a.Name)
		argv = append([]string{"bash", "-c", `set -o pipefail; "$@" 2>&1 | tee -a "$LATTICE_LOG_FILE"`, "unit"}, argv...)
	}
	return p.Tmux.Start(ctx, a.Name, dir, env, argv)
}

// step reads the agents once and delivers their mail. It reports whether
// every agent has finished.
func (p *Pod) step(ctx context.Context) bool {
	p.ends = endBudget()
	panes, err := p.Tmux.List(ctx)
	if err != nil {
		if serverGone(err) {
			p.restartTmux(ctx) // heal.go
		} else {
			p.Log.Warn("list panes", "err", err)
		}
		return false
	}
	now := p.Now()
	all := true
	live := make([]*tracked, 0, len(p.agents))
	for _, tr := range p.agents {
		if tr.st.Finished() {
			continue
		}
		if tr.queued {
			all = false
			continue
		}
		pn, ok := panes[tr.spec.Name]
		if ok {
			tr.missing = false
		}
		switch {
		case !ok && tr.ending != nil:
			// Its end was seen and is held for its files (finalMirror):
			// a missing session is no new end, and the held one is tried
			// again with its own reason.
			p.finish(ctx, tr, -1, sessionGone, now)
		case !ok && !tr.missing:
			// A tmux server on its way down lists no sessions before it
			// stops answering: the next step tells a gone server, which
			// ends the agent with TmuxGone, from a gone session.
			tr.missing = true
		case !ok:
			p.finish(ctx, tr, -1, sessionGone, now)
		case pn.Dead && waitExit(tr, pn, now):
			// tmux has not read its exit status yet: the next tick has it.
		case pn.Dead:
			p.finish(ctx, tr, pn.Exit, "", now)
		default:
			live = append(live, tr)
			p.readSpend(tr)
			p.readQuota(tr)
		}
		all = all && tr.st.Finished()
	}
	p.measure(ctx, panes)
	p.startQueued(ctx)
	p.observe(ctx, live, now)
	p.deliverAll(ctx)
	return all
}

// observe captures up to Captures live screens, round-robin, and
// classifies them.
func (p *Pod) observe(ctx context.Context, live []*tracked, now time.Time) {
	n := min(len(live), p.Captures)
	for i := range n {
		tr := live[(p.rr+i)%len(live)]
		pane, err := p.Tmux.Read(ctx, tr.spec.Name)
		if err != nil {
			continue // it may have just ended; the next List says so
		}
		p.classify(ctx, tr, pane.Text, now)
	}
	if len(live) > 0 {
		p.rr = (p.rr + n) % len(live)
	}
}

func (p *Pod) classify(ctx context.Context, tr *tracked, text string, now time.Time) {
	moved := text != tr.screen
	if moved {
		tr.screen, tr.moved = text, now
	}
	state := tr.st.State
	if s, ok := p.match(tr.spec.Patterns, text); ok {
		state = s
	} else if moved {
		state = pool.Working
	} else if now.Sub(tr.moved) >= p.Idle {
		state = pool.Idle
	}
	p.set(tr, state, LastLine(text), now)
	if !tr.prompted && tr.spec.Prompt != "" && now.Sub(tr.moved) >= settle {
		if err := p.Tmux.Paste(ctx, tr.spec.Name, tr.spec.Prompt); err != nil {
			p.Log.Warn("first prompt", "agent", tr.spec.Name, "err", err)
		}
		tr.prompted = true
	}
}

// finish records an agent's exit, with the line of output that explains
// it, and in a worker pod closes its session so the slot's memory comes back.
// A unit's exit waits while its files are not on the volume (finalMirror).
func (p *Pod) finish(ctx context.Context, tr *tracked, code int, why string, now time.Time) {
	if tr.spec.Unit != "" {
		var hold bool
		if hold, code, why = p.endFiles(ctx, tr, code, why, now); hold {
			return // its files are not on the volume yet: the next tick tries again
		}
		p.snapshot(tr) // its last work, before it shows as ended; the next flush commits it
	}
	line := why
	if line == "" {
		line = p.exitLine(ctx, tr.spec.Name, code)
	}
	tr.st.Exit = &code
	state := pool.Done
	if code != 0 {
		state = pool.Failed
	}
	p.readSpend(tr)
	p.readQuota(tr)
	tr.st.Answered, tr.st.NoAnswer = false, false
	if state == pool.Done {
		tr.st.Answered, tr.st.NoAnswer = p.answer(tr.spec)
	}
	p.set(tr, state, line, now)
	if p.Spec.Worker {
		p.Tmux.Kill(ctx, tr.spec.Name)
	}
}

func (p *Pod) set(tr *tracked, state, line string, now time.Time) {
	if line != tr.st.Line {
		tr.st.Line, p.dirty = line, true
	}
	if state != tr.st.State {
		tr.st.State, tr.st.Since, p.dirty = state, now, true
	}
}

// fromStatus maps lattice's screen statuses onto pool states.
var fromStatus = map[status.Status]string{
	status.Working: pool.Working, status.Waiting: pool.Waiting, status.Idle: pool.Idle,
	status.Error: pool.Error, status.Stuck: pool.Error,
}

func (p *Pod) match(set, text string) (string, bool) {
	ps, ok := p.Sets[set]
	if set == "" || !ok {
		return "", false
	}
	st, ok := ps.Detect(text)
	if !ok {
		return "", false
	}
	s, ok := fromStatus[st]
	return s, ok
}

func (p *Pod) mkdirOwned(dir string) error {
	if err := mkdirVolume(dir, 0o755); err != nil {
		return fmt.Errorf("pod: make %s: %w", dir, err)
	}
	return p.own(dir)
}

func (p *Pod) own(path string) error {
	if p.Chown == nil || p.bareVolume(path) {
		return nil
	}
	if err := p.Chown(path); err != nil {
		return fmt.Errorf("pod: chown %s: %w", path, err)
	}
	return nil
}

// relRoot strips pool.Root so a layout path can sit under any mount.
func relRoot(path string) string {
	rel, err := filepath.Rel(pool.Root, path)
	if err != nil {
		return path
	}
	return rel
}

func (p *Pod) logPath(agent string) string { return filepath.Join(p.Local, "logs", agent) }
