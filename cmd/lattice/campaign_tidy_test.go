package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/pool"
)

// tidyNow is the clock of the tidy campaign's fixture, a Monday afternoon
// in the machine's own time zone: its log, its accounts' readings and the
// source that reads them are all set by it, so no test of the view
// depends on the day, the hour or the zone it runs in.
var tidyNow = time.Date(2026, 12, 7, 15, 0, 0, 0, time.Local)

// tidyCampaign is a running campaign c1203 of 47 units on a budget, read
// by the real campaign source at tidyNow: 37 done (1 after a failed
// attempt), 5 running, 4 queued (1 retrying), 1 failed; $71.30 spent, 6
// units ended in the last 10 minutes; 12 findings, 2 flagged; and one
// account of each of the four kinds signed in, all fine, the
// subscription's week 71% used.
func tidyCampaign(t *testing.T, budget string) *campaignSource {
	t.Helper()
	home := codexImportEnv(t)
	spec := "[campaign]\npool = \"science\"\nretries = \"1\"\nbudget_usd = \"" + budget + "\"\nunit_time = \"2h\"\npause_on_fail = [\"reflect-*\"]\n\n[unit.u]\ncount = \"47\"\ngoal = \"work {i}\"\n"
	writeSpecCampaign(t, home, "c1203", spec, "")
	writeAuth(t, accounts.CodexHome(home, "gpt"), chatGPTLogin("a", "r", tidyNow))
	for _, a := range []accounts.Account{{Name: "me", Kind: accounts.OAuth, Max: 20}, {Name: "work-key", Kind: accounts.APIKey}, {Name: "gpt", Kind: accounts.ChatGPT, Max: 10}, {Name: "oai", Kind: accounts.OpenAIKey}} {
		a.Added = tidyNow
		if err := accounts.Add(home, a, "sk-test-"+a.Name); err != nil {
			t.Fatal(err)
		}
	}
	week := accounts.Reading{At: tidyNow.Add(-3 * time.Minute), Windows: []accounts.Window{{Name: accounts.Week, Used: 0.71, Resets: tidyNow.Add(72 * time.Hour), At: tidyNow.Add(-3 * time.Minute)}}}
	if err := accounts.SaveReading(home, "me", week); err != nil {
		t.Fatal(err)
	}
	loaded, log, err := campaign.Load(home, "c1203")
	if err != nil {
		t.Fatal(err)
	}
	now := tidyNow
	unit := func(i int) string { return fmt.Sprintf("u-%03d", i) }
	agent := func(i, attempt int) string { return campaign.AgentName("c1203", unit(i), attempt) }
	var evs []campaign.Event
	run := func(at time.Time, i, attempt int, account string) {
		evs = append(evs, campaign.Event{At: at, Ev: campaign.EvStarted, Unit: unit(i), Attempt: attempt, Agent: agent(i, attempt), Box: "c1203-w001", Account: account})
	}
	hour := now.Add(-time.Hour)
	for i := 1; i <= 31; i++ { // done long ago
		run(hour, i, 1, "me")
		evs = append(evs, campaign.Event{At: hour.Add(time.Minute), Ev: campaign.EvDone, Unit: unit(i), Attempt: 1, SpendUSD: 65.30 / 31})
	}
	for i := 32; i <= 37; i++ { // done in the last 10 minutes; u-034 after a failed attempt
		attempt := 1
		if i == 34 {
			run(hour, i, 1, "me")
			evs = append(evs, campaign.Event{At: hour.Add(time.Minute), Ev: campaign.EvFailed, Unit: unit(i), Attempt: 1, Note: "exit 1"})
			attempt = 2
		}
		run(now.Add(-8*time.Minute), i, attempt, "me")
		evs = append(evs, campaign.Event{At: now.Add(-time.Duration(40-i) * time.Minute), Ev: campaign.EvDone, Unit: unit(i), Attempt: attempt, SpendUSD: 1})
	}
	for i, account := range map[int]string{38: "me", 39: "me", 40: "work-key", 41: "work-key", 42: "gpt"} {
		run(now.Add(-41*time.Minute), i, 1, account)
	}
	run(hour, 45, 1, "me") // retrying
	evs = append(evs, campaign.Event{At: hour.Add(time.Minute), Ev: campaign.EvFailed, Unit: unit(45), Attempt: 1, Note: "exit 1"})
	for attempt := 1; attempt <= 2; attempt++ { // out of attempts
		run(hour, 46, attempt, "me")
		evs = append(evs, campaign.Event{At: hour.Add(time.Minute), Ev: campaign.EvFailed, Unit: unit(46), Attempt: attempt, Note: "exit 1"})
	}
	slices.SortStableFunc(evs, func(a, b campaign.Event) int { return a.At.Compare(b.At) })
	if err := log.Append(evs...); err != nil {
		t.Fatal(err)
	}
	var feed []pool.Discovery
	for i := 1; i <= 12; i++ {
		d := pool.Discovery{ID: fmt.Sprintf("f%02d", i), Campaign: "c1203", Unit: unit(i), Agent: agent(i, 1), Headline: fmt.Sprintf("finding %d", i), At: now.Add(-time.Duration(i) * time.Minute)}
		if i <= 2 {
			d.Importance = pool.High
		}
		feed = append(feed, d)
	}
	b, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(campaign.Dir(home, "c1203"), campaign.FeedFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return &campaignSource{id: "c1203", spec: loaded, log: log, ended: true, now: func() time.Time { return tidyNow }}
}

// spread is left and right on a line w-1 columns wide, as the header sets
// its title and its state.
func spread(left, right string, w int) string {
	return left + strings.Repeat(" ", w-1-lipgloss.Width(left)-lipgloss.Width(right)) + right
}

// tidyEnds is when the fixture should end, by its pace at tidyNow: nine
// units left at six in ten minutes.
const tidyEnds = "ends about 15:15"

const tidyCounts = "37 of 47 done, 5 running"

// checkTidyStats checks a frame's progress lines (1 or 2 of them) or, with
// lines 0, its cards, and returns the row under them, where the accounts
// line is.
func checkTidyStats(t *testing.T, rows []string, w, lines int) int {
	t.Helper()
	bar, rest, _ := strings.Cut(strings.TrimPrefix(rows[1], " "), "  ")
	switch lines {
	case 1:
		parts := strings.Split(rest, "   ")
		if strings.Trim(bar, "█▓▒░") != "" || len(parts) != 3 || parts[0] != tidyCounts || parts[1] != "$71.30 of $150" || parts[2] != tidyEnds {
			t.Errorf("progress line %q, want a bar, %q, the money and the end, three spaces between them", rows[1], tidyCounts)
		}
		return 2
	case 2:
		money, end, _ := strings.Cut(strings.TrimPrefix(rows[2], " "), ", ")
		if strings.Trim(bar, "█▓▒░") != "" || rest != tidyCounts || money != "$71.30 of $150" || end != tidyEnds {
			t.Errorf("progress lines %q, want a bar and %q, then the money and the end after a comma", rows[1:3], tidyCounts)
		}
		if lipgloss.Width(rows[1]) != w-1 {
			t.Errorf("the bar does not fill its line: %q", rows[1])
		}
		return 3
	}
	cell := func(row string) []string {
		var out []string
		for c := range strings.SplitSeq(strings.Trim(row, " │"), "││") {
			out = append(out, strings.TrimSpace(c))
		}
		return out
	}
	if got, want := cell(rows[2]), []string{"Done", "Running", "Failed", "Spend", "Ends"}; !slices.Equal(got, want) {
		t.Errorf("card labels %q, want %q", got, want)
	}
	values := cell(rows[3])
	if !slices.Equal(values, []string{"37 of 47", "5", "1", "$71.30 of $150", "about 15:15"}) {
		t.Errorf("card values %q", values)
	}
	if !strings.HasSuffix(rows[4], "─ $1.93 a unit ┘└"+strings.Repeat("─", (w-2)/5-4-len("6 units in 10 min"))+" 6 units in 10 min ┘") {
		t.Errorf("the cards' bottom border lacks the cost of a unit and the pace: %q", rows[4])
	}
	return 5
}

// The approved layout through the real campaign source, at the
// dashboard pane's widths and a terminal's own: the title with where it
// runs, the progress facts on one line or two, the accounts line under
// them or under the cards, the legend as the one place that counts units
// by state, the lists and the short help bar.
func TestCampaignViewIsTheApprovedLayout(t *testing.T) {
	src := tidyCampaign(t, "150")
	const (
		title = " Campaign c1203  pool science, 0 worker pods"
		accts = " accounts  ● 4 ok, most used: me, week 71% used   A details"
	)
	for _, tc := range []struct {
		w     int
		title string
		lines int // the progress lines; 0 for the cards
		accts string
	}{
		{54, " Campaign c1203  pool science", 2, ""}, // under 80 columns A still opens the accounts
		{60, title, 2, ""},
		{76, title, 1, ""},
		{90, title, 1, accts},
		{120, title, 1, accts},
		{160, title, 0, accts},
		{200, title, 0, accts},
	} {
		t.Run(fmt.Sprint(tc.w), func(t *testing.T) {
			out, err := gridview.Frame(t.Context(), src, tc.w, 30, "")
			if err != nil {
				t.Fatal(err)
			}
			rows := strings.Split(ansi.Strip(out), "\n")
			top := strings.Join(rows[:7], "\n")
			for i, r := range rows {
				if lipgloss.Width(strings.TrimRight(r, " ")) > tc.w-1 {
					t.Errorf("row %d is %d wide on %d columns: %q", i, lipgloss.Width(r), tc.w, r)
				}
			}
			if want := spread(tc.title, "● running", tc.w); rows[0] != want {
				t.Errorf("title\n got %q\nwant %q", rows[0], want)
			}
			at := checkTidyStats(t, rows, tc.w, tc.lines)
			if tc.accts == "" && strings.HasPrefix(rows[at], " accounts") || tc.accts != "" && rows[at] != tc.accts {
				t.Errorf("under the progress lines or the cards\n got %q\nwant %q", rows[at], tc.accts)
			}
			// The legend counts every state on the map, on as many lines as
			// that takes; the lists follow under one blank line.
			legend, failed := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, " ✖ 1 failed") }), slices.Index(rows, " Failed (1)")
			if legend < 0 || failed < legend+2 {
				t.Fatalf("no legend above the Failed list:\n%s", strings.Join(rows, "\n"))
			}
			counted := strings.Join(rows[legend:failed-1], "\n")
			for _, state := range []string{"✖ 1 failed", "★ 2 flagged", "▲ 1 retrying", "► 5 working", "◆ 1 recovered", "■ 34 done", "· 3 queued"} {
				if !strings.Contains(counted, state) {
					t.Errorf("the legend does not count %q:\n%s", state, counted)
				}
			}
			// The Results table follows the Failed list: a line a
			// unit, flagged first, with its n and when under 80 columns.
			under := slices.DeleteFunc(slices.Clone(rows[failed-1:failed+6]), func(r string) bool { return r == "" })
			want := []string{" Failed (1)", " 1 ✖ u-046           failed after 2 attempts: exit 1", " Results · 12 findings", "   unit       n   at     finding", " ★ u-001      1   14:59  finding 1"}
			if tc.w < 80 {
				want = []string{" Failed (1)", " 1 ✖ u-046           failed after 2 attempts: exit 1", " Results · 12 findings · ★ first", " ★ u-001    finding 1"}
			}
			for i, w := range want {
				if rows[failed-1] != "" || i >= len(under) || !strings.HasPrefix(under[i], w) {
					t.Errorf("under the legend\n got %q\nwant a blank line, then %q", rows[failed-1:failed+6], want)
					break
				}
			}
			if len(rows) != 30 {
				t.Errorf("the view is %d rows on 30", len(rows))
			}
			bar := " Enter open · n next ✖ ★ ● · Tab results · ? keys · q quit"
			if tc.w == 54 { // Enter open is the first item to go
				bar = " n next ✖ ★ ● · Tab results · ? keys · q quit"
			}
			if want := bar; rows[len(rows)-1] != want {
				t.Errorf("help bar %q, want %q", rows[len(rows)-1], want)
			}
			// What left the top: the rules, the per-state counts, the findings'
			// count, and under 160 columns the cost of a unit and the pace.
			for _, gone := range []string{"overtime", "pauses when", "queued ·", "✖ ·", "◆", "findings ·", "/unit", "at end", "updated", "rests to", "Units planned", "Recovered", "Accounts"} {
				if strings.Contains(top, gone) {
					t.Errorf("%q is at the top of the view:\n%s", gone, top)
				}
			}
			if tc.lines > 0 && (strings.Contains(top, "a unit") || strings.Contains(top, "10 min") || strings.Contains(strings.Join(rows[:at+1], ""), "·")) {
				t.Errorf("under 160 columns the top says the cost of a unit or the pace, or has a dot:\n%s", top)
			}
		})
	}
}

