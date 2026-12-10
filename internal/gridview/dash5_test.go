package gridview

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// lastRow is the bottom row of a frame: the help bar.
func lastRow(out string) string {
	rows := strings.Split(strings.TrimRight(ansi.Strip(out), "\n"), "\n")
	return strings.TrimSpace(rows[len(rows)-1])
}

// barOf is a view's help bar as its keys and, apart from them at the
// right end, how far the page is scrolled ("" when the bar does not say).
func barOf(t *testing.T, m *Model) (keys, pos string) {
	t.Helper()
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	bar := rows[len(rows)-1]
	at := strings.LastIndex(bar, "   ") // the gap before the position
	if at < 0 || bar[at+3:] != "all of it" && !strings.HasSuffix(bar, "%") {
		return strings.TrimSpace(bar), ""
	}
	if lipgloss.Width(bar) != m.w-1 {
		t.Errorf("the scroll position is not at the right end of the bar: %q on %d columns", bar, m.w)
	}
	return strings.TrimSpace(bar[:at]), bar[at+3:]
}

// n is offered whenever a ✖, ★ or ● cell is on the map, whether or not a
// Failed list exists.
func TestHelpOffersNForUrgentCells(t *testing.T) {
	for _, tc := range []struct {
		name   string
		states []string
		alert  bool // an Alert cell: working, but its name is red
		want   bool
	}{
		{"failed", []string{Failed, Done}, false, true},
		{"waiting", []string{Waiting, Done}, false, true},
		{"flagged", []string{Found, Done}, false, true},
		{"an alert cell", []string{Working}, true, true},
		{"nothing urgent", []string{Working, Done, Retrying, Queued}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Snapshot{Title: "Campaign c", State: "running"}
			for i, st := range tc.states {
				s.Cells = append(s.Cells, Cell{ID: fmt.Sprintf("u-%d", i), State: st, Alert: tc.alert})
			}
			m := New(t.Context(), &fakeSource{snap: s})
			update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: s})
			if got := strings.Contains(lastRow(m.View()), "n next ✖ ★ ●"); got != tc.want {
				t.Errorf("n offered = %v, want %v:\n%s", got, tc.want, lastRow(m.View()))
			}
		})
	}
}

// With a group open in the findings, h history stays before f, after the
// scroll hint, where it is with none open.
func TestHistoryHelpKeepsItsPlaceWithAnOpenGroup(t *testing.T) {
	snap := findingsSnapshot()
	src := &historySource{fakeSource: fakeSource{snap: snap}}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 160, Height: 40}, snapMsg{s: snap})
	send(t, m, "tab")
	for _, expanded := range []bool{false, true} {
		if expanded {
			send(t, m, "enter")
		}
		bar := lastRow(m.View())
		if scroll, h, f := strings.Index(bar, "Space/b scroll"), strings.Index(bar, "h history"), strings.Index(bar, "f flagged only"); scroll < 0 || h < scroll || f < h {
			t.Errorf("expanded %v: want scroll < h history < f in %q", expanded, bar)
		}
	}
}

// A running unit keeps its state line under the title while the log
// follows and scrolls, at 80x24 too; the log's age is in it.
func TestUnitViewPinsTheStateLine(t *testing.T) {
	src := &stepSource{fakeSource: fakeSource{snap: endedSnapshot()}, log: stepLog(200), live: true}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24}, snapMsg{s: src.snap})
	_, cmd := m.key("enter")
	update(t, m, cmd())
	check := func(when string) {
		t.Helper()
		out := ansi.Strip(m.View())
		rows := strings.Split(out, "\n")
		if len(rows) != 24 || !strings.Contains(rows[1], "running · attempt 1 · log 12 s old") {
			t.Errorf("%s: %d rows, row 1 = %q; want 24 rows and the state line under the title:\n%s", when, len(rows), rows[1], out)
		}
		if strings.Count(out, "running · attempt 1") != 1 {
			t.Errorf("%s: the state line is drawn more than once:\n%s", when, out)
		}
	}
	check("following the end")
	send(t, m, "pgup", "pgup")
	check("scrolled up")
	send(t, m, "g")
	check("at the top")
	if out := ansi.Strip(m.View()); strings.Count(out, "running · attempt 1") != 1 {
		t.Errorf("the state line scrolls as text too:\n%s", out)
	}
}

