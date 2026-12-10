package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// podCampaign makes campaign id of two units under home, owned by adm,
// with evs in its log; with runner, a runner holds it until the test ends.
func podCampaign(t *testing.T, home, id string, runner bool, evs ...campaign.Event) {
	t.Helper()
	dir := campaign.Dir(home, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"p\"\n[unit.u]\ncount = \"2\"\ncmd = \"true\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := campaign.SetOwner(home, id, "adm"); err != nil {
		t.Fatal(err)
	}
	log := campaign.Log{Path: filepath.Join(dir, "state.jsonl")}
	if err := log.Append(evs...); err != nil {
		t.Fatal(err)
	}
	if runner {
		release, err := campaign.HoldRunner(home, id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
}

// Every Ctl of this binary tells of the dead worker pods it drops, not
// only a campaign's runner: the hook is the package's. The pods of one
// campaign dropped together make one report to its owner, which says what
// is true of that campaign: its units run again when a runner drives it,
// and nothing does until a resume when it is paused, has no runner or has
// ended. A box of no campaign is not reported.
func TestCampaignPodsGoneReportsFromAnyCtl(t *testing.T) {
	if poolctl.PodGone == nil {
		t.Fatal("poolctl.PodGone is not set: a grid view or the MCP server that drops a dead pod would tell no one")
	}
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	at := time.Now().UTC()
	started := campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "u-001", Attempt: 1, Agent: "x-u-001-1", Box: "x-w001"}
	done := func(unit string) campaign.Event { return campaign.Event{At: at, Ev: campaign.EvDone, Unit: unit} }
	podCampaign(t, home, "run", true, started)
	podCampaign(t, home, "norunner", false, started)
	podCampaign(t, home, "paused", true, started, campaign.Event{At: at, Ev: campaign.EvPaused})
	podCampaign(t, home, "ended", false, done("u-001"), done("u-002"))
	old := fileReport
	t.Cleanup(func() { fileReport = old })
	var reports []string
	fileReport = func(owner, id, state, text string) error {
		reports = append(reports, owner+" "+id+" "+state+": "+text)
		return nil
	}
	worker := func(id string) poolctl.Box { return poolctl.Box{Slots: 4, Campaign: id} }
	poolctl.PodGone(map[string]poolctl.Box{
		"run-w003": worker("run"), "run-w001": worker("run"), "norunner-w001": worker("norunner"),
		"paused-w002": worker("paused"), "ended-w001": worker("ended"), "a1": {Agents: []string{"a1"}},
	})
	poolctl.PodGone(map[string]poolctl.Box{"run-w004": worker("run")})
	want := []string{
		"adm ended progress: campaign ended: worker pod ended-w001's sandbox ended and lattice dropped it. The campaign has ended, so nothing runs its units again until it is resumed: lattice campaign resume ended",
		"adm norunner progress: campaign norunner: worker pod norunner-w001's sandbox ended and lattice dropped it. No runner drives the campaign, so nothing runs its units again until it is resumed: lattice campaign resume norunner",
		"adm paused progress: campaign paused: worker pod paused-w002's sandbox ended and lattice dropped it. The campaign is paused, so nothing runs its units again until it is resumed: lattice campaign resume paused",
		"adm run progress: campaign run: the sandboxes of 2 worker pods (run-w001, run-w003) ended; lattice dropped them, their units run again and other pods can start",
		"adm run progress: campaign run: worker pod run-w004's sandbox ended; lattice dropped it, its units run again and another pod can start",
	}
	if !slices.Equal(reports, want) {
		t.Errorf("reports:\n%s\nwant:\n%s", strings.Join(reports, "\n"), strings.Join(want, "\n"))
	}
}
