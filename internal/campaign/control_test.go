package campaign

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/sysx"
)

// agentHome is the sandbox agent user's home, spelled as the code does.
var agentHome = "/home/" + pool.AgentUser

const ten = `
[campaign]
pool = "p"
[unit.fit]
count = "10"
cmd = "true"
`

// Paused starts nothing; a ceiling leaves room for what runs below it, and
// raising it or resuming starts more.
func TestNextHonoursPauseAndCeiling(t *testing.T) {
	s := mustParse(t, ten)
	three := []Event{ev(EvStarted, "fit-001", 1), ev(EvStarted, "fit-002", 1), ev(EvStarted, "fit-003", 1)}
	for _, tc := range []struct {
		name string
		more []Event
		want int
	}{
		{"no control", nil, 7},
		{"paused", []Event{{Ev: EvPaused}}, 0},
		{"resumed", []Event{{Ev: EvPaused}, {Ev: EvResumed}}, 7},
		{"ceiling at what runs", []Event{{Ev: EvScale, Ceiling: 3}}, 0},
		{"ceiling below what runs", []Event{{Ev: EvScale, Ceiling: 1}}, 0},
		{"ceiling raised", []Event{{Ev: EvScale, Ceiling: 3}, {Ev: EvScale, Ceiling: 5}}, 2},
		{"ceiling lifted", []Event{{Ev: EvScale, Ceiling: 3}, {Ev: EvScale}}, 7},
		{"paused with room", []Event{{Ev: EvScale, Ceiling: 9}, {Ev: EvPaused}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := Replay(s, append(append([]Event{}, three...), tc.more...))
			if _, start := Next(s, st, 100); len(start) != tc.want {
				t.Errorf("started %d, want %d", len(start), tc.want)
			}
		})
	}
}