// A state line too long for the width takes a second row, no more, and the
// text scrolls in what is left.
func TestUnitViewLongStateLineTakesTwoRowsAtMost(t *testing.T) {
	line := "failed · attempt 3 (2 failed) · $12.345 · pod " + strings.Repeat("x", 30) + " · account " + strings.Repeat("a", 60)
	m := &Model{w: 60, h: 20, detail: &Detail{Lines: []string{line, "goal: g"}, LogAge: "4 min old", Log: stepLog(80), Steps: true}, detailFor: "u"}
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	if len(rows) != 20 {
		t.Fatalf("%d rows on 20:\n%s", len(rows), strings.Join(rows, "\n"))
	}
	if !strings.Contains(rows[1], "failed · attempt 3") || strings.TrimSpace(rows[3]) == "" || strings.Contains(rows[2]+rows[3], "failed · attempt 3") {
		t.Errorf("state line rows:\n%s", strings.Join(rows[:5], "\n"))
	}
}

// p shows the screen with when it was taken.
func TestPeekSaysWhenItWasTaken(t *testing.T) {
	src := &stepSource{fakeSource: fakeSource{snap: endedSnapshot()}, log: stepLog(5), live: true}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 40}, snapMsg{s: src.snap})
	_, cmd := m.key("enter")
	update(t, m, cmd())
	if out := ansi.Strip(m.View()); strings.Contains(out, "peeked") {
		t.Errorf("a screen no one peeked at:\n%s", out)
	}
	before := time.Now().Add(-time.Second)
	send(t, m, "p")
	out := ansi.Strip(m.View())
	re := regexp.MustCompile(`── screen · peeked (\d\d:\d\d:\d\d), p again ──`)
	got := re.FindStringSubmatch(out)
	if got == nil || !strings.Contains(out, "screen text") {
		t.Fatalf("peeked screen lacks its time:\n%s", out)
	}
	if at, err := time.ParseInLocation("15:04:05", got[1], time.Local); err != nil || at.Hour() != m.detail.PeekAt.Hour() || m.detail.PeekAt.Before(before) {
		t.Errorf("peek time %q, PeekAt %v", got[1], m.detail.PeekAt)
	}
	update(t, m, snapMsg{s: src.snap}) // a refresh keeps the peek and its time
	if out := ansi.Strip(m.View()); !strings.Contains(out, "peeked "+got[1]) {
		t.Errorf("a refresh lost the peek's time:\n%s", out)
	}
}

// A narrow tile drops its state word before it cuts the unit's name.
func TestNarrowTileKeepsTheWholeName(t *testing.T) {
	s := Snapshot{Title: "All campaigns", State: "running", TileH: 5, Noun: "campaign"}
	s.Cells = []Cell{{ID: "wsp-pilot-sq-long", State: Working, Word: "running", Line: "x"}, {ID: "b", State: Working, Word: "going", Line: "y"}}
	for _, tc := range []struct {
		w        int
		wantWord bool
	}{{120, true}, {50, false}} {
		m := New(t.Context(), &fakeSource{snap: s})
		update(t, m, tea.WindowSizeMsg{Width: tc.w, Height: 30}, snapMsg{s: s})
		out := ansi.Strip(m.View())
		if lay := m.layout(); lay.Mode != ModeTile {
			t.Fatalf("%d wide: mode %s, want tiles", tc.w, lay.Mode)
		}
		if !strings.Contains(out, "wsp-pilot-sq-long") {
			t.Errorf("%d wide: the name is cut:\n%s", tc.w, out)
		}
		head := ""
		for l := range strings.SplitSeq(out, "\n") {
			if strings.Contains(l, "wsp-pilot") {
				head = l
			}
		}
		if got := strings.Contains(head, "running"); got != tc.wantWord {
			t.Errorf("%d wide: state word shown = %v, want %v:\n%s", tc.w, got, tc.wantWord, head)
		}
	}
}

