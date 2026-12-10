package campaign

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A campaign with units left reads "runner stopped" once no runner holds
// its lock, however that runner ended; a paused one
// keeps saying it is paused.
func TestRunnerStopped(t *testing.T) {
	spec := mustParse(t, goals)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	started := []Event{{At: now.Add(-time.Hour), Ev: EvStarted, Unit: "think-001", Attempt: 1}}
	paused := append(started[:1:1], Event{At: now, Ev: EvPaused})
	var done []Event
	for u := range spec.Units {
		done = append(done, Event{At: now, Ev: EvStarted, Unit: spec.Units[u].ID, Attempt: 1}, Event{At: now, Ev: EvDone, Unit: spec.Units[u].ID})
	}
	for _, tc := range []struct {
		name   string
		evs    []Event
		held   bool
		state  string
		inLine string
	}{
		{"a runner holds the lock", started, true, "running", "running ·"},
		{"no runner", started, false, RunnerStopped, "runner stopped ·"},
		{"paused, a runner holds the lock", paused, true, "running", "paused ·"},
		{"paused, no runner", paused, false, RunnerStopped, "runner stopped (paused) ·"},
		{"finished, no runner", done, false, "finished", "finished ·"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.MkdirAll(Dir(home, "c"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.held {
				release, err := HoldRunner(home, "c")
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}
			sum := Status(home, "c", spec, Replay(spec, tc.evs))
			if sum.State != tc.state || !strings.HasPrefix(sum.Line(), tc.inLine) {
				t.Errorf("state %q, line %q; want %q, %q…", sum.State, sum.Line(), tc.state, tc.inLine)
			}
		})
	}
}

// A failed start's reason is the news only until a runner steps after it:
// after a resume and a later kill, the old error is not shown.
func TestStartFailure(t *testing.T) {
	spec := mustParse(t, goals)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	st := Replay(spec, []Event{{At: now, Ev: EvEnded, Note: "pool p: no such pool"}})
	for _, tc := range []struct {
		name string
		beat *Beat
		want string
	}{
		{"no runner ever stepped", nil, "pool p: no such pool"},
		{"the last step was before the failed start", &Beat{At: now.Add(-time.Minute)}, "pool p: no such pool"},
		{"a runner stepped since", &Beat{At: now.Add(time.Minute)}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.beat != nil {
				if err := WriteBeat(dir, *tc.beat); err != nil {
					t.Fatal(err)
				}
			}
			if got := StartFailure(dir, st); got != tc.want {
				t.Errorf("start failure %q, want %q", got, tc.want)
			}
		})
	}
}

// Each step records when it ran.
func TestStepWritesHeartbeat(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, goals, fp, 4, 10)
	if _, err := r.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b, ok := ReadBeat(filepath.Dir(r.Log.Path)); !ok || time.Since(b.At) > time.Minute {
		t.Errorf("heartbeat %+v (%v)", b, ok)
	}
}
