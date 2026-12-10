package main

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// A campaign lists its failed units under Failed and nothing else: a
// running unit, waiting on an answer or not, is in neither list, and a
// finding flagged high leads Findings, ★, while the campaign runs as after
// it ends.
func TestCampaignItemsListFailedAndLeadWithFlagged(t *testing.T) {
	feed := []pool.Discovery{
		{Unit: "a", Importance: "normal", Headline: "a note"},
		{Unit: "b", Importance: pool.High, Headline: "the plan is wrong"},
		{Unit: "b", Importance: pool.High, Headline: "the plan is wrong"}, // recorded twice: listed once
	}
	for _, tc := range []struct {
		name           string
		units          map[string]campaign.UnitState
		failed, recent []string // units, in order
	}{
		{"running: a flagged finding leads Findings", map[string]campaign.UnitState{
			"a": {State: campaign.Done}, "b": {State: campaign.Running}, "c": {State: campaign.Running},
		}, nil, []string{"b", "a"}},
		{"running: a running unit is in neither", map[string]campaign.UnitState{
			"a": {State: campaign.Done}, "b": {State: campaign.Done}, "c": {State: campaign.Running, Agent: "c-1"},
		}, nil, []string{"b", "a"}},
		{"running: a failed unit is in Failed", map[string]campaign.UnitState{
			"a": {State: campaign.Done}, "b": {State: campaign.Running}, "c": {State: campaign.Failed, Attempts: 3, Note: "no data"},
		}, []string{"c"}, []string{"b", "a"}},
		{"ended: the same", map[string]campaign.UnitState{
			"a": {State: campaign.Done}, "b": {State: campaign.Done}, "c": {State: campaign.Failed, Attempts: 3, Note: "no data"},
		}, []string{"c"}, []string{"b", "a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := campaign.Spec{Units: []campaign.Unit{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
			st := &campaign.State{Units: tc.units}
			failed, recent := campaignItems(spec, st, campaign.FoldFeed(st, feed), time.Now())
			if got := itemUnits(failed); !slices.Equal(got, tc.failed) {
				t.Errorf("failed %v, want %v", got, tc.failed)
			}
			if got := itemUnits(recent); !slices.Equal(got, tc.recent) {
				t.Errorf("findings %v, want %v", got, tc.recent)
			}
			for _, it := range recent {
				if want := map[bool]string{true: gridview.Found, false: gridview.Done}[it.Unit == "b"]; it.State != want {
					t.Errorf("finding of %s is %q, want %q", it.Unit, it.State, want)
				}
			}
			for _, it := range failed {
				if it.State != gridview.Failed {
					t.Errorf("failed unit %s is %q", it.Unit, it.State)
				}
			}
		})
	}
}

// A pool lists its agents in error, failed or lost, not waiting ones; a
// finding flagged high leads Findings, ★, and is not an alert.
func TestPoolItemsListFailedOrStuck(t *testing.T) {
	sts := []pool.Status{
		{Name: "w", State: pool.Waiting}, {Name: "e", State: pool.Error}, {Name: "f", State: pool.Failed},
		{Name: "l", State: pool.Lost}, {Name: "k", State: pool.Working}, {Name: "d", State: pool.Done},
	}
	feed := []pool.Discovery{{Agent: "d", Headline: "a note"}, {Agent: "k", Importance: pool.High, Headline: "flagged"}}
	stuck, recent := poolItems(sts, feed)
	if got := itemUnits(stuck); !slices.Equal(got, []string{"e", "f", "l"}) {
		t.Errorf("failed or stuck %v, want [e f l]", got)
	}
	if got := itemUnits(recent); !slices.Equal(got, []string{"k", "d"}) || recent[0].State != gridview.Found {
		t.Errorf("findings %v (%q first), want [k d] with k ★", got, recent[0].State)
	}
}

func itemUnits(items []gridview.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Unit)
	}
	return out
}

