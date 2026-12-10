package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
)

// The home's local cell sums the agents up, showing the most urgent state,
// and is not there when none is still there: gone agents are not counted.
func TestLocalHomeCell(t *testing.T) {
	if _, ok := localHomeCell(nil); ok {
		t.Error("a local cell with no agents")
	}
	if _, ok := localHomeCell([]*board.Agent{{Name: "a", Status: "gone"}, {Name: "b", Status: "gone"}}); ok {
		t.Error("a local cell when every agent is gone")
	}
	if c, ok := localHomeCell([]*board.Agent{{Name: "a", Status: "gone"}, {Name: "b", Status: "idle"}}); !ok || c.Line != "1 agent · 1 idle" || c.State != gridview.Idle {
		t.Errorf("one gone and one idle: %+v", c)
	}
	c, ok := localHomeCell([]*board.Agent{{Name: "a", Status: "idle"}, {Name: "b", Status: "waiting"}, {Name: "c", Status: "working"}, {Name: "d", Status: "working"}})
	if !ok || c.ID != localCell || c.State != gridview.Waiting || c.Line != "4 agents · 1 waiting · 2 working · 1 idle" || c.Local {
		t.Errorf("cell %+v", c)
	}
	for st, want := range map[string]string{"stuck": gridview.Retrying, "error": gridview.Failed, "parked": gridview.Idle, "gone": gridview.Skipped, "who-knows": gridview.Idle} {
		if got := cellState(&board.Agent{Status: st}); got != want {
			t.Errorf("%s shows as %s, want %s", st, got, want)
		}
	}
}

// The local cell says the agents' own word for its state ("error", not the
// cell's "failed"), and the header's state is the most urgent of the local
// agents and the campaigns, each counted once.
func TestHomeStateIsTheMostUrgent(t *testing.T) {
	agents := func(sts ...string) []*board.Agent {
		var as []*board.Agent
		for i, st := range sts {
			as = append(as, &board.Agent{Name: fmt.Sprint("a", i), Status: st})
		}
		return as
	}
	if c, _ := localHomeCell(agents("idle", "error", "working")); c.State != gridview.Failed || c.Word != "error" {
		t.Errorf("the local cell shows %q as %q, want error", c.State, c.Word)
	}
	if got := strings.Join(localFacts(4, map[string]int{"working": 1, "waiting": 1, "error": 1, "idle": 1}), ", "); got != "4 agents, 1 working, 1 waiting, 1 error, 1 idle" {
		t.Errorf("the local agents in words: %q", got)
	}
	running := campaign.Summary{State: "running"}
	failing := campaign.Summary{State: "running", Failed: 3}
	for _, tc := range []struct {
		name  string
		as    []*board.Agent
		cs    []campaign.Summary
		state string
		count int
	}{
		{"nothing", nil, nil, gridview.PulseIdle, 0},
		{"idle agents, ended campaigns", agents("idle", "parked"), []campaign.Summary{{State: "finished"}}, gridview.PulseIdle, 0},
		{"working agents and a running campaign", agents("working", "idle"), []campaign.Summary{running}, gridview.PulseWorking, 2},
		{"stuck beats working", agents("stuck", "working"), []campaign.Summary{running}, gridview.PulseStuck, 1},
		{"a stopped runner waits on the user", agents("working"), []campaign.Summary{{State: campaign.RunnerStopped}}, gridview.PulseWaiting, 1},
		{"an erroring agent beats a waiting one", agents("waiting", "error"), nil, gridview.PulseError, 1},
		{"a campaign with failed units is one error", agents("error"), []campaign.Summary{failing}, gridview.PulseError, 2},
	} {
		tally := tallyAgents(tc.as)
		for _, c := range tc.cs {
			tally.addCampaign(c)
		}
		if state, n := tally.pulse(); state != tc.state || n != tc.count {
			t.Errorf("%s: %d %s, want %d %s", tc.name, n, state, tc.count, tc.state)
		}
	}
}

// A server an older build started still has the lattice up window's hooks,
// which run `lattice wall`, now gone: configure takes them and its keys off,
// so no error opens over the grid's Claude on the next attach.
func TestConfigureDropsTheOldWindowsHooks(t *testing.T) {
	f := testLattice(t)
	if _, err := f.T.Run("new-session", "-d", "-s", gridSession, "-n", "grid", "sh", "-c", "sleep 30"); err != nil {
		t.Fatal(err)
	}
	f.T.Run("set-hook", "-g", "client-attached", "run-shell -b 'lattice wall apply'")
	f.T.Run("bind-key", "-n", "M-s", "run-shell -b 'lattice wall sup'")
	configure(f)
	if out, _ := f.T.Run("show-hooks", "-g"); strings.Contains(out, "wall") {
		t.Errorf("hooks still run lattice wall:\n%s", out)
	}
	if out, _ := f.T.Run("list-keys", "-T", "root"); strings.Contains(out, "wall") {
		t.Errorf("keys still run lattice wall:\n%s", out)
	}
}

// Claude Code's "*:RGB" wildcard is found among lattice's own entries, with
// or without its leading comma, and nothing else is.
func TestWildcardRGBKeys(t *testing.T) {
	out := "terminal-features[0] xterm*:clipboard:ccolour:cstyle:focus:title\n" +
		"terminal-features[3] *:RGB\n" +
		"terminal-features[4] \",*:RGB\"\n" +
		"terminal-features[90] xterm*:sync\n" +
		"terminal-features[92] xterm-kitty:RGB\n"
	got := wildcardRGBKeys(out)
	want := []string{"terminal-features[3]", "terminal-features[4]"}
	if !slices.Equal(got, want) {
		t.Errorf("keys %q, want %q", got, want)
	}
}

// configure drops the wildcard from the server, so the next client to
// attach gets 24-bit colour only if its terminal has it.
func TestConfigureDropsWildcardRGB(t *testing.T) {
	f := testLattice(t)
	if _, err := f.T.Run("new-session", "-d", "-s", "x", "sh", "-c", "sleep 30"); err != nil {
		t.Fatal(err)
	}
	f.T.Run("set-option", "-as", "terminal-features", ",*:RGB")
	if n := dropWildcardRGB(f); n != 1 {
		t.Fatalf("dropped %d entries, want 1", n)
	}
	if out, _ := f.T.Run("show-options", "-s", "terminal-features"); strings.Contains(out, "*:RGB") {
		t.Errorf("still there:\n%s", out)
	}
}