// The spend a campaign heads for is on screen only when it would pass the
// budget, at every width: after the money on the progress lines and in
// the Spend card.
func TestCampaignViewHeadsPastItsBudget(t *testing.T) {
	src := tidyCampaign(t, "75")
	for _, tc := range []struct {
		w    int
		want string
	}{
		{60, " $71.30 of $75, heading for $80, ends about 15:15\n"},
		{90, "   $71.30 of $75, heading for $80   ends about 15:15\n"},
		{120, "   $71.30 of $75, heading for $80   ends about 15:15\n"},
		{200, "│ $71.30 of $75, heading for $80 "},
	} {
		out, err := gridview.Frame(t.Context(), src, tc.w, 30, "")
		if err != nil {
			t.Fatal(err)
		}
		if top := strings.Join(strings.Split(ansi.Strip(out), "\n")[:5], "\n"); !strings.Contains(top, tc.want) {
			t.Errorf("at %d columns no %q in\n%s", tc.w, tc.want, top)
		}
	}
	calm, err := gridview.Frame(t.Context(), tidyCampaign(t, "150"), 120, 30, "")
	if err != nil || strings.Contains(calm, "heading for") {
		t.Errorf("within its budget the view says where it heads (%v)", err)
	}
}

// The source gives the title and where the campaign runs apart, and its
// rules one each for the Keys page; lattice campaign status still prints
// the rules, and now the cost of a unit and, while it runs, the pace,
// which a dashboard under 160 columns no longer shows.
func TestCampaignRulesAndPaceHaveAPlace(t *testing.T) {
	src := tidyCampaign(t, "150")
	snap, err := src.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Title != "Campaign c1203" || snap.Where != "pool science, 0 worker pods" {
		t.Errorf("title %q, where %q", snap.Title, snap.Where)
	}
	if want := []string{"units overtime at 2h", "pauses when reflect-* fails"}; !slices.Equal(snap.Rules, want) {
		t.Errorf("rules %q, want %q", snap.Rules, want)
	}
	out := captureOut(t, func() error { return campaignStatusAt(t.Context(), []string{"c1203"}, tidyNow) })
	for _, want := range []string{
		"campaign c1203 (pool science): running · 37/47 done · 5 running",
		"\n  cost: $1.93 a unit\n  pace: 6 units in 10 min\n",
		"\n  watch: units overtime at 2h, pauses when reflect-* fails\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("campaign status lacks %q:\n%s", want, out)
		}
	}
	// Once it has ended it still says what a unit cost, and no pace: its
	// last units ended within the pace's 10 minutes, but nothing runs.
	if err := src.log.Append(campaign.Event{At: tidyNow, Ev: campaign.EvStopped}); err != nil {
		t.Fatal(err)
	}
	out = captureOut(t, func() error { return campaignStatusAt(t.Context(), []string{"c1203"}, tidyNow) })
	if !strings.Contains(out, ": stopped ·") || !strings.Contains(out, "\n  cost: $1.93 a unit\n") || strings.Contains(out, "pace:") {
		t.Errorf("an ended campaign's status:\n%s", out)
	}
}