// An ended campaign's line: n, how many succeeded with the interval from
// five ended units, the findings, the cost and a unit, how long it ran and
// when it ended (with the date when not today).
func TestEndedSummary(t *testing.T) {
	now := time.Date(2026, 11, 30, 15, 0, 0, 0, time.Local)
	start := time.Date(2026, 11, 30, 12, 12, 29, 0, time.Local)
	evs := []campaign.Event{{At: start}, {At: start.Add(15*time.Minute + 48*time.Second)}}
	for _, tc := range []struct {
		name  string
		sum   campaign.Summary
		found int
		now   time.Time
		want  string
	}{
		{"all done", campaign.Summary{State: "finished", Planned: 99, Done: 99, SpentUSD: 27.58, BudgetUSD: 75}, 3, now,
			"n = 99 · succeeded 99/99 (95% CI 96–100%) · ★ 3 · $27.58 of $75.00 · $0.28 a unit · Δt 15m · 12:28"},
		{"some failed", campaign.Summary{State: "finished", Planned: 41, Done: 34, Failed: 6, SpentUSD: 48.2}, 0, now,
			"n = 41 · succeeded 34/40 (85%, 95% CI 71–93%) · $48.20 · $1.42 a unit · Δt 15m · 12:28"},
		{"under five ended: no interval", campaign.Summary{State: "budget", Planned: 12, Done: 3}, 0, now.AddDate(0, 0, 2),
			"n = 12 · succeeded 3/3 · $0.00 · Δt 15m · Nov 30 12:28"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := endedSummary(tc.sum, 0, evs, tc.found, tc.now); got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
	for d, want := range map[time.Duration]string{40 * time.Second: "40 s", 16 * time.Minute: "16 min", 2*time.Hour + 5*time.Minute: "2 h 05 min"} {
		if got := span(d); got != want {
			t.Errorf("span(%v) = %q, want %q", d, got, want)
		}
	}
}

// The grid's Claude and a Claude admiral bypass permissions, as campaign
// cells do; a copilot admiral keeps its interactive mode.
func TestAdmiralsBypassPermissions(t *testing.T) {
	if cmd := consoleCmd(&lattice.Lattice{}); !strings.Contains(cmd, "claude --permission-mode bypassPermissions;") {
		t.Errorf("grid console: %q", cmd)
	}
}

// --paste takes a token or key someone already has, without claude
// setup-token, and tells its kind from its prefix.
func TestAccountsAddPaste(t *testing.T) {
	t.Setenv("LATTICE_HOME", t.TempDir())
	for name, secret := range map[string]string{"shared-sub": "sk-ant-oat01-abc", "shared-key": "sk-ant-api03-xyz"} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.WriteString(secret + "\n")
		w.Close()
		old := os.Stdin
		os.Stdin = r
		err = accountsAdd(t.Context(), []string{name, "--paste"})
		os.Stdin = old
		if err != nil {
			t.Fatal(err)
		}
	}
	as, err := accounts.Load(logx.Home())
	if err != nil || len(as) != 2 || as[0].Kind != accounts.APIKey || as[1].Kind != accounts.OAuth {
		t.Errorf("accounts %+v %v: want shared-key an API key, shared-sub a subscription", as, err)
	}
}

// A flagged finding from an attempt the unit has since left is listed after
// the open ones, superseded and not Found, and flags no cell.
func TestCampaignItemsListAStaleFindingLast(t *testing.T) {
	feed := []pool.Discovery{
		{ID: "s1", Agent: "c-b-1", Campaign: "c", Unit: "b", Importance: pool.High, Headline: "old claim", At: time.Unix(300, 0)},
		{ID: "o1", Agent: "c-a-1", Campaign: "c", Unit: "a", Importance: "normal", Headline: "a note", At: time.Unix(100, 0)},
	}
	st := &campaign.State{Units: map[string]campaign.UnitState{
		"a": {State: campaign.Done, Attempts: 1}, "b": {State: campaign.Done, Attempts: 2},
	}}
	_, recent := campaignItems(campaign.Spec{Units: []campaign.Unit{{ID: "a"}, {ID: "b"}}}, st, campaign.FoldFeed(st, feed), time.Now())
	if got := itemUnits(recent); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("findings %v, want [a b]", got)
	}
	if it := recent[1]; it.Status != "superseded" || it.Why != "superseded by attempt 2" || it.State == gridview.Found || it.ID != "b/1" {
		t.Errorf("stale item = %+v", it)
	}
	if recent[0].Status != "" {
		t.Errorf("open item has status %q", recent[0].Status)
	}
}