// An Alert cell (a running campaign with failed units) is a working cell
// whose name is red; its tile draws a progress bar and its figures.
func TestAlertCellAndBarTile(t *testing.T) {
	s := Snapshot{Title: "All campaigns", State: "running", TileH: 5, Noun: "campaign"}
	s.Cells = []Cell{{ID: "wsp-pilot", State: Working, Word: "running", Alert: true,
		Bar: &Progress{Planned: 47, Done: 37, Failed: 1, Running: 5, Queued: 4}, Brief: "37/47 · 1 ✖ · $71 of $150", Line: "5 working · 37/47 done · 1 ✖ · $71.30"}}
	m := New(t.Context(), &fakeSource{snap: s})
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24}, snapMsg{s: s})
	view := m.View()
	out := ansi.Strip(view)
	for _, want := range []string{"► wsp-pilot", "█", "▓", "37/47 · 1 ✖ · $71 of $150"} {
		if !strings.Contains(out, want) {
			t.Errorf("tile lacks %q:\n%s", want, out)
		}
	}
	c := s.Cells[0]
	if c.nameColor(theme.Text) != theme.Error || (Cell{State: Working}).nameColor(theme.Text) != theme.Text {
		t.Error("an Alert cell's name is not Error-coloured, or a plain working one's is")
	}
	if !c.urgent() {
		t.Error("n skips an Alert cell")
	}
}

// A group that shrank to one unit under its filter is drawn selected, and
// its number toggles the filter as a group's does.
func TestSingleUnitGroupStaysTheFilteredLine(t *testing.T) {
	m := newFilterModel(t, groupSnapshot(), 120)
	send(t, m, "1")
	next := groupSnapshot()
	next.Cells[7].State, next.Cells[8].State = Done, Done // u-8 and u-9 were resumed
	next.Alerts[0] = Item{Unit: "u-1", State: Failed, Text: "usage limit · acct3, resets 04:20", Group: "usage limit · acct3"}
	update(t, m, snapMsg{s: next})
	if got := ids(m); got != "u-1" {
		t.Fatalf("shows %q, want u-1 under the filter", got)
	}
	if !m.alertSelected(m.snap.Alerts[0]) || m.alertSelected(m.snap.Alerts[1]) {
		t.Error("the single-unit line is not drawn as the filtered one")
	}
	send(t, m, "1")
	if m.filterKey != "" || m.detailFor != "" {
		t.Errorf("1 on the filtered single-unit line: filter %q, opened %q; want the filter off", m.filterKey, m.detailFor)
	}
	send(t, m, "1")
	if m.detailFor != "u-1" {
		t.Errorf("1 with no filter opens the unit, got %q", m.detailFor)
	}
}

// An Alert cell is a ✖ in rows, chips and dots too, not a colour alone,
// as n stops on it there.
func TestAlertCellIsMarkedInEveryDenseMode(t *testing.T) {
	ns := map[string]int{}
	for n := 10; n <= 6000 && len(ns) < 3; n += 10 {
		var cells []Cell
		for i := range n {
			cells = append(cells, Cell{ID: fmt.Sprintf("campaign-%04d", i), State: Working})
		}
		s := Snapshot{Title: "t", State: "running", Cells: cells}
		m := New(t.Context(), &fakeSource{snap: s})
		update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24}, snapMsg{s: s})
		if mode := m.layout().Mode; mode == ModeRow || mode == ModeChip || mode == ModeDot {
			if _, ok := ns[mode]; !ok {
				ns[mode] = n
			}
		}
	}
	for _, mode := range []string{ModeRow, ModeChip, ModeDot} {
		n, ok := ns[mode]
		if !ok {
			t.Fatalf("no cell count gives mode %s at 80x24: %v", mode, ns)
		}
		for _, alert := range []bool{false, true} {
			var cells []Cell
			for i := range n {
				cells = append(cells, Cell{ID: fmt.Sprintf("campaign-%04d", i), State: Working, Alert: alert && i == 2})
			}
			s := Snapshot{Title: "t", State: "running", Cells: cells}
			m := New(t.Context(), &fakeSource{snap: s})
			update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24}, snapMsg{s: s})
			grid := ansi.Strip(m.grid())
			if got := strings.Contains(grid, "✖"); got != alert {
				t.Errorf("%s mode (%d cells), alert %v: ✖ on the map = %v:\n%s", mode, n, alert, got, grid)
			}
			for l := range strings.SplitSeq(grid, "\n") {
				if ansi.StringWidth(l) > 79 {
					t.Errorf("%s: a row is %d wide", mode, ansi.StringWidth(l))
				}
			}
		}
	}
}

