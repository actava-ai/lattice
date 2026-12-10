package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pool"
)

// endedHome is a lattice home with finished campaign c (unit a done after
// two attempts) and the feed it kept: a high finding from attempt 1, one
// from attempt 2, and a retraction of the second.
func endedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	dir := campaign.Dir(home, "c")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	log := campaign.Log{Path: filepath.Join(dir, "state.jsonl")}
	if err := log.Append(
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: campaign.AgentName("c", "a", 1), Box: "c-w001"},
		campaign.Event{At: now, Ev: campaign.EvFailed, Unit: "a", Attempt: 1},
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "a", Attempt: 2, Agent: campaign.AgentName("c", "a", 2), Box: "c-w001"},
		campaign.Event{At: now, Ev: campaign.EvDone, Unit: "a", Attempt: 2},
	); err != nil {
		t.Fatal(err)
	}
	feed := []pool.Discovery{
		{ID: "old", Campaign: "c", Unit: "a", Agent: campaign.AgentName("c", "a", 1), Headline: "stale result", Importance: pool.High, At: now.Add(-3 * time.Hour)},
		{ID: "new", Campaign: "c", Unit: "a", Agent: campaign.AgentName("c", "a", 2), Headline: "good result", Importance: pool.High, At: now.Add(-2 * time.Hour)},
		{ID: "bad", Campaign: "c", Unit: "a", Agent: campaign.AgentName("c", "a", 2), Headline: "wrong result", At: now.Add(-time.Hour)},
		{ID: "r1", Campaign: "c", Unit: "a", Agent: campaign.AgentName("c", "a", 2), Action: "retract", Target: "bad", Reason: "bad seed", At: now},
	}
	b, _ := json.Marshal(feed)
	if err := os.WriteFile(filepath.Join(dir, campaign.FeedFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestCampaignFindingsAll(t *testing.T) {
	endedHome(t)
	open, err := findingsOutput(t.Context(), []string{"c"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(open, "★ a/2 a ") || !strings.HasSuffix(strings.TrimSpace(open), "good result") || strings.Count(open, "\n") != 1 {
		t.Errorf("open only:\n%s", open)
	}
	all, err := findingsOutput(t.Context(), []string{"c", "--all"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"★ a/2 a ", "good result\n", "  a/1 a ", "wrong result — retracted: bad seed\n", "  a/3 a ", "stale result — superseded: superseded by attempt 2\n"} {
		if !strings.Contains(all, want) {
			t.Errorf("--all lacks %q:\n%s", want, all)
		}
	}
	if strings.Index(all, "good result") > strings.Index(all, "wrong result") {
		t.Errorf("--all lists the open one first:\n%s", all)
	}
	if _, err := findingsOutput(t.Context(), nil); err == nil {
		t.Error("no id: want the usage")
	}
}

func TestReportListsWhatWasWithdrawn(t *testing.T) {
	home := endedHome(t)
	dir := campaign.ResultsDir(home, "c")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, campaign.ReportFile), []byte("# unit a\n\nshort\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := withdrawnIntoReport("c"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, campaign.ReportFile))
	for _, want := range []string{"# Findings withdrawn", "- a a/1: wrong result — retracted: bad seed", "- a a/3: stale result — superseded: superseded by attempt 2"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("REPORT.md lacks %q:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "- a a/2") {
		t.Errorf("REPORT.md lists a standing finding:\n%s", b)
	}
}

func TestCampaignFindingsLineHasEvidenceAndAgentFallback(t *testing.T) {
	now := time.Now()
	fs := campaign.FoldFeed(&campaign.State{}, []pool.Discovery{
		{ID: "e", Unit: "a", Headline: "h", Evidence: "out/x.csv", At: now},
		{ID: "p", Agent: "agent-7", Headline: "pool note", At: now.Add(-time.Minute)},
	})
	got := findings.Text(fs, false, 0)
	for _, want := range []string{"  a/1 a ", "h (out/x.csv)\n", "  agent-7/1 agent-7 ", "pool note\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
}

func TestCampaignFindingsAllWithdrawn(t *testing.T) {
	home := endedHome(t)
	b, _ := json.Marshal([]pool.Discovery{
		{ID: "w", Campaign: "c", Unit: "a", Agent: campaign.AgentName("c", "a", 1), Headline: "stale", At: time.Now().Add(-time.Hour)},
	})
	if err := os.WriteFile(filepath.Join(campaign.Dir(home, "c"), campaign.FeedFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := findingsOutput(t.Context(), []string{"c"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "no open findings (1 withdrawn; --all lists them)\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if err := os.WriteFile(filepath.Join(campaign.Dir(home, "c"), campaign.FeedFile), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ = findingsOutput(t.Context(), []string{"c"}); got != "no findings yet\n" {
		t.Errorf("empty feed: %q", got)
	}
}
