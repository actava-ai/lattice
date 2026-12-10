package campaign

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An agent's name is its campaign's id, its unit and its attempt, and all
// three may hold dashes: the campaign whose log has that attempt is the one.
func TestAttemptOf(t *testing.T) {
	home := t.TempDir()
	at := time.Now().UTC()
	write := func(id string, evs ...Event) {
		t.Helper()
		dir := Dir(home, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		file := "[campaign]\npool = \"gpu\"\nretries = \"1\"\n[unit.fit]\ncount = \"2\"\ngoal = \"fit it\"\n[unit.b-fit]\ncount = \"2\"\ngoal = \"fit it\"\n"
		if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte(file), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := (Log{Path: filepath.Join(dir, "state.jsonl")}).Append(evs...); err != nil {
			t.Fatal(err)
		}
	}
	started := func(id, unit string, n int, box string) Event {
		return Event{At: at, Ev: EvStarted, Unit: unit, Attempt: n, Agent: AgentName(id, unit, n), Box: box}
	}
	write("sweep",
		started("sweep", "fit-001", 1, "sweep-w001"), Event{At: at, Ev: EvFailed, Unit: "fit-001", Attempt: 1},
		started("sweep", "fit-001", 2, "sweep-w002"),
		started("sweep", "b-fit-001", 1, "sweep-w003"), Event{At: at, Ev: EvDone, Unit: "b-fit-001", Attempt: 1},
	)
	write("sweep-b", started("sweep-b", "fit-001", 1, "sweep-b-w001"), started("sweep-b", "fit-002", 1, LocalBox))
	tests := []struct {
		agent, campaign, unit string
		n                     int
		running               bool
		box                   string
	}{
		{"sweep-fit-001-2", "sweep", "fit-001", 2, true, "sweep-w002"},
		{"sweep-fit-001-1", "sweep", "fit-001", 1, false, "sweep-w002"}, // an earlier attempt: the unit as it is now
		{"sweep-b-fit-001-1", "sweep-b", "fit-001", 1, true, "sweep-b-w001"},
		{"sweep-b-fit-002-1", "sweep-b", "fit-002", 1, true, LocalBox},
		{"sweep-b-fit-001-2", "", "", 0, false, ""}, // neither campaign started it
		{"sweep-fit-001-3", "", "", 0, false, ""},
		{"sweep-fit-002-1", "", "", 0, false, ""}, // pending: no attempt yet
		{"sweep-fit-001", "", "", 0, false, ""},
		{"sweep-fit-001-x", "", "", 0, false, ""},
		{"other-fit-001-1", "", "", 0, false, ""},
		{"sweep", "", "", 0, false, ""},
		{"", "", "", 0, false, ""},
	}
	for _, tt := range tests {
		a, ok := AttemptOf(home, tt.agent)
		if ok && a.Pool != "gpu" {
			t.Errorf("AttemptOf(%q): pool %q, want the campaign's, gpu", tt.agent, a.Pool)
		}
		if ok != (tt.campaign != "") || a.Campaign != tt.campaign || a.Unit != tt.unit || a.N != tt.n || a.Running() != tt.running || a.State.Box != tt.box {
			t.Errorf("AttemptOf(%q) = %+v, %v; want %s %s #%d running %v in %q", tt.agent, a, ok, tt.campaign, tt.unit, tt.n, tt.running, tt.box)
		}
	}
	if _, ok := AttemptOf(filepath.Join(home, "none"), "sweep-fit-001-1"); ok {
		t.Error("a home with no campaigns found one")
	}
	// The calls that failed were `lattice pool exec <pool>
	// <campaign>-<unit>-<attempt> -- …` with the name `campaign status
	// --json` prints, most for an attempt that was running: the pool's index
	// had missed it. The log names its pod, and only a running attempt's.
	for _, tt := range []struct{ pool, agent, box string }{
		{"gpu", "sweep-fit-001-2", "sweep-w002"},     // a retry, running
		{"gpu", "sweep-b-fit-001-1", "sweep-b-w001"}, // running
		{"cpu", "sweep-fit-001-2", ""},               // running, but in the campaign's pool, not this one
		{"gpu", "sweep-fit-001-1", ""},               // an attempt that ended
		{"gpu", "sweep-b-fit-001-1-1", ""},           // no such unit
		{"gpu", "sweep-b-fit-002-1", ""},             // runs on this machine, in no pod
		{"gpu", "sweep-b-fit-001", ""},               // a unit's id is not an agent
		{"gpu", "probe-001", ""},                     // no campaign's agent
	} {
		if box, ok := RunningPod(home, tt.pool, tt.agent); box != tt.box || ok != (tt.box != "") {
			t.Errorf("RunningPod(%s, %s) = %q, %v; want %q", tt.pool, tt.agent, box, ok, tt.box)
		}
	}
}
