package gridview

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/accounts"
)

// tidySnapshot is the campaign of the approved layout: 47
// units, 37 done (2 recovered, 2 flagged), 5 running (1 waiting, 1 idle),
// 3 queued (1 retrying), 1 failed, 1 skipped; 12 findings, 2 flagged; one
// account of each of the four kinds, all fine.
func tidySnapshot() Snapshot {
	// Taken at the accounts' fixed clock: their windows and ages are read
	// against it, never against the day the test runs.
	s := Snapshot{Title: "Campaign c1203", Where: "pool science, 3 worker pods", State: "running", Taken: quotaAt, Now: true, AlertsTitle: "Failed"}
	add := func(n int, state string) {
		for range n {
			s.Cells = append(s.Cells, Cell{ID: fmt.Sprintf("u-%02d", len(s.Cells)+1), State: state})
		}
	}
	add(33, Done)
	add(2, Recovered)
	add(2, Found)
	add(3, Working)
	add(1, Idle)
	add(1, Waiting)
	add(2, Queued)
	add(1, Retrying)
	add(1, Failed)
	add(1, Skipped)
	done := Stat{Label: "Done", Value: "37 of 47", States: []string{Done, Recovered, Found, Hollow}}
	running := Stat{Label: "Running", Value: "5", States: []string{Working, Background, Idle, Waiting, Stalled}}
	s.Stats = []Stat{done, running, {Label: "Failed", Value: "1", States: []string{Failed}},
		{Label: "Spend", Value: "$71.30 of $150", Note: "$1.93 a unit"}, {Label: "Ends", Value: "about 16:20", Note: "6 units in 10 min"}}
	s.Progress = &Progress{Planned: 47, Done: 37, Failed: 1, Skipped: 1, Running: 5, Queued: 3, Finished: done, Active: running,
		Spend: "$71.30 of $150", Ends: "about 16:20"}
	s.Alerts = []Item{{Unit: "u-46", State: Failed, Text: "failed after 3 attempts"}}
	for i := range 12 {
		it := Item{ID: fmt.Sprintf("f%d", i), Unit: fmt.Sprintf("u-%02d", i+1), State: Done, Text: fmt.Sprintf("finding %d", i)}
		if i < 2 {
			it.State = Found
		}
		s.Recent = append(s.Recent, it)
	}
	s.Accounts = []accounts.Entry{subMe, acct("work-key", accounts.APIKey, 2, 0), chatGPT, openAI}
	return s
}

// tidyModel is the approved layout's campaign in a grid's dashboard pane,
// w columns by 30 rows, so q leaves the grid.
func tidyModel(t *testing.T, s Snapshot, w int) *Model {
	t.Helper()
	m := New(t.Context(), &fakeSource{snap: s})
	m.onQuit = func(context.Context) error { return nil }
	update(t, m, tea.WindowSizeMsg{Width: w, Height: 30}, snapMsg{s: s})
	return m
}

// spread is left and right on a line w-1 columns wide, as the header sets
// its title and its state.
func spread(left, right string, w int) string {
	return left + strings.Repeat(" ", w-1-lipgloss.Width(left)-lipgloss.Width(right)) + right
}

