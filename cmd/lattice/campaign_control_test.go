package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
)

// steerHome is a lattice home with campaign c: unit a runs on this machine,
// b ran in a worker pod and is done.
func steerHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	dir := campaign.Dir(home, "c")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\n[unit.b]\ngoal = \"y\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	log := campaign.Log{Path: filepath.Join(dir, "state.jsonl")}
	if err := log.Append(
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: campaign.AgentName("c", "a", 1), Box: campaign.LocalBox},
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "b", Attempt: 1, Agent: campaign.AgentName("c", "b", 1), Box: "c-w001"},
		campaign.Event{At: now, Ev: campaign.EvDone, Unit: "b", Attempt: 1},
	); err != nil {
		t.Fatal(err)
	}
	return home
}

// send resolves the unit's running attempt and leaves its note where that
// attempt reads it; a done unit is refused, and nothing reaches Modal.
func TestCampaignSendSteersARunningUnit(t *testing.T) {
	home := steerHome(t)
	path := campaign.SteerPath(campaign.LocalRoot(home, "c"), "c", "a")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // the local box made it when a started
		t.Fatal(err)
	}
	if err := cmdCampaign([]string{"send", "c", "a", "look", "at", "Q3"}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "look at Q3") {
		t.Errorf("note %q, %v", b, err)
	}
	err := cmdCampaign([]string{"send", "c", "b", "hello"})
	if err == nil || !strings.Contains(err.Error(), "unit b is done; nothing to steer") {
		t.Errorf("send to a done unit: %v", err)
	}
}

// pause and scale append control events the runner reads; status shows them.
func TestCampaignPauseAndScale(t *testing.T) {
	home := steerHome(t)
	for _, args := range [][]string{{"pause", "c"}, {"scale", "c", "+3"}} {
		if err := cmdCampaign(args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	_, st, err := campaign.Current(home, "c")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Paused || st.Ceiling != 4 {
		t.Errorf("paused %v, ceiling %d; want paused, 4 (1 running + 3)", st.Paused, st.Ceiling)
	}
	if err := cmdCampaign([]string{"scale", "c", "lots"}); err == nil {
		t.Error("scale lots: no error")
	}
}
