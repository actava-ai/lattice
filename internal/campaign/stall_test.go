package campaign

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// A unit stalled between turns is told to the campaign's owner once an
// attempt, also by a runner started again over the same log (`lattice
// campaign resume`); one in the background, or done, is not told. A later
// attempt that stalls is told again.
func TestReportStallsOnce(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	between := pool.Status{State: pool.Idle, Line: pod.BetweenTurns, Watched: true, Since: at, Updated: at.Add(7 * time.Minute)}
	busy := between
	busy.Kids, busy.CPUPct = 1, 300
	spec := mustParse(t, "[campaign]\npool = \"p\"\n[unit.u1]\ncmd = \"true\"\n[unit.u2]\ncmd = \"true\"\n[unit.u3]\ncmd = \"true\"\n")
	log := Log{Path: filepath.Join(t.TempDir(), "state.jsonl")}
	if err := log.Append(
		Event{At: at, Ev: EvStarted, Unit: "u1", Attempt: 1, Agent: "c1-u1-1"},
		Event{At: at, Ev: EvStarted, Unit: "u2", Attempt: 1, Agent: "c1-u2-1"},
		Event{At: at, Ev: EvStarted, Unit: "u3", Attempt: 1, Agent: "c1-u3-1"},
		Event{At: at, Ev: EvDone, Unit: "u3", Attempt: 1, Agent: "c1-u3-1"},
	); err != nil {
		t.Fatal(err)
	}
	var told []string
	start := func() *Runner { // a runner over the campaign's log, as run and resume start one
		t.Helper()
		r := &Runner{ID: "c1", Spec: spec, Log: log, Pool: newFakePool(), OnStall: func(unit, text string) { told = append(told, unit+": "+text) }}
		if err := r.Load(); err != nil {
			t.Fatal(err)
		}
		return r
	}
	by := map[string]pool.Status{"c1-u1-1": between, "c1-u2-1": busy, "c1-u3-1": between}
	r := start()
	r.reportStalls(by, at)
	r.reportStalls(by, at)
	start().reportStalls(by, at) // the runner stopped and was started again
	want := "u1: unit u1 of campaign c1 stalled: its agent ended a turn and nothing has run under it for 7 min, so it waits on background work that ended or died. lattice campaign view c1 opens it."
	if len(told) != 1 || told[0] != want {
		t.Fatalf("told %q, want once %q", told, want)
	}
	if err := log.Append(
		Event{At: at, Ev: EvFailed, Unit: "u1", Attempt: 1, Agent: "c1-u1-1"},
		Event{At: at, Ev: EvStarted, Unit: "u1", Attempt: 2, Agent: "c1-u1-2"},
	); err != nil {
		t.Fatal(err)
	}
	start().reportStalls(map[string]pool.Status{"c1-u1-2": between}, at)
	if len(told) != 2 {
		t.Errorf("told %d times, want 2: the second attempt stalled too", len(told))
	}
}
