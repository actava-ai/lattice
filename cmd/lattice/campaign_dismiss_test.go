package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

func TestDismiss(t *testing.T) {
	home := endedHome(t) // campaign c has ended
	now := time.Now().UTC()
	res := pool.Discovery{ID: "f1", Campaign: "c", Unit: "a", Agent: campaign.AgentName("c", "a", 2), Headline: "wrong", At: now.Add(-time.Hour)}
	hub := func(string) feedFn {
		return func(context.Context) ([]pool.Discovery, error) { return []pool.Discovery{res}, nil }
	}
	ctx := t.Context()
	if _, err := dismissOutput(ctx, []string{"c", "f1", "wrong", "seed"}, hub); err == nil || !strings.Contains(err.Error(), "campaign c has ended; its data is in ") || !strings.HasSuffix(err.Error(), "/campaigns/c/") {
		t.Errorf("ended: err = %v", err)
	}
	if _, err := dismissOutput(ctx, []string{"c", "f1"}, hub); !strings.Contains(campaignGroup.misuse("dismiss", []string{"c", "f1"}, err).Error(), "dismiss <id> <finding>") {
		t.Errorf("no reason: err = %v, want usage", err)
	}

	// a running campaign: the unit started and not yet ended
	dir := campaign.Dir(home, "r")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := campaign.Log{Path: filepath.Join(dir, "state.jsonl")}
	if err := log.Append(campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: campaign.AgentName("r", "a", 1), Box: "r-w001"}); err != nil {
		t.Fatal(err)
	}
	res.Campaign, res.Agent = "r", campaign.AgentName("r", "a", 1)
	out, err := dismissOutput(ctx, []string{"r", "f1", "wrong", "seed"}, hub)
	if err != nil || !strings.HasPrefix(out, "dismissed a/1; no runner drives campaign r") {
		t.Fatalf("running: %q, %v", out, err)
	}
	es, _ := os.ReadDir(filepath.Join(campaign.LocalRoot(home, "r"), "feed", "r"))
	if len(es) != 1 {
		t.Fatalf("records = %d", len(es))
	}
	rec, err := pod.Record(campaign.LocalRoot(home, "r"), "r", strings.TrimSuffix(es[0].Name(), ".json"))
	if err != nil || rec.Reason != "wrong seed" || rec.Agent != "lattice" {
		t.Fatalf("record %+v, %v", rec, err)
	}
	if got := findings.Fold([]pool.Discovery{res, rec}, nil); got[0].Status != findings.Dismissed {
		t.Errorf("fold: %+v", got)
	}
	if _, err := dismissOutput(ctx, []string{"r", "nope", "x"}, hub); err == nil || err.Error() != "dismiss: no finding nope" {
		t.Errorf("unknown: err = %v", err)
	}

	// restore: the dismiss above is only in the laptop's box, which restore
	// reads too; the finding is named by the short id the board shows
	if _, err := restoreOutput(ctx, []string{"r"}, hub); !strings.Contains(campaignGroup.misuse("restore", []string{"r"}, err).Error(), "restore <id> <finding>") {
		t.Errorf("restore without a finding: err = %v, want usage", err)
	}
	out, err = restoreOutput(ctx, []string{"r", "a/1", "it", "was", "fine"}, hub)
	if err != nil || !strings.HasPrefix(out, "restored a/1; no runner drives campaign r") {
		t.Fatalf("restore: %q, %v", out, err)
	}
	recs, _ := pod.Feed(campaign.LocalRoot(home, "r"), "r", 0)
	var restore pool.Discovery
	for _, r := range recs {
		if r.Action == "restore" {
			restore = r
		}
	}
	if restore.Agent != "lattice" || restore.Target != "f1" || restore.Reason != "it was fine" {
		t.Errorf("restore record = %+v", restore)
	}
	if got := findings.Fold(append([]pool.Discovery{res}, recs...), nil); got[0].Status != findings.Open {
		t.Errorf("fold: %+v", got)
	}
	if _, err := restoreOutput(ctx, []string{"r", "a/1"}, hub); err == nil || err.Error() != "restore: a/1 is not dismissed" {
		t.Errorf("a second restore (its record only in the box): err = %v", err)
	}
	if _, err := restoreOutput(ctx, []string{"c", "a/1"}, hub); err == nil || !strings.Contains(err.Error(), "campaign c has ended") {
		t.Errorf("restore in an ended campaign: err = %v", err)
	}
}

// x in the dashboard goes through the campaign's own code, and the source
// is a gridview.Dismisser.
func TestCampaignSourceDismiss(t *testing.T) {
	home := endedHome(t)
	var _ gridview.Dismisser = (*campaignSource)(nil)
	spec, log, err := campaign.Load(home, "c")
	if err != nil {
		t.Fatal(err)
	}
	src := &campaignSource{id: "c", spec: spec, log: log, ended: true}
	if err := func() error { _, err := src.Dismiss(t.Context(), "old", "why"); return err }(); err == nil || !strings.Contains(err.Error(), "campaign c has ended") {
		t.Errorf("ended: %v", err)
	}
	var _ gridview.Restorer = (*campaignSource)(nil)
	if err := func() error { _, err := src.Restore(t.Context(), "old", ""); return err }(); err == nil || !strings.Contains(err.Error(), "campaign c has ended") {
		t.Errorf("restore ended: %v", err)
	}
}