// Where a campaign runs is the title's clauses, parted by commas: its
// pool, its worker pods while it runs, and its units on Codex when it has
// any; narrow, whole clauses go from the end and the name stays.
func TestCampaignTitleSaysWhereItRuns(t *testing.T) {
	home := codexImportEnv(t)
	spec := "[campaign]\npool = \"science\"\n\n[unit.a]\ngoal = \"x\"\n\n[unit.b]\ngoal = \"y\"\ntool = \"codex\"\n"
	writeSpecCampaign(t, home, "c7", spec, "")
	loaded, log, err := campaign.Load(home, "c7")
	if err != nil {
		t.Fatal(err)
	}
	src := &campaignSource{id: "c7", spec: loaded, log: log, ended: true}
	snap, err := src.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Title != "Campaign c7" || snap.Where != "pool science, 0 worker pods, 1 units on Codex" {
		t.Fatalf("running: title %q, where %q", snap.Title, snap.Where)
	}
	for w, want := range map[int]string{
		80: " Campaign c7  pool science, 0 worker pods, 1 units on Codex",
		54: " Campaign c7  pool science, 0 worker pods",
		42: " Campaign c7  pool science",
		24: " Campaign c7",
	} {
		out, err := gridview.Frame(t.Context(), src, w, 24, "")
		if err != nil {
			t.Fatal(err)
		}
		head, _, _ := strings.Cut(ansi.Strip(out), "\n")
		if head != spread(want, "● running", w) {
			t.Errorf("at %d columns the title is %q, want %q then the state", w, head, want)
		}
	}
	at := time.Now().UTC()
	if err := log.Append(
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "a", Attempt: 1}, campaign.Event{At: at, Ev: campaign.EvDone, Unit: "a", Attempt: 1},
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "b", Attempt: 1}, campaign.Event{At: at, Ev: campaign.EvDone, Unit: "b", Attempt: 1},
	); err != nil {
		t.Fatal(err)
	}
	if snap, err = src.Snapshot(t.Context()); err != nil || snap.Title != "Campaign c7" || snap.Where != "pool science" {
		t.Errorf("ended: title %q, where %q (%v)", snap.Title, snap.Where, err)
	}
}

