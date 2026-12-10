package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/pool"
)

// A pool's cells are agents, not units, and its cards for working, waiting
// and done agents filter the map when clicked.
func TestPoolSnapshotSaysAgentsAndItsCardsFilter(t *testing.T) {
	sts := []pool.Status{{Name: "a1", State: pool.Working}, {Name: "a2", State: pool.Waiting}, {Name: "a3", State: pool.Done}}
	snap := poolSnapshot("p", sts, nil)
	if snap.Noun != "agent" {
		t.Errorf("noun %q, want agent", snap.Noun)
	}
	want := map[string][]string{
		"Agents": gridview.Order, "Working": {gridview.Working}, "Waiting": {gridview.Waiting}, "Done": {gridview.Done}, "Spend": nil,
	}
	for _, c := range snap.Stats {
		if !slices.Equal(c.States, want[c.Label]) {
			t.Errorf("card %s stands for %v, want %v", c.Label, c.States, want[c.Label])
		}
	}
	out, err := gridview.Frame(t.Context(), &staticSource{snap: snap}, 120, 30, "")
	if err != nil || !strings.Contains(out, "one cell per agent") {
		t.Errorf("legend does not say one cell per agent (%v):\n%s", err, out)
	}
}

// A unit's state line: state, attempt with its failures, spend, box,
// account; the first of the detail's lines, which the view pins.
func TestUnitStateLine(t *testing.T) {
	for _, tc := range []struct {
		name string
		us   campaign.UnitState
		want string
	}{
		{"fresh", campaign.UnitState{State: campaign.Running, Attempts: 1, Box: "pod7", SpendUSD: 0.5}, "running · attempt 1 · $0.500 · pod pod7"},
		{"retried on an account", campaign.UnitState{State: campaign.Running, Attempts: 3, Fails: 2, Box: "pod7", Account: "acct2", SpendUSD: 12.3456},
			"running · attempt 3 (2 failed) · $12.346 · pod pod7 · account acct2"},
		{"local", campaign.UnitState{State: campaign.Done, Attempts: 1, Box: campaign.LocalBox}, "done · attempt 1 · $0.000 · ⌂ local"},
		{"no box", campaign.UnitState{State: campaign.Pending}, "pending · attempt 0 · $0.000 · pod -"},
	} {
		if got := unitStateLine(tc.us); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	src, _ := endedSource(t)
	d, err := src.Detail(t.Context(), "a")
	if err != nil || len(d.Lines) == 0 || !strings.HasPrefix(d.Lines[0], "pending · attempt 0") {
		t.Errorf("detail lines %q (%v): the state line is not first", d.Lines, err)
	}
}

// An ended campaign's report line is its report's title, without control
// characters or markdown marks; "" with no report.
func TestReportTitleIsCleaned(t *testing.T) {
	src, home := endedSource(t)
	if got := src.reportTitle(); got != "" {
		t.Fatalf("no report: %q", got)
	}
	path := filepath.Join(campaign.ResultsDir(home, "c1"), campaign.ReportFile)
	writeFile(t, path, "# unit synth\n\n=== summary.md ===\n## **Pilot** `report`\x07 on   NVDA\n\nbody\n")
	if got, want := src.reportTitle(), "Pilot report on NVDA"; got != want {
		t.Errorf("title %q, want %q", got, want)
	}
}
