package campaign

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

const oneUnit = "[campaign]\npool = \"p\"\nretries = \"2\"\n[unit.u]\ncmd = \"true\"\n"

// clocked is a runner on fp whose clock the test moves.
func clocked(t *testing.T, text string, fp *fakePool, slots, pods int) (*Runner, *time.Time) {
	t.Helper()
	r := newRunner(t, text, fp, slots, pods)
	clock := time.Now()
	r.Now = func() time.Time { return clock }
	return r, &clock
}

func step(t *testing.T, r *Runner, n int) {
	t.Helper()
	for range n {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// Index is a read of the pool as poolctl gives it: with stamp set, a read
// that follows another before elapse gets the same list again. poolctl
// reloads the hub's view of the volume at most once every 3 s on a machine,
// so an Index right after another looks at nothing new.
func (p *fakePool) Index(ctx context.Context) ([]pool.Status, error) {
	p.mu.Lock()
	if p.stamp && p.recent {
		defer p.mu.Unlock()
		return slices.Clone(p.last), nil
	}
	p.mu.Unlock()
	return p.IndexFresh(ctx)
}

// IndexFresh reads the pool now, whatever was read a moment ago.
func (p *fakePool) IndexFresh(context.Context) ([]pool.Status, error) {
	sts, err := p.read()
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		p.last, p.recent = slices.Clone(sts), true
	}
	return sts, err
}

// tick runs n steps of r, each after the last read of fp has stopped being
// recent: a runner steps every 5 s, and a read serves others for 3.
func tick(t *testing.T, r *Runner, fp *fakePool, n int) {
	t.Helper()
	for range n {
		fp.mu.Lock()
		fp.recent = false
		fp.mu.Unlock()
		step(t, r, 1)
	}
}

// An attempt not yet in its box's status counts as never started after
// AssignGrace, or twice that when the box has not written since it was
// assigned (still pulling its image, or behind).
func TestObserveGivesASlowBoxMoreGrace(t *testing.T) {
	s := mustParse(t, diamond)
	t0 := time.Now()
	st := Replay(s, []Event{{At: t0, Ev: EvStarted, Unit: "fetch", Attempt: 1, Agent: "c-fetch-1", Box: "w1"}})
	live := func(string) bool { return true }
	for _, tc := range []struct {
		name  string
		after time.Duration
		slow  bool
		lost  bool
	}{
		{"within grace", AssignGrace - time.Second, false, false},
		{"past grace", AssignGrace + time.Second, false, true},
		{"past grace, slow box", AssignGrace + time.Second, true, false},
		{"past twice the grace, slow box", 2*AssignGrace + time.Second, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			slow := func(string, time.Time) bool { return tc.slow }
			evs := Observe(st, nil, live, slow, t0.Add(tc.after))
			if lost := len(evs) == 1 && strings.HasPrefix(evs[0].Note, neverStarted); lost != tc.lost {
				t.Errorf("events %+v, want lost %v", evs, tc.lost)
			}
		})
	}
}

// Before an attempt is called never started the pool is read again; one
// that shows up there runs on. One that was called lost and shows up
// later, once its retry runs, is stopped.
func TestNeverStartedLooksTwiceAndStopsTheDuplicate(t *testing.T) {
	fp := newFakePool()
	fp.hold = map[string]bool{"u": true}
	fp.hide = map[string]int{}
	fp.stamp = true // the second look must read anew: Index would repeat the first
	r, clock := clocked(t, oneUnit, fp, 2, 2)
	tick(t, r, fp, 3) // a pod starts, comes up, and takes the unit
	first := AgentName("c", "u", 1)
	if us := r.State().Units["u"]; us.State != Running || us.Agent != first {
		t.Fatalf("unit %+v, want running as %s", us, first)
	}

	// Missing from one read past the grace, there on the second look.
	*clock = clock.Add(AssignGrace + time.Second)
	fp.hide[first] = 1
	tick(t, r, fp, 1)
	if us := r.State().Units["u"]; us.State != Running || us.Attempts != 1 {
		t.Fatalf("after a second look that found it: %+v, want attempt 1 running", us)
	}

	// Missing from both reads: lost, and retried.
	*clock = clock.Add(AssignGrace + time.Second)
	fp.hide[first] = 2
	tick(t, r, fp, 1)
	us := r.State().Units["u"]
	if us.Attempts != 2 || us.State != Running {
		t.Fatalf("after two reads without it: %+v, want attempt 2 running", us)
	}

	// The first attempt shows up after all: stopped, the retry kept.
	tick(t, r, fp, 1)
	if !slices.ContainsFunc(fp.stops, func(s string) bool { return strings.HasSuffix(s, "/"+first) }) {
		t.Errorf("stops %v, want %s stopped", fp.stops, first)
	}
	if slices.ContainsFunc(fp.stops, func(s string) bool { return strings.HasSuffix(s, "/"+AgentName("c", "u", 2)) }) {
		t.Errorf("stops %v: the retry was stopped", fp.stops)
	}
	if !strings.Contains(r.Out.(*strings.Builder).String(), "stopped "+first) {
		t.Errorf("output %q does not say it stopped %s", r.Out, first)
	}
}