// Only an open high finding flags a unit, and only an open finding gives a
// cell its line.
func TestHighUnitsAndUnitLinesReadOpenFindings(t *testing.T) {
	st := &campaign.State{Units: map[string]campaign.UnitState{
		"a": {State: campaign.Done, Attempts: 1}, "b": {State: campaign.Done, Attempts: 2}, "c": {State: campaign.Done, Attempts: 1}, "d": {State: campaign.Done, Attempts: 1},
	}}
	feed := []pool.Discovery{
		{ID: "1", Agent: "c-a-1", Campaign: "c", Unit: "a", Importance: pool.High, Headline: "open high", At: time.Unix(100, 0)},
		{ID: "2", Agent: "c-b-1", Campaign: "c", Unit: "b", Importance: pool.High, Headline: "stale high", At: time.Unix(200, 0)},
		{ID: "3", Agent: "c-c-1", Campaign: "c", Unit: "c", Importance: pool.High, Headline: "retracted", At: time.Unix(300, 0)},
		{ID: "4", Agent: "c-c-1", Campaign: "c", Unit: "c", Action: "retract", Target: "3", Reason: "wrong", At: time.Unix(400, 0)},
		{ID: "5", Agent: "c-d-1", Campaign: "c", Unit: "d", Importance: pool.High, Headline: "older high", At: time.Unix(500, 0)},
		{ID: "6", Agent: "c-d-1", Campaign: "c", Unit: "d", Importance: "normal", Headline: "newer note", At: time.Unix(600, 0)},
	}
	fs := campaign.FoldFeed(st, feed)
	high := highUnits(fs)
	if !high["a"] || high["b"] || high["c"] {
		t.Errorf("high = %v, want only a", high)
	}
	if got := unitCell(st.Units["b"], nil, high["b"], false); got != gridview.Done {
		t.Errorf("cell of b = %q, want Done", got)
	}
	lines := unitLines(fs)
	if lines["a"] != "open high" || lines["b"] != "" || lines["c"] != "" || lines["d"] != "older high" {
		t.Errorf("lines = %v, want a's open headline and d's flagged one before its newer note", lines)
	}
}

// A finding's history lists its replace chain and the changes aimed at it,
// oldest first, with links and why a finding was withdrawn.
func TestCampaignSourceHistory(t *testing.T) {
	src, _ := endedSource(t)
	src.feed = []pool.Discovery{
		{ID: "f1", Agent: "c1-a-1", Campaign: "c1", Unit: "a", Headline: "first take", At: time.Unix(100, 0)},
		{ID: "f2", Agent: "c1-a-1", Campaign: "c1", Unit: "a", Headline: "second take", Action: "replace", Target: "f1", At: time.Unix(200, 0)},
		{ID: "f3", Agent: "c1-a-1", Campaign: "c1", Unit: "a", Action: "retract", Target: "f2", Reason: "wrong", At: time.Unix(300, 0)},
	}
	got, err := src.History(t.Context(), "a/1")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(got, "\n")
	for _, want := range []string{"a/1 ", "first take — superseded: replaced by a/2", "second take — retracted: wrong", "replaces a/1", "replaced by a/2", "retract — retracted: wrong"} {
		if !strings.Contains(text, want) {
			t.Errorf("history lacks %q:\n%s", want, text)
		}
	}
	if longID.MatchString(text) || strings.Contains(text, "f1") || strings.Contains(text, "f3") {
		t.Errorf("history shows a full id:\n%s", text)
	}
	if full, _ := src.History(t.Context(), "f1"); strings.Join(full, "\n") != text {
		t.Errorf("history by full id differs:\n%s", strings.Join(full, "\n"))
	}
	if strings.Index(text, "first take") > strings.Index(text, "second take") {
		t.Errorf("not oldest first:\n%s", text)
	}
}

// A pool's agents retract and replace too: the pool view folds its feed, so
// a retract record is no blank item and the retracted finding is no ★ but
// listed withdrawn.
func TestPoolItemsFoldRetractions(t *testing.T) {
	at := time.Unix(100, 0).UTC()
	f := pool.Discovery{At: at, Agent: "k", Importance: pool.High, Headline: "flagged"}
	id := findings.ID(f)
	feed := []pool.Discovery{
		{At: at.Add(time.Second), Agent: "k", Action: "retract", Target: id, Reason: "wrong"},
		f,
	}
	_, recent := poolItems(nil, feed)
	if len(recent) != 1 {
		t.Fatalf("findings %+v, want only the retracted one", recent)
	}
	if it := recent[0]; it.State == gridview.Found || it.Status != findings.Retracted || it.Text != "flagged" || it.Why != "wrong" {
		t.Errorf("item %+v, want withdrawn (retracted: wrong), not ★", it)
	}
}