// At 44 columns the log age is always whole in the state rows, and rows
// of a wrapped state are joined by spaces, not by " · ".
func TestUnitPinnedKeepsTheLogAgeWhole(t *testing.T) {
	state := "failed · attempt 3 (2 failed) · $12.345 · pod wsp-pilot-sq-w006 · account acct3 · more and more words here so it needs three rows at least"
	for _, age := range []string{"12 s old", "brought home when the campaign ended"} {
		m := &Model{w: 44, h: 24, detail: &Detail{Lines: []string{state}, LogAge: age}}
		rows := m.unitPinned()
		joined := strings.Join(rows, "\n")
		if !strings.Contains(joined, "log "+age) || len(rows) > 3 {
			t.Errorf("age %q: %d rows %q", age, len(rows), rows)
		}
		if strings.Contains(joined, "· ·") || strings.HasPrefix(strings.TrimSpace(rows[len(rows)-1]), "· ") {
			t.Errorf("age %q: rows %q", age, rows)
		}
		for _, r := range rows {
			if ansi.StringWidth(r) > m.textW() {
				t.Errorf("row %q is wider than %d", r, m.textW())
			}
		}
	}
}

// A unit's name is taken off the start of its line only as a whole word:
// "fin" does not eat "finished".
func TestWithoutNameStopsAtAWordBoundary(t *testing.T) {
	for _, tc := range []struct{ line, id, want string }{
		{"finished · 3/3 done · $0.00", "fin", "finished · 3/3 done · $0.00"},
		{"fin: done", "fin", "done"},
		{"fin · 3/3 done", "fin", "3/3 done"},
		{"ant-news-002 summary: found it", "ant-news-002", "found it"},
		{"ant-news-0021: other unit", "ant-news-002", "ant-news-0021: other unit"},
		{"u-1", "u-1", "u-1"},
	} {
		if got := withoutName(tc.line, tc.id); got != tc.want {
			t.Errorf("withoutName(%q, %q) = %q, want %q", tc.line, tc.id, got, tc.want)
		}
	}
}

// A tile too narrow for its figures drops "of $budget" and shows the rest
// whole, not cut.
func TestBarTileDropsTheBudgetBeforeCutting(t *testing.T) {
	s := Snapshot{Title: "All campaigns", State: "running", TileH: 5, Noun: "campaign"}
	s.Cells = []Cell{{ID: "wsp", State: Working, Word: "running", Bar: &Progress{Planned: 47, Done: 37, Running: 5, Queued: 5},
		Brief: "37/47 · 1 ✖ · $71 of $150", BriefShort: "37/47 · 1 ✖ · $71"}}
	for _, tc := range []struct {
		w    int
		want string
	}{{120, "37/47 · 1 ✖ · $71 of $150"}, {24, "37/47 · 1 ✖ · $71"}} {
		m := New(t.Context(), &fakeSource{snap: s})
		update(t, m, tea.WindowSizeMsg{Width: tc.w, Height: 24}, snapMsg{s: s})
		out := ansi.Strip(m.View())
		if !strings.Contains(out, tc.want) || (tc.w == 24 && strings.Contains(out, "of $")) {
			t.Errorf("%d wide: want %q whole:\n%s", tc.w, tc.want, out)
		}
	}
}