// The approved layout, line by line, at the widths of the
// dashboard's pane (54 to 110 columns) and of a terminal of its own: the
// title with where it runs, the progress facts on one line or two, the
// accounts line under them, the legend, a blank line above each list, and
// the short help bar. Under 160 columns no line of it has a dot between
// its parts, and nothing is cut.
func TestApprovedLayout(t *testing.T) {
	const (
		title    = " Campaign c1203  pool science, 3 worker pods"
		counts   = "37 of 47 done, 5 running"
		accts    = " accounts  ● 4 ok, most used: me, week 71% used   A details"
		legend   = " ✖ 1 failed  ● 1 waiting  ★ 2 flagged  ▲ 1 retrying"
		findings = " 12 findings, 2 flagged ★   Tab read"
		help     = " Enter open · n next ✖ ★ ● · ? keys · q leave grid"
	)
	one := func(bar string) []string {
		return []string{" " + bar + "  " + counts + "   $71.30 of $150   ends about 16:20"}
	}
	two := func(bar string) []string {
		return []string{" " + bar + "  " + counts, " $71.30 of $150, ends about 16:20"}
	}
	for _, tc := range []struct {
		w     int
		top   []string // the rows from the title down to the accounts line
		cards bool
	}{
		{54, slices.Concat([]string{spread(" Campaign c1203  pool science", "● running", 54)}, two(bar26), []string{" accounts  ● 4 ok   A details"}), false},
		{60, slices.Concat([]string{spread(title, "● running", 60)}, two(bar32), []string{accts}), false},
		{76, slices.Concat([]string{spread(title, "● running", 76)}, one(bar12), []string{accts}), false},
		{90, slices.Concat([]string{spread(title, "● running", 90)}, one(bar26), []string{accts}), false},
		{120, slices.Concat([]string{spread(title, "● running", 120)}, one(strings.Repeat("█", 31)+"▓–▒▒▒▒░░░"), []string{accts}), false},
		{160, []string{spread(title, "● running", 160)}, true},
		{200, []string{spread(title, "● running", 200)}, true},
	} {
		t.Run(fmt.Sprint(tc.w), func(t *testing.T) {
			m := tidyModel(t, tidySnapshot(), tc.w)
			rows := strings.Split(ansi.Strip(m.View()), "\n")
			if len(rows) != 30 {
				t.Fatalf("the view is %d rows on 30", len(rows))
			}
			for i, r := range rows {
				if lipgloss.Width(strings.TrimRight(r, " ")) > tc.w-1 {
					t.Errorf("row %d is %d wide on %d columns: %q", i, lipgloss.Width(r), tc.w, r)
				}
			}
			if got := rows[:len(tc.top)]; !slices.Equal(got, tc.top) {
				t.Errorf("the top\n got %q\nwant %q", got, tc.top)
			}
			if tc.cards {
				cw := (tc.w - 2) / 5
				cell := func(s string) string { return "│ " + s + strings.Repeat(" ", cw-3-lipgloss.Width(s)) + "│" }
				plain := "└" + strings.Repeat("─", cw-2) + "┘"
				noted := func(s string) string { return "└" + strings.Repeat("─", cw-4-lipgloss.Width(s)) + " " + s + " ┘" }
				want := []string{
					" " + strings.Repeat("┌"+strings.Repeat("─", cw-2)+"┐", 5),
					" " + cell("Done") + cell("Running") + cell("Failed") + cell("Spend") + cell("Ends"),
					" " + cell("37 of 47") + cell("5") + cell("1") + cell("$71.30 of $150") + cell("about 16:20"),
					" " + plain + plain + plain + noted("$1.93 a unit") + noted("6 units in 10 min"),
					accts,
				}
				if got := rows[1:6]; !slices.Equal(got, want) {
					t.Errorf("the cards and the accounts line\n got %q\nwant %q", got, want)
				}
			}
			at := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, " ✖ 1 failed") })
			if at < 0 || !tc.cards && !strings.HasPrefix(rows[at], legend) {
				t.Fatalf("no legend %q:\n%s", legend, strings.Join(rows, "\n"))
			}
			at += m.legendRows() - 1 // the legend wraps rather than leave a state out (TestLegendWrapsAndLeavesNoStateOut)
			under := []string{"", " Failed (1)", " 1 ✖ u-46            failed after 3 attempts", "", findings, "   ★ u-01            finding 0", "   ★ u-02            finding 1", "   ■ u-03            finding 2"}
			if got := rows[at+1 : at+1+len(under)]; !slices.Equal(got, under) {
				t.Errorf("under the legend\n got %q\nwant %q", got, under)
			}
			if rows[29] != help {
				t.Errorf("help bar %q, want %q", rows[29], help)
			}
			if !tc.cards {
				for _, r := range slices.Concat(tc.top, []string{findings, help}) {
					if r != help && strings.Contains(r, "·") || strings.Contains(r, "…") { // the help parts its items with dots
						t.Errorf("a dot or a cut in %q", r)
					}
				}
			}
		})
	}
}

// On its own (lattice campaign view) the same bar ends with q quit.
func TestDefaultHelpBarOnItsOwn(t *testing.T) {
	m := sizedModel(t, tidySnapshot(), 60, 30)
	if got, want := lastRow(m.View()), "Enter open · n next ✖ ★ ● · ? keys · q quit"; got != want {
		t.Errorf("help bar %q, want %q", got, want)
	}
}

// When rows are spare, a blank line goes above each list before any list
// grows, the upper list's first; with none spare the lists keep every row
// they had. A row above the first list that is empty already (the hidden
// focus line's) is its blank line.
func TestListsHaveABlankLineAbove(t *testing.T) {
	const failed, findings = " Failed (1)", " 12 findings, 2 flagged ★   Tab read"
	for _, tc := range []struct {
		name       string
		spare      int
		blankAbove bool
		blanks     [2]bool // above the Failed list, above the findings
		found      int     // findings drawn
	}{
		{"no spare row", 0, false, [2]bool{false, false}, 4},
		{"one spare row: above the Failed list", 1, false, [2]bool{true, false}, 4},
		{"two: above each list", 2, false, [2]bool{true, true}, 4},
		{"three: the findings grow", 3, false, [2]bool{true, true}, 5},
		{"the row above is empty, no spare row", 0, true, [2]bool{false, false}, 4},
		{"the row above is empty, one spare row: above the findings", 1, true, [2]bool{false, true}, 4},
		{"the row above is empty, two: the findings grow", 2, true, [2]bool{false, true}, 5},
		{"the map's lines took the findings' rows", -2, false, [2]bool{false, false}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tidyModel(t, tidySnapshot(), 60)
			m.zones = nil
			rows := strings.Split(strings.TrimSuffix(ansi.Strip(m.lists(tc.spare, 10, tc.blankAbove)), "\n"), "\n")
			at, ft := slices.Index(rows, failed), slices.Index(rows, findings)
			if at < 0 || ft < at {
				t.Fatalf("no lists:\n%s", strings.Join(rows, "\n"))
			}
			if got := [2]bool{at > 0 && rows[at-1] == "", rows[ft-1] == ""}; got != tc.blanks {
				t.Errorf("blank above the Failed list and the findings %v, want %v:\n%s", got, tc.blanks, strings.Join(rows, "\n"))
			}
			if got := len(rows) - 1 - ft; got != tc.found {
				t.Errorf("%d findings drawn, want %d", got, tc.found)
			}
			if want := 2 + 5 + max(tc.spare, 0) + min(tc.spare, 0); len(rows) != want {
				t.Errorf("the lists take %d rows, want %d", len(rows), want)
			}
			// The zones are on the rows drawn, blank lines counted.
			for _, want := range []struct {
				kind zoneKind
				y    int
			}{{zAlert, 10 + at + 1}, {zFinding, 10 + ft + 1}} {
				i := slices.IndexFunc(m.zones, func(z zone) bool { return z.kind == want.kind })
				if i < 0 || m.zones[i].y0 != want.y {
					t.Errorf("zone kind %d: %+v, want its first on row %d", want.kind, m.zones, want.y)
				}
			}
		})
	}
}

