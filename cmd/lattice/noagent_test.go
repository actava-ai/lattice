package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// sweepHome is a lattice home with campaign sweep as its log has it: fit-001
// runs in a worker pod, fit-002 is done, fit-003 failed once and runs its
// second attempt, fit-004 failed for good, fit-005 runs on this machine,
// fit-006 failed once and waits for its retry.
func sweepHome(t *testing.T, now time.Time) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	dir := campaign.Dir(home, "sweep")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := "[campaign]\npool = \"gpu\"\nretries = \"1\"\n[unit.fit]\ncount = \"6\"\ngoal = \"fit it\"\n"
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	at := now.Add(-20 * time.Minute)
	started := func(unit string, n int, box string) campaign.Event {
		return campaign.Event{At: at, Ev: campaign.EvStarted, Unit: unit, Attempt: n, Agent: campaign.AgentName("sweep", unit, n), Box: box}
	}
	log := campaign.Log{Path: filepath.Join(dir, "state.jsonl")}
	if err := log.Append(
		started("fit-001", 1, "sweep-w001"),
		started("fit-002", 1, "sweep-w002"), campaign.Event{At: at, Ev: campaign.EvDone, Unit: "fit-002", Attempt: 1},
		started("fit-003", 1, "sweep-w003"), campaign.Event{At: at, Ev: campaign.EvFailed, Unit: "fit-003", Attempt: 1, Note: "failed: exit status 1"},
		started("fit-003", 2, "sweep-w004"),
		started("fit-004", 1, "sweep-w001"), campaign.Event{At: at, Ev: campaign.EvFailed, Unit: "fit-004", Attempt: 1},
		started("fit-004", 2, "sweep-w001"), campaign.Event{At: at, Ev: campaign.EvFailed, Unit: "fit-004", Attempt: 2},
		started("fit-005", 1, campaign.LocalBox),
		started("fit-006", 1, "sweep-w002"), campaign.Event{At: at, Ev: campaign.EvFailed, Unit: "fit-006", Attempt: 1},
	); err != nil {
		t.Fatal(err)
	}
}

// A lookup that still fails says what the campaign's log knows of the
// agent: three of the failed calls named an attempt that had ended.
func TestNoAgentSaysWhatTheCampaignKnows(t *testing.T) {
	now := time.Now()
	sweepHome(t, now)
	noAgent := func(name string) error {
		return &poolctl.NoAgentError{Pool: "gpu", Agent: name}
	}
	tests := []struct {
		agent, want string
	}{
		{"sweep-fit-002-1", "it was attempt 1 of unit fit-002 in campaign sweep and has ended: the unit is done (lattice campaign results sweep fit-002 prints its answer)"},
		{"sweep-fit-003-1", "it was attempt 1 of unit fit-003 in campaign sweep and has ended: the unit now runs attempt 2, as sweep-fit-003-2"},
		{"sweep-fit-004-1", "it was attempt 1 of unit fit-004 in campaign sweep and has ended: the unit failed (lattice campaign status sweep says why)"},
		{"sweep-fit-006-1", "it was attempt 1 of unit fit-006 in campaign sweep and has ended: the unit waits to run again"},
		{"sweep-fit-005-1", "it is attempt 1 of unit fit-005 in campaign sweep, which runs on this machine, not in the pool"},
		{"sweep-fit-001-1", "it is attempt 1 of unit fit-001 in campaign sweep, started 20 min ago in sweep-w001, but that pod is no longer one of the pool's sandboxes"},
	}
	for _, tt := range tests {
		err := withAgentWhy(noAgent(tt.agent))
		if want := noAgent(tt.agent).Error() + "\n" + tt.want; err.Error() != want {
			t.Errorf("%s:\ngot  %s\nwant %s", tt.agent, err, want)
		}
		if !errors.Is(err, poolctl.ErrNoAgent) {
			t.Errorf("%s: no longer ErrNoAgent", tt.agent)
		}
	}
	// An agent no campaign started, and an error that is not a missing
	// agent, pass through as they are.
	for _, err := range []error{noAgent("probe-001"), errors.New("pool gpu: exit 3")} {
		if got := withAgentWhy(err); got.Error() != err.Error() {
			t.Errorf("got %v, want %v", got, err)
		}
	}
	if got := withAgentWhy(nil); got != nil {
		t.Errorf("nil error: %v", got)
	}
	// The agent explained is the one the error names, not the first a
	// command was given: a caller wraps the error and it still is.
	wrapped := fmt.Errorf("stop sweep-fit-001-1 sweep-fit-002-1: %w", noAgent("sweep-fit-002-1"))
	if got := withAgentWhy(wrapped); !strings.HasSuffix(got.Error(), "\nit was attempt 1 of unit fit-002 in campaign sweep and has ended: the unit is done (lattice campaign results sweep fit-002 prints its answer)") {
		t.Errorf("the second agent failed: %v", got)
	}
	// The campaign runs in pool gpu. Asked of another pool, the error names
	// the pool the agent is in, whatever the attempt's state: nothing is
	// said of the other pool's sandboxes.
	for _, agent := range []string{"sweep-fit-001-1", "sweep-fit-002-1"} {
		unit := agent[len("sweep-") : len(agent)-2]
		err := &poolctl.NoAgentError{Pool: "cpu", Agent: agent}
		want := err.Error() + "\nit is attempt 1 of unit " + unit + " in campaign sweep, which runs in pool gpu, not cpu"
		if got := withAgentWhy(err); got.Error() != want {
			t.Errorf("another pool:\ngot  %s\nwant %s", got, want)
		}
	}
}
