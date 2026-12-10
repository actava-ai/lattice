package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/pool"
)

// A refresh re-reads only the campaign whose log changed: the others come
// from the cache, so earlier campaigns shown with e cost a stat each.
func TestHomeFoldCacheRereadsOnlyAChangedLog(t *testing.T) {
	home := t.TempDir()
	done := `{"ev":"done","unit":"a"}` + "\n"
	writeCampaign(t, home, "one", done, time.Hour)
	writeCampaign(t, home, "two", done, time.Hour)
	s := &homeSource{home: home}
	for range 2 {
		if _, err := s.Snapshot(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if s.folds.reads != 2 {
		t.Fatalf("two refreshes read %d logs, want 2", s.folds.reads)
	}
	p := filepath.Join(campaign.Dir(home, "two"), "state.jsonl")
	if err := os.WriteFile(p, []byte(done+`{"ev":"stopped"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Snapshot(t.Context())
	if s.folds.reads != 3 {
		t.Errorf("after one log changed, %d reads in all, want 3", s.folds.reads)
	}
}

// Campaigns from before this session are counted, the newest named in
// words, and shown only after ShowEarlier, after this session's and
// marked as earlier.
func TestHomeEarlierCampaigns(t *testing.T) {
	home := t.TempDir()
	done := `{"ev":"done","unit":"a"}` + "\n"
	writeCampaign(t, home, "old", done, 3*time.Hour)
	writeCampaign(t, home, "older", done, 5*time.Hour)
	writeCampaign(t, home, "now", "", 0)
	s := &homeSource{home: home, since: time.Now().Add(-time.Hour)}
	snap, _ := s.Snapshot(t.Context())
	if len(snap.Cells) != 1 || snap.Home.Earlier != 2 || snap.Home.EarlierShown || !strings.HasPrefix(snap.Home.Last, "old finished ") {
		t.Fatalf("before e: %d cells, home %+v", len(snap.Cells), snap.Home)
	}
	s.ShowEarlier(true)
	snap, _ = s.Snapshot(t.Context())
	var ids []string
	for _, c := range snap.Cells {
		ids = append(ids, c.ID)
		if c.Site.Earlier != (c.ID != "now") {
			t.Errorf("%s: earlier %v", c.ID, c.Site.Earlier)
		}
	}
	if strings.Join(ids, " ") != "now old older" || !snap.Home.EarlierShown || snap.Home.Facts[0] != "1 campaign" {
		t.Errorf("after e: cells %v, home %+v", ids, snap.Home)
	}
}

// A campaign's short name, pool and kept findings reach its site: the
// newest finding flagged high is the one its record shows.
func TestHomeSiteOfAnEndedCampaign(t *testing.T) {
	home := t.TempDir()
	spec := "[campaign]\npool = \"science\"\nname = \"melting-pts\"\n\n[unit.a]\ncmd = \"true\"\n"
	at := time.Date(2026, 12, 9, 0, 20, 0, 0, time.UTC)
	log := `{"at":"2026-12-09T00:20:00Z","ev":"started","unit":"a","attempt":1}` + "\n" + `{"ev":"done","unit":"a","spend_usd":3}` + "\n"
	writeSpecCampaign(t, home, "c1208", spec, log)
	feed := []pool.Discovery{
		{At: at.Add(time.Minute), Agent: "c1208-a-1", Campaign: "c1208", Unit: "a", Importance: pool.High, Headline: "flagged, older", ID: "f1"},
		{At: at.Add(2 * time.Minute), Agent: "c1208-a-1", Campaign: "c1208", Unit: "a", Importance: "normal", Headline: "plain, newer", ID: "f2"},
	}
	b, _ := json.Marshal(feed)
	if err := os.WriteFile(filepath.Join(campaign.Dir(home, "c1208"), campaign.FeedFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	snap, _ := (&homeSource{home: home}).Snapshot(t.Context())
	site := snap.Cells[0].Site
	if site == nil || site.Name != "melting-pts" || site.Pool != "science" || site.Findings != 2 || site.Finding != "flagged, older" ||
		!site.Started.Equal(at) || site.Running || snap.Cells[0].State != gridview.Done {
		t.Errorf("site %+v", site)
	}
	if want := []string{"1 campaign", "n = 1 unit", "★ 2", "$3.00"}; strings.Join(snap.Home.Facts, "|") != strings.Join(want, "|") {
		t.Errorf("facts %q, want %q", snap.Home.Facts, want)
	}
}

// A report that comes home after the log's last line reaches the record:
// the fold is read again when the results change.
func TestHomeFoldCacheSeesALateReport(t *testing.T) {
	home := t.TempDir()
	writeCampaign(t, home, "done", `{"ev":"done","unit":"a"}`+"\n", time.Hour)
	s := &homeSource{home: home}
	snap, _ := s.Snapshot(t.Context())
	if h := snap.Cells[0].Site.Headline; h != "" {
		t.Fatalf("headline %q before the report", h)
	}
	res := campaign.ResultsDir(home, "done")
	if err := os.MkdirAll(res, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(res, campaign.ReportFile), []byte("# Report\n\nAll 1 units agree.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, _ = s.Snapshot(t.Context())
	if h := snap.Cells[0].Site.Headline; h != "All 1 units agree." || s.folds.reads != 2 {
		t.Errorf("after the report: headline %q, %d reads; want it, and 2", h, s.folds.reads)
	}
}

// A campaign whose runner stopped with units left has not ended: its
// record keeps its live counts and how long so far.
func TestHomeRunnerStoppedIsLive(t *testing.T) {
	home := t.TempDir()
	s := &homeSource{home: home}
	writeCampaign(t, home, "stalled", `{"at":"2026-12-09T00:20:00Z","ev":"started","unit":"a","attempt":1}`+"\n", time.Minute)
	snap, _ := s.Snapshot(t.Context())
	for _, c := range snap.Cells {
		if c.ID != "stalled" {
			continue
		}
		if c.State != gridview.Waiting || !c.Site.Running || !c.Site.Ended.IsZero() || c.Site.Working != 1 {
			t.Errorf("a stopped runner's site: state %s, %+v", c.State, c.Site)
		}
		return
	}
	t.Fatalf("no stalled campaign in %+v", snap.Cells)
}

// The header's facts count campaigns, not the local agents' tile, which
// is the first cell.
func TestHomeFactsLeaveOutTheLocalAgents(t *testing.T) {
	home := t.TempDir()
	writeCampaign(t, home, "one", `{"ev":"done","unit":"a","spend_usd":12}`+"\n", time.Minute)
	writeCampaign(t, home, "two", "", 0)
	s := &homeSource{home: home, local: []*board.Agent{{Name: "api-auth", Status: "working"}, {Name: "web-nav", Status: "waiting"}}}
	snap, _ := s.Snapshot(t.Context())
	if len(snap.Cells) != 3 || snap.Cells[0].ID != localCell || snap.Cells[0].Site != nil {
		t.Fatalf("cells %+v, want the local agents first", snap.Cells)
	}
	if want := "2 campaigns|n = 2 units|$12"; strings.Join(snap.Home.Facts, "|") != want {
		t.Errorf("facts %q, want %q", snap.Home.Facts, want)
	}
}