// In the view itself the hidden focus line's row is the blank above the
// Failed list; once the cursor moves the line shows there and the map
// above it stays where it was.
func TestFocusRowIsTheBlankAboveTheLists(t *testing.T) {
	m := tidyModel(t, tidySnapshot(), 60)
	before := strings.Split(ansi.Strip(m.View()), "\n")
	legend := slices.IndexFunc(before, func(r string) bool { return strings.HasPrefix(r, " ✖ 1 failed") }) + m.legendRows() - 1 // its last line
	if got := before[legend+1 : legend+3]; !slices.Equal(got, []string{"", " Failed (1)"}) {
		t.Fatalf("under the legend %q, want one blank line then the Failed list", got)
	}
	send(t, m, "down", "up")
	after := strings.Split(ansi.Strip(m.View()), "\n")
	if !slices.Equal(before[:legend+1], after[:legend+1]) || after[legend+1] != " ▸ ■ u-01  done" || len(after) != len(before) {
		t.Errorf("after a move the row under the legend is %q, want the focus line, the map as it was", after[legend+1])
	}
	m = tidyModel(t, tidySnapshot(), 60)
	clickZone(t, m, zoneOf(t, m, zCell, 3, ""))
	if rows := strings.Split(ansi.Strip(m.View()), "\n"); rows[legend+1] != " ▸ ■ u-04  done" {
		t.Errorf("after a click on a unit the row under the legend is %q, want its focus line", rows[legend+1])
	}
}

// The mouse still hits what it points at after the lines moved: the
// accounts line under the progress lines or the cards, the counts, the
// lists' rows under their blank lines, the key after the findings' title
// and the help bar's items, at every width of the layout.
func TestZonesFollowTheMovedLines(t *testing.T) {
	for _, w := range []int{54, 60, 76, 90, 120, 160, 200} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			m := tidyModel(t, tidySnapshot(), w)
			rows := strings.Split(ansi.Strip(m.View()), "\n")
			row := func(prefix string) int {
				return slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, prefix) })
			}
			for _, tc := range []struct {
				kind zoneKind
				i    int
				key  string
				y    int
				text string
			}{
				{zAccounts, 0, "", row(" accounts  "), "accounts"},
				{zAlert, 0, "", row(" 1 ✖ u-46"), "failed after 3 attempts"},
				{zFinding, 0, "", row("   ★ u-01"), "finding 0"},
				{zFinding, 2, "", row("   ■ u-03"), "finding 2"},
				{zKey, 0, "tab", row(" 12 findings"), "Tab read"},
				{zKey, 0, "?", 29, "? keys"},
				{zKey, 0, "q", 29, "q leave grid"},
			} {
				z := zoneOf(t, m, tc.kind, tc.i, tc.key)
				if z.y0 != tc.y || !strings.Contains(textAt(m, z), tc.text) {
					t.Errorf("zone of %q is on row %d showing %q, want row %d", tc.text, z.y0, textAt(m, z), tc.y)
				}
			}
			click(t, m, 5, row(" 1 ✖ u-46"))
			click(t, m, 5, row(" 1 ✖ u-46"))
			if m.detailFor != "u-46" {
				t.Errorf("two clicks on the Failed line opened %q", m.detailFor)
			}
			send(t, m, "esc")
			click(t, m, 5, row("   ■ u-03"))
			click(t, m, 5, row("   ■ u-03"))
			if !m.inList || m.listSel != 2 {
				t.Errorf("two clicks on the third finding: in the findings %v at %d", m.inList, m.listSel)
			}
			send(t, m, "tab")
			click(t, m, 3, row(" accounts  "))
			if !m.acctOpen {
				t.Error("a click on the accounts line did not open the page")
			}
		})
	}
}
