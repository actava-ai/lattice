package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
)

// A campaign's money and time in words: what it spent of its budget and
// a unit always; its pace, when it ends and the spend it heads for only
// from two units ended in the last 10 minutes; the end only while new
// units start; the spend it heads for only when that passes the budget.
func TestFactsOf(t *testing.T) {
	t.Setenv("LATTICE_HOME", t.TempDir())
	now := time.Date(2026, 12, 3, 16, 0, 0, 0, time.Local)
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	sum := campaign.Summary{State: "running", Planned: 12, Done: 4, Running: 2, Pending: 4, SpentUSD: 8, BudgetUSD: 150}
	start := campaign.Event{At: ago(60), Ev: campaign.EvStarted, Unit: "a"}
	units := map[string]campaign.UnitState{"a": {State: campaign.Done}, "b": {State: campaign.Done}, "c": {State: campaign.Done}, "d": {State: campaign.Done}}
	two := []campaign.Event{start, {At: ago(5), Ev: campaign.EvDone, Unit: "a", SpendUSD: 2}, {At: ago(2), Ev: campaign.EvDone, Unit: "b", SpendUSD: 2}}
	for _, tc := range []struct {
		name   string
		evs    []campaign.Event
		budget float64
		held   bool
		want   progressFacts
	}{
		{"nothing ended lately: no estimate", []campaign.Event{start, {At: ago(40), Ev: campaign.EvDone, Unit: "a"}}, 150, false,
			progressFacts{spend: "$8.00 of $150", perUnit: "$2.00 a unit"}},
		{"one ended lately: no estimate", []campaign.Event{start, {At: ago(40), Ev: campaign.EvDone, Unit: "a"}, {At: ago(2), Ev: campaign.EvDone, Unit: "b", SpendUSD: 2}}, 150, false,
			progressFacts{spend: "$8.00 of $150", perUnit: "$2.00 a unit"}},
		{"two ended lately", two, 150, false,
			progressFacts{spend: "$8.00 of $150", perUnit: "$2.00 a unit", pace: "2 units in 10 min", ends: "about 16:30"}},
		{"heading past the budget", two, 15, false,
			progressFacts{spend: "$8.00 of $15", heading: "heading for $20", perUnit: "$2.00 a unit", pace: "2 units in 10 min", ends: "about 16:30"}},
		{"exactly the budget is not past it", two, 20, false,
			progressFacts{spend: "$8.00 of $20", perUnit: "$2.00 a unit", pace: "2 units in 10 min", ends: "about 16:30"}},
		{"no budget: nothing to pass", two, 0, false,
			progressFacts{spend: "$8.00 spent", perUnit: "$2.00 a unit", pace: "2 units in 10 min", ends: "about 16:30"}},
		{"held (paused, or no runner): no end to head for", two, 15, true,
			progressFacts{spend: "$8.00 of $15", perUnit: "$2.00 a unit", pace: "2 units in 10 min"}},
		{"two in its first minute: too soon", []campaign.Event{{At: ago(1), Ev: campaign.EvStarted, Unit: "a"}, {At: now, Ev: campaign.EvDone, Unit: "a"}, {At: now, Ev: campaign.EvDone, Unit: "b"}}, 150, false,
			progressFacts{spend: "$8.00 of $150", perUnit: "$2.00 a unit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sum := sum
			sum.BudgetUSD = tc.budget
			if got := factsOf(sum, &campaign.State{Units: units}, tc.evs, tc.held, now); got != tc.want {
				t.Errorf("facts\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
	none := factsOf(campaign.Summary{State: "running", Planned: 3}, &campaign.State{}, nil, false, now)
	if none != (progressFacts{spend: "$0.00 spent"}) {
		t.Errorf("nothing done yet: %+v", none)
	}
}

// The header word says a pause, a ceiling and the runner's rate-limit
// brake, which it reads from runner.json.
func TestStateNote(t *testing.T) {
	for _, tc := range []struct {
		name    string
		st      campaign.State
		brake   int
		accts   []string
		running int
		want    string
		held    bool
	}{
		{"paused", campaign.State{Paused: true, Ceiling: 24}, 0, nil, 12, "paused, no new starts", true},
		{"a ceiling", campaign.State{Ceiling: 24}, 0, nil, 12, "12 at once (cap 24)", false},
		{"the brake under the ceiling", campaign.State{Ceiling: 24}, 12, nil, 12, "12 at once (cap 12, halved after a rate limit)", false},
		{"the brake alone", campaign.State{}, 5, nil, 5, "5 at once (cap 5, halved after a rate limit)", false},
		{"the ceiling under the brake", campaign.State{Ceiling: 8}, 12, nil, 8, "8 at once (cap 8)", false},
		{"nothing holds it", campaign.State{}, 0, nil, 30, "", false},
		{"two accounts braked", campaign.State{Ceiling: 24}, 0, []string{"acct1", "acct3"}, 12, "12 at once (cap 24) · acct1, acct3 halved after a rate limit", false},
		{"three accounts braked", campaign.State{}, 0, []string{"a", "b", "c"}, 12, "3 accounts halved after a rate limit", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := campaign.WriteBeat(dir, campaign.Beat{At: time.Now(), Cap: tc.brake, Braked: tc.accts}); err != nil {
				t.Fatal(err)
			}
			note, held := stateNote(dir, &tc.st, tc.running)
			if note != tc.want || held != tc.held {
				t.Errorf("note %q held %v, want %q %v", note, held, tc.want, tc.held)
			}
		})
	}
}

// A running campaign's view reads the brake its runner recorded, and gives
// progress lines whose counts act as its cards.
func TestCampaignViewSaysTheBrake(t *testing.T) {
	src, home := endedSource(t) // nothing done yet, a runner holds it
	if err := src.log.Append(campaign.Event{At: time.Now().UTC(), Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: "c1-a-1", Box: "c1-w001"}); err != nil {
		t.Fatal(err)
	}
	if err := campaign.WriteBeat(campaign.Dir(home, "c1"), campaign.Beat{At: time.Now(), Cap: 3}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "running" || snap.StateNote != "1 at once (cap 3, halved after a rate limit)" || snap.StateHeld {
		t.Errorf("state %q note %q held %v", snap.State, snap.StateNote, snap.StateHeld)
	}
	p := snap.Progress
	if p == nil || p.Planned != 1 || p.Running != 1 || p.Finished.Label != "Done" || p.Active.Label != "Running" || p.Spend != "$0.00 spent" || p.Ends != "" {
		t.Fatalf("progress %+v", p)
	}
	for _, c := range []gridview.Stat{p.Finished, p.Active} {
		i := slices.IndexFunc(snap.Stats, func(s gridview.Stat) bool { return s.Label == c.Label })
		if i < 0 || !slices.Equal(snap.Stats[i].States, c.States) {
			t.Errorf("count %q filters %v, and its card is not among %+v", c.Label, c.States, snap.Stats)
		}
	}
}

// One count: an ended campaign's summary counts its findings
// as its list does, withdrawn ones included (★ 3).
func TestEndedSummaryCountsAsTheList(t *testing.T) {
	home := endedHome(t)
	spec, log, err := campaign.Load(home, "c")
	if err != nil {
		t.Fatal(err)
	}
	src := &campaignSource{id: "c", spec: spec, log: log, ended: true}
	snap, err := src.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	count := gridview.FindingsCount(snap.Recent)
	if count != "3 findings (2 withdrawn) · 1 ★" || !strings.Contains(snap.Summary, " · ★ 3 · ") {
		t.Errorf("summary %q, list %q", snap.Summary, count)
	}
	if snap.Progress != nil {
		t.Errorf("an ended campaign has progress lines")
	}
}

// The units that ended without a result have a card of their own after
// Failed, only when there are any; a click on it filters to them.
func TestCampaignStatsNoResultCard(t *testing.T) {
	t.Setenv("LATTICE_HOME", t.TempDir())
	sum := campaign.Summary{State: "running", Planned: 12, Done: 4, Running: 2, Pending: 6}
	labels := func(hollow int) (out []string, card gridview.Stat) {
		stats, _ := campaignStats(sum, hollow, &campaign.State{}, nil, false, time.Now())
		for _, s := range stats {
			out = append(out, s.Label)
			if s.Label == "No result" {
				card = s
			}
		}
		return out, card
	}
	if got, _ := labels(0); slices.Contains(got, "No result") {
		t.Errorf("no unit without a result, yet the cards are %q", got)
	}
	got, card := labels(2)
	want := []string{"Done", "Running", "Failed", "No result", "Spend"}
	if !slices.Equal(got, want) || card.Value != "2" || !slices.Equal(card.States, []string{gridview.Hollow}) {
		t.Errorf("cards %q, No result %+v; want %q with 2 units that filter to %s", got, card, want, gridview.Hollow)
	}
}

// The units without a result are counted at every width while the
// campaign runs: by the legend, the one place that counts units by state,
// and at 160 columns or more in a card of their own too.
func TestCampaignViewCountsNoResultAtEveryWidth(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	writeSpecCampaign(t, home, "c1", "[campaign]\npool = \"p\"\n\n[unit.u]\ncount = \"4\"\ngoal = \"work {i}\"\n", "")
	spec, log, err := campaign.Load(home, "c1")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	if err := log.Append(
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "u-001", Attempt: 1, Agent: "c1-u-001-1"},
		campaign.Event{At: at, Ev: campaign.EvDone, Unit: "u-001", Attempt: 1, NoAnswer: true},
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "u-002", Attempt: 1, Agent: "c1-u-002-1"},
		campaign.Event{At: at, Ev: campaign.EvDone, Unit: "u-002", Attempt: 1, NoAnswer: true},
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "u-003", Attempt: 1, Agent: "c1-u-003-1"},
	); err != nil {
		t.Fatal(err)
	}
	src := &campaignSource{id: "c1", spec: spec, log: log, ended: true}
	for _, tc := range []struct {
		w     int
		cards bool
	}{{60, false}, {140, false}, {160, true}, {200, true}} {
		t.Run(fmt.Sprint(tc.w), func(t *testing.T) {
			out, err := gridview.Frame(t.Context(), src, tc.w, 40, "")
			if err != nil {
				t.Fatal(err)
			}
			plain := ansi.Strip(out)
			rows := strings.Split(plain, "\n")
			if !strings.Contains(plain, "□ 2 ended without a result") {
				t.Errorf("the legend does not count them:\n%s", plain)
			}
			if !tc.cards {
				if !strings.Contains(rows[1], "2 of 4 done, 1 running") || strings.Contains(plain, "│ No result") || strings.Contains(rows[1], "no result") {
					t.Errorf("under 160 columns the progress line says how far, and only the legend counts them:\n%s", strings.Join(rows[:5], "\n"))
				}
				return
			}
			at := slices.IndexFunc(rows, func(r string) bool { return strings.Contains(r, "│ Failed") }) // the cards' label row
			if at < 0 || at+1 >= len(rows) {
				t.Fatalf("at %d columns no cards:\n%s", tc.w, strings.Join(rows[:5], "\n"))
			}
			failed, card, spend := strings.Index(rows[at], "│ Failed"), strings.Index(rows[at], "│ No result"), strings.Index(rows[at], "│ Spend")
			if card < failed || spend < card || !strings.HasPrefix(rows[at+1][card:], "│ 2 ") {
				t.Errorf("at %d columns no No result card with 2 after Failed:\n%s", tc.w, strings.Join(rows[:5], "\n"))
			}
		})
	}
}