// statBlock is the rows of a frame between its title and its accounts
// line: the summary, the facts or the progress lines.
func statBlock(t *testing.T, frame string, w int) []string {
	t.Helper()
	rows := strings.Split(ansi.Strip(frame), "\n")
	at := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, " accounts  ") || strings.HasPrefix(r, " ▤ ") })
	if at < 2 {
		t.Fatalf("no report or accounts line under the statistics:\n%s", strings.Join(rows[:min(8, len(rows))], "\n"))
	}
	for i, r := range rows[:at+1] {
		if lipgloss.Width(r) > w-1 || strings.Contains(r, "…") {
			t.Errorf("row %d is %d wide on %d columns, or cut: %q", i, lipgloss.Width(r), w, r)
		}
	}
	return rows[1:at]
}

// An ended campaign's summary, as the real source writes it, is one line
// at the dashboard's widths: a narrow pane drops the end time,
// then the cost a unit, then the budget, then says the interval short;
// only a pane too narrow for that wraps it at its dots, and no word of
// what it keeps is cut.
func TestEndedCampaignSummaryIsNeverCut(t *testing.T) {
	src := tidyCampaign(t, "150")
	if err := src.log.Append(campaign.Event{At: tidyNow, Ev: campaign.EvStopped}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Snapshot(t.Context())
	if err != nil || snap.Summary != "n = 47 · succeeded 37/38 (97%, 95% CI 87–100%) · ★ 12 · $71.30 of $150.00 · $1.93 a unit · Δt 1h · 15:00" {
		t.Fatalf("summary %q (%v)", snap.Summary, err)
	}
	short := " n = 47 · succeeded 37/38 (87–100%) · ★ 12 · $71.30 · Δt 1h"
	for w, want := range map[int][]string{
		54:  {" n = 47 · succeeded 37/38 (87–100%) · ★ 12 · $71.30", " Δt 1h"},
		64:  {short},
		90:  {" n = 47 · succeeded 37/38 (97%, 95% CI 87–100%) · ★ 12 · $71.30 of $150.00 · Δt 1h"},
		100: {" n = 47 · succeeded 37/38 (97%, 95% CI 87–100%) · ★ 12 · $71.30 of $150.00 · $1.93 a unit · Δt 1h"},
		200: {" " + snap.Summary},
	} {
		out, err := gridview.Frame(t.Context(), src, w, 30, "")
		if err != nil {
			t.Fatal(err)
		}
		if block := statBlock(t, out, w); !slices.Equal(block, want) {
			t.Errorf("at %d columns the summary is\n%q\nwant\n%q", w, block, want)
		}
	}
}