// A failed read of the pool, a hub reload refused for instance, skips the
// step without failing units and is logged once; the next step reads again.
func TestFailedReadSkipsTheStep(t *testing.T) {
	fp := newFakePool()
	fp.hold = map[string]bool{"u": true}
	r, clock := clocked(t, oneUnit, fp, 2, 2)
	step(t, r, 3)
	fp.indexErr = errors.New("hub: reload volume: open files preventing the operation")
	*clock = clock.Add(10 * AssignGrace)
	step(t, r, 3)
	if us := r.State().Units["u"]; us.State != Running || us.Attempts != 1 {
		t.Fatalf("after failed reads: %+v, want attempt 1 running", us)
	}
	out := r.Out.(*strings.Builder).String()
	if n := strings.Count(out, "open files"); n != 1 {
		t.Errorf("the failure is logged %d times, want once:\n%s", n, out)
	}
	fp.indexErr = nil
	fp.hold = nil
	drive(t, r, 10)
	if sum := Summarize(r.Spec, r.State()); sum.Done != 1 || sum.Failed != 0 {
		t.Fatalf("summary %+v, want the unit done", sum)
	}
}

// A worker pod whose sandbox ended holds no room: with one pod allowed, a
// replacement starts and the lost unit is retried there.
func TestADeadPodIsReplaced(t *testing.T) {
	fp := newFakePool()
	fp.hold = map[string]bool{"u": true}
	r, _ := clocked(t, oneUnit, fp, 1, 1)
	step(t, r, 3)
	first := r.State().Units["u"].Box
	fp.mu.Lock()
	fp.dead[first] = true
	fp.hold = nil
	fp.mu.Unlock()
	drive(t, r, 10)
	sum := Summarize(r.Spec, r.State())
	if sum.Done != 1 || sum.Recovered != 1 {
		t.Fatalf("summary %+v, want the unit done on its retry", sum)
	}
	if len(fp.workers) != 2 {
		t.Errorf("%d worker pods, want the dead one and its replacement", len(fp.workers))
	}
	if !strings.Contains(r.State().Units["u"].Box, "w002") {
		t.Errorf("retried in %s, want the replacement", r.State().Units["u"].Box)
	}
}

func TestParsePreflight(t *testing.T) {
	const head = "[campaign]\npool = \"p\"\n"
	const unit = "\n[unit.u]\ncmd = \"true\"\n"
	for _, tc := range []struct {
		name, line             string
		imports, paths, writes []string
		none, wantError        bool
	}{
		{"none", "", nil, nil, nil, true, false},
		{"both", `preflight = { imports = ["numpy", "wsp_kit"], paths = ["/lattice/data"] }`, []string{"numpy", "wsp_kit"}, []string{"/lattice/data"}, nil, false, false},
		{"imports only", `preflight = { imports = ["vllm"] }`, []string{"vllm"}, nil, nil, false, false},
		{"writes", `preflight = { paths = ["/lattice/data"], writes = ["/lattice/data", "/opt/cache"] }`, nil, []string{"/lattice/data"}, []string{"/lattice/data", "/opt/cache"}, false, false},
		{"not a table", `preflight = "numpy"`, nil, nil, nil, false, true},
		{"unknown key", `preflight = { modules = ["numpy"] }`, nil, nil, nil, false, true},
		{"not a list", `preflight = { imports = "numpy" }`, nil, nil, nil, false, true},
		{"bad module", `preflight = { imports = ["numpy; rm -rf /"] }`, nil, nil, nil, false, true},
		{"relative path", `preflight = { paths = ["data"] }`, nil, nil, nil, false, true},
		{"relative write", `preflight = { writes = ["data"] }`, nil, nil, nil, false, true},
		{"a write with shell in it", `preflight = { writes = ["/lattice/$(id)"] }`, nil, nil, nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Parse(head + tc.line + unit)
			if (err != nil) != tc.wantError {
				t.Fatalf("err %v, want error %v", err, tc.wantError)
			}
			if tc.wantError {
				return
			}
			if (s.Preflight == nil) != tc.none {
				t.Fatalf("preflight %+v, want none %v", s.Preflight, tc.none)
			}
			if s.Preflight != nil && (!slices.Equal(s.Preflight.Imports, tc.imports) || !slices.Equal(s.Preflight.Paths, tc.paths) || !slices.Equal(s.Preflight.Writes, tc.writes)) {
				t.Errorf("preflight %+v, want imports %v paths %v writes %v", s.Preflight, tc.imports, tc.paths, tc.writes)
			}
		})
	}
}