// Pause, scale and resume appended by another process after the runner
// loaded take hold at its next step; lowering the ceiling ends nothing.
func TestStepAppliesControlFromAnotherProcess(t *testing.T) {
	fp := newFakePool()
	fp.hold = map[string]bool{}
	for i := 1; i <= 10; i++ {
		fp.hold[fmt.Sprintf("fit-%03d", i)] = true
	}
	r := newRunner(t, ten, fp, 20, 1)
	other := Log{Path: r.Log.Path}
	step := func(evs ...Event) int {
		t.Helper()
		if len(evs) > 0 {
			if err := other.Append(evs...); err != nil {
				t.Fatal(err)
			}
		}
		for range 3 {
			if _, err := r.Step(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		return Counts(r.State())[Running]
	}
	if got := step(Event{Ev: EvPaused}); got != 0 || fp.starts != 0 {
		t.Fatalf("paused: %d running, %d started", got, fp.starts)
	}
	if !Summarize(r.Spec, r.State()).Paused || !strings.HasPrefix(Summarize(r.Spec, r.State()).Line(), "paused") {
		t.Errorf("status line %q does not say paused", Summarize(r.Spec, r.State()).Line())
	}
	if got := step(Event{Ev: EvScale, Ceiling: 4}, Event{Ev: EvResumed}); got != 4 {
		t.Fatalf("resumed under a ceiling of 4: %d running", got)
	}
	if got := step(Event{Ev: EvScale, Ceiling: 2}); got != 4 {
		t.Errorf("ceiling lowered to 2: %d running, want the 4 left to finish", got)
	}
	if got := step(Event{Ev: EvScale, Ceiling: 7}); got != 7 {
		t.Errorf("ceiling raised to 7: %d running", got)
	}
	if line := Summarize(r.Spec, r.State()).Line(); !strings.Contains(line, "at most 7 at once") {
		t.Errorf("status line %q lacks the ceiling", line)
	}
}

func TestParseScale(t *testing.T) {
	running := Replay(mustParse(t, ten), []Event{ev(EvStarted, "fit-001", 1), ev(EvStarted, "fit-002", 1)})
	capped := Replay(mustParse(t, ten), []Event{{Ev: EvScale, Ceiling: 8}})
	for _, tc := range []struct {
		arg  string
		st   *State
		want int
		err  bool
	}{
		{"80", running, 80, false},
		{"0", capped, 0, false},
		{"+20", running, 22, false}, // from the 2 running, with no ceiling
		{"+2", capped, 10, false},
		{"-3", capped, 5, false},
		{"-30", capped, 1, false}, // never below 1: pause stops starts
		{"many", running, 0, true},
		{"", running, 0, true},
	} {
		got, err := ParseScale(tc.arg, tc.st)
		if (err != nil) != tc.err || got != tc.want {
			t.Errorf("ParseScale(%q) = %d, %v; want %d (error %v)", tc.arg, got, err, tc.want, tc.err)
		}
	}
}

// send reaches only a running goal unit; a done or shell unit errors.
func TestSteerTarget(t *testing.T) {
	s := mustParse(t, "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\n[unit.b]\ngoal = \"y\"\n[unit.sh]\ncmd = \"true\"\n")
	st := Replay(s, []Event{
		{Ev: EvStarted, Unit: "a", Attempt: 2, Agent: AgentName("c", "a", 2), Box: "c-w001"},
		ev(EvStarted, "b", 1), ev(EvDone, "b", 1), ev(EvStarted, "sh", 1),
	})
	us, err := SteerTarget(s, st, "a")
	if err != nil || us.Agent != "c-a-2" || us.Box != "c-w001" {
		t.Errorf("running unit: %+v, %v", us, err)
	}
	for unit, want := range map[string]string{"b": "unit b is done; nothing to steer", "sh": "shell command", "zz": "no unit zz"} {
		if _, err := SteerTarget(s, st, unit); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("unit %s: %v, want %q", unit, err, want)
		}
	}
}

func TestAppendSteerNeedsTheUnitsFolder(t *testing.T) {
	root := t.TempDir()
	path := SteerPath(root, "c", "a")
	if err := AppendSteer(path, "x"); err == nil {
		t.Error("a note made the unit's folder")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	for _, msg := range []string{"focus on Q3", "skip the appendix"} {
		if err := AppendSteer(path, SteerNote(msg, at)); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "focus on Q3") || !strings.Contains(string(b), "skip the appendix") || !strings.Contains(string(b), "2026-12-01 09:30 UTC") {
		t.Errorf("note %q, %v", b, err)
	}
}

// A goal unit's prompt names its steer.md.
func TestPromptNamesTheSteerFile(t *testing.T) {
	r := newRunner(t, "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\n", newFakePool(), 1, 1)
	if p := r.Prompt(r.Spec.Units[0], "/lattice"); !strings.Contains(p, "/lattice/runs/c/units/a/steer.md") {
		t.Errorf("prompt does not name the steer file: %q", p)
	}
}

// On a pool whose volume cannot rename, a worker pod's unit is told its
// own folder is local (its steer.md there too) and where the copy others
// read is; the laptop's units and the folders it reads stay as they were.
func TestPromptNamesALocalUnitFolder(t *testing.T) {
	r := newRunner(t, "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\n[unit.b]\ngoal = \"y\"\nneeds = [\"a\"]\n", newFakePool(), 1, 1)
	r.UnitsLocal = pool.LocalUnits
	var b Unit
	for _, u := range r.Spec.Units {
		if u.ID == "b" {
			b = u
		}
	}
	for _, tc := range []struct {
		name, root string
		want, not  []string
	}{
		{"worker pod", pool.Root,
			[]string{"summary.md to " + agentHome + "/units/b ", agentHome + "/units/b/steer.md", "copies it within seconds to /lattice/runs/c/units/b,", "wrote theirs to: /lattice/runs/c/units/a."},
			[]string{"/lattice/runs/c/units/b/steer.md"}},
		{"this machine", "/tmp/c-local",
			[]string{"summary.md to /tmp/c-local/runs/c/units/b ", "/tmp/c-local/runs/c/units/b/steer.md"},
			[]string{agentHome, "within seconds"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := r.Prompt(b, tc.root)
			for _, w := range tc.want {
				if !strings.Contains(p, w) {
					t.Errorf("prompt lacks %q:\n%s", w, p)
				}
			}
			for _, n := range tc.not {
				if strings.Contains(p, n) {
					t.Errorf("prompt has %q:\n%s", n, p)
				}
			}
		})
	}
}

// One runner a campaign: a second is refused while the first holds it, and
// resume can tell whether one is there.
func TestHoldRunner(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(Dir(home, "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if RunnerAlive(home, "c") {
		t.Fatal("alive before any runner")
	}
	release, err := HoldRunner(home, "c")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := HoldRunner(home, "c"); !errors.Is(err, ErrRunnerAlive) {
		t.Errorf("second runner: %v", err)
	}
	if !RunnerAlive(home, "c") {
		t.Error("not alive while held")
	}
	release()
	if RunnerAlive(home, "c") {
		t.Error("alive after release")
	}
}

// Control refuses a campaign that has ended.
func TestControlRefusesAnEndedCampaign(t *testing.T) {
	home := t.TempDir()
	dir := Dir(home, "c")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"p\"\n[unit.a]\ncmd = \"true\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Pause(home, "c"); err != nil {
		t.Fatalf("pause a campaign yet to run: %v", err)
	}
	if out, err := Unpause(home, "c"); err != nil || !strings.Contains(out, "resumed") {
		t.Fatalf("unpause: %q, %v", out, err)
	}
	if err := (Log{Path: filepath.Join(dir, "state.jsonl")}).Append(ev(EvStarted, "a", 1), ev(EvDone, "a", 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := Scale(home, "c", "5"); err == nil || !strings.Contains(err.Error(), "has ended") {
		t.Errorf("scale an ended campaign: %v", err)
	}
}

// A ceiling overrides the pool's max_running only while it is set.
func TestCeilingOverridesThePoolsCap(t *testing.T) {
	r := newRunner(t, ten, newFakePool(), 20, 1)
	r.MaxRunning = 30
	for _, tc := range []struct{ ceiling, want int }{{50, 50}, {5, 5}, {0, 30}} {
		r.st.Apply(Event{Ev: EvScale, Ceiling: tc.ceiling})
		r.applyCeiling()
		if r.MaxRunning != tc.want {
			t.Errorf("ceiling %d: MaxRunning %d, want %d", tc.ceiling, r.MaxRunning, tc.want)
		}
	}
}

// A paused campaign, or one at its ceiling, needs no room for its pending
// units: its idle pods stop after IdleGrace, the running unit's stays.
func TestIdlePodsStopWhenNothingMayStart(t *testing.T) {
	for _, ctl := range []Event{{Ev: EvPaused}, {Ev: EvScale, Ceiling: 1}} {
		t.Run(ctl.Ev, func(t *testing.T) {
			fp := newFakePool()
			fp.hold = map[string]bool{"fit-001": true}
			r := newRunner(t, wave, fp, 4, 5)
			clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			r.Now = func() time.Time { return clock }
			for range 3 {
				if _, err := r.Step(t.Context()); err != nil {
					t.Fatal(err)
				}
				clock = clock.Add(5 * time.Second)
			}
			if r.State().Units["fit-001"].State != Running || len(fp.Workers()) < 2 {
				t.Fatalf("setup: fit-001 %s, %d pods", r.State().Units["fit-001"].State, len(fp.Workers()))
			}
			if err := (Log{Path: r.Log.Path}).Append(ctl); err != nil {
				t.Fatal(err)
			}
			for range 6 {
				if _, err := r.Step(t.Context()); err != nil {
					t.Fatal(err)
				}
				clock = clock.Add(10 * time.Second)
			}
			if Counts(r.State())[Pending] == 0 {
				t.Fatal("setup: no pending units left")
			}
			box := r.State().Units["fit-001"].Box
			if w := fp.Workers(); len(w) != 1 || w[box] == 0 {
				t.Errorf("pods up: %v, want just %s", w, box)
			}
		})
	}
}

// The user's notes to a unit are not its answer.
func TestUnitMDsSkipTheSteerFile(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"summary.md", SteerFile, "notes.md"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := unitMDs(dir)
	if len(got) != 2 || filepath.Base(got[0]) != "summary.md" || filepath.Base(got[1]) != "notes.md" {
		t.Errorf("unitMDs = %v, want summary.md and notes.md", got)
	}
}

// A runner that loads reads to the end of the last whole line, and a
// control event appended after that is applied at its first step.
func TestLoadMissesNoControlEvent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.jsonl")
	log := Log{Path: path}
	if err := log.Append(ev(EvStarted, "fit-001", 1)); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"ev":"paused"`); err != nil { // half written as the runner loads
		t.Fatal(err)
	}
	r := &Runner{ID: "c", Spec: mustParse(t, ten), Log: log, Pool: newFakePool(), Out: &strings.Builder{}}
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	if r.State().Paused {
		t.Fatal("a half-written line was applied")
	}
	if _, err := f.WriteString("}\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := r.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !r.State().Paused {
		t.Error("the pause finished after Load was never applied")
	}
}

// Paused qualifies another state instead of hiding it.
func TestSummaryLineSaysPausedLast(t *testing.T) {
	for _, tc := range []struct {
		sum  Summary
		want string
	}{
		{Summary{State: "running", Paused: true}, "paused · "},
		{Summary{State: "runner stopped", Paused: true}, "runner stopped (paused) · "},
		{Summary{State: "running", Ceiling: 5}, "running · at most 5 at once · "},
	} {
		if got := tc.sum.Line(); !strings.HasPrefix(got, tc.want) {
			t.Errorf("%+v: %q, want it to start %q", tc.sum, got, tc.want)
		}
	}
}

// A probe by RunnerAlive does not keep a runner from starting.
func TestRunnerStartsDuringAProbe(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(Dir(home, "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(home, "c"), runnerLock), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	probe, err := os.Open(filepath.Join(Dir(home, "c"), runnerLock))
	if err != nil {
		t.Fatal(err)
	}
	if err := sysx.Flock(probe, sysx.LockSh|sysx.LockNB); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		release, err := HoldRunner(home, "c")
		if err != nil {
			t.Errorf("HoldRunner during a probe: %v", err)
			return
		}
		release()
	}()
	time.AfterFunc(100*time.Millisecond, func() { sysx.Unlock(probe); probe.Close() })
	<-done
}
