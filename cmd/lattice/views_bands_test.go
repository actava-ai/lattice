package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/pool"
)

// A done unit's line is its result: its representative finding
// before its summary.md's headline, which is often boilerplate; the
// headline when it has no finding.
func TestUnitLineFindingBeforeHeadline(t *testing.T) {
	for _, tc := range []struct {
		name  string
		found map[string]string
		want  string
	}{
		{"a finding", map[string]string{"a": "IC50 38 nM vs CDK9"}, "IC50 38 nM vs CDK9"},
		{"no finding", nil, "Written 2026-12-09 by the unit."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, home := endedSource(t)
			writeFile(t, filepath.Join(campaign.ResultsDir(home, "c1"), "a", "summary.md"), "# a\nWritten 2026-12-09 by the unit.\n")
			us := campaign.UnitState{State: campaign.Done, Attempts: 1}
			if got := src.unitLine("a", us, map[string]pool.Status{}, tc.found); got != tc.want {
				t.Errorf("line %q, want %q", got, tc.want)
			}
		})
	}
}

// An ended campaign's snapshot is in bands: a unit it never ran says why,
// each unit carries its attempt, time and needs, and the report line says
// why there is none.
func TestEndedCampaignInBands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	spec := "[campaign]\npool = \"p\"\nretries = \"0\"\n\n[unit.fit]\nitems = [\"lr\", \"wd\"]\ncmd = \"true\"\n\n[unit.sum]\ncmd = \"true\"\nneeds = [\"fit\"]\n"
	at := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	writeSpecCampaign(t, home, "c1", spec, "")
	loaded, log, err := campaign.Load(home, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Append(
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "fit-002", Attempt: 1},
		campaign.Event{At: at.Add(time.Minute), Ev: campaign.EvStarted, Unit: "fit-001", Attempt: 1},
		campaign.Event{At: at.Add(2 * time.Minute), Ev: campaign.EvFailed, Unit: "fit-002", Attempt: 1, Note: "exit 1"},
		campaign.Event{At: at.Add(3 * time.Minute), Ev: campaign.EvRetry, Unit: "fit-002"},
		campaign.Event{At: at.Add(4 * time.Minute), Ev: campaign.EvDone, Unit: "fit-001", Attempt: 1, SpendUSD: 1.25},
		campaign.Event{At: at.Add(5 * time.Minute), Ev: campaign.EvStarted, Unit: "fit-002", Attempt: 2},
		campaign.Event{At: at.Add(7 * time.Minute), Ev: campaign.EvFailed, Unit: "fit-002", Attempt: 2, Note: "exit 1"},
		campaign.Event{At: at.Add(8 * time.Minute), Ev: campaign.EvStopped},
	); err != nil {
		t.Fatal(err)
	}
	src := &campaignSource{id: "c1", spec: loaded, log: log, ended: true, now: func() time.Time { return at.Add(time.Hour) }}
	snap, err := src.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	names := func(bs []gridview.Band) []string {
		var out []string
		for _, b := range bs {
			out = append(out, b.Name+": "+b.Bond)
		}
		return out
	}
	if got := names(snap.Bands); !slices.Equal(got, []string{"fit: ", "sum: sum needs all 2 fit"}) {
		t.Errorf("bands %q", got)
	}
	// The band runs from fit-002's first attempt, though it was retried,
	// to its last end.
	if b := snap.Bands[0]; b.Done != 1 || b.Failed != 1 || b.Spent != 1.25 || b.Ran != 7*time.Minute {
		t.Errorf("fit's numbers %+v", b)
	}
	cells := map[string]gridview.Cell{}
	for _, c := range snap.Cells {
		cells[c.ID] = c
	}
	if c := cells["sum"]; c.Line != "not run: 1 of its 2 needs failed, and on_fail is stop" || c.Unit.NeedsText != "needs 2 fit, 1 failed" || c.Word != "not run" {
		t.Errorf("sum: line %q, needs %q, word %q", c.Line, c.Unit.NeedsText, c.Word)
	}
	if u := cells["fit-001"].Unit; u.Item != "lr" || u.Attempt != 1 || u.Attempts != 1 || u.Ran != 3*time.Minute || !u.Ended.Equal(at.Add(4*time.Minute)) {
		t.Errorf("fit-001's info %+v", u)
	}
	if snap.Report != "" || snap.NoReport == "" {
		t.Errorf("report %q, why none %q", snap.Report, snap.NoReport)
	}
}
