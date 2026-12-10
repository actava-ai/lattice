package gridview

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// groupSnapshot is a campaign whose Failed list has a group of three units
// that hit one limit and a unit that failed alone.
func groupSnapshot() Snapshot {
	s := filterSnapshot()
	s.Cells = append(s.Cells, Cell{ID: "u-8", State: Failed}, Cell{ID: "u-9", State: Failed})
	s.AlertsTitle = "Failed"
	s.Alerts = []Item{
		{Unit: "u-1", State: Failed, Text: "usage limit · acct3, resets 04:20", Units: []string{"u-1", "u-8", "u-9"}},
		{Unit: "u-6", State: Failed, Text: "failed after 2 attempts: tmux new-session: exit status 1"},
	}
	return s
}

// A group of the Failed list is one line: its first unit +N, how many and
// why; the title counts units. 1–6, ⏎ on a selected line or a second click
// show its units through the filter, with the cause in the legend's note;
// the same again shows all. A unit alone opens, as it always has.
func TestFailedGroupFilters(t *testing.T) {
	const all = "u-1 u-2 u-3 u-4 u-5 u-6 u-7 u-8 u-9"
	tests := []struct {
		name  string
		steps []string // keys, and "click" on the group's line
		want  string
		open  string
	}{
		{"1 filters", []string{"1"}, "u-1 u-8 u-9", ""},
		{"1 twice shows all", []string{"1", "1"}, all, ""},
		{"esc shows all", []string{"1", "esc"}, all, ""},
		{"one click selects", []string{"click"}, all, ""},
		{"a second click filters", []string{"click", "click"}, "u-1 u-8 u-9", ""},
		{"enter on the selected line filters", []string{"click", "enter"}, "u-1 u-8 u-9", ""},
		{"a unit alone opens", []string{"2"}, all, "u-6"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newFilterModel(t, groupSnapshot(), 120)
			for _, step := range tc.steps {
				if step == "click" {
					clickZone(t, m, zoneOf(t, m, zAlert, 0, ""))
					continue
				}
				send(t, m, step)
			}
			if got := ids(m); got != tc.want {
				t.Errorf("shows %q, want %q", got, tc.want)
			}
			if m.detailFor != tc.open {
				t.Errorf("open = %q, want %q", m.detailFor, tc.open)
			}
			out := ansi.Strip(m.View())
			if tc.want != all && !strings.Contains(out, "showing 3 · usage limit · acct3, resets 04:20") {
				t.Errorf("legend lacks the group's note:\n%s", out)
			}
		})
	}
}

func TestFailedGroupLine(t *testing.T) {
	m := newFilterModel(t, groupSnapshot(), 120)
	out := ansi.Strip(m.View())
	for _, want := range []string{
		"Failed (4)",
		"1 ✖ u-1 +2", "3 units: usage limit · acct3, resets 04:20",
		"2 ✖ u-6", "failed after 2 attempts: tmux new-session: exit status 1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

// A group's filter follows the group across a refresh: a unit that failed
// for its cause since joins it.
func TestFailedGroupFilterFollowsARefresh(t *testing.T) {
	m := newFilterModel(t, groupSnapshot(), 120)
	send(t, m, "1")
	next := groupSnapshot()
	next.Cells[6].State = Failed // u-7
	next.Alerts[0].Units = []string{"u-1", "u-7", "u-8", "u-9"}
	update(t, m, snapMsg{s: next})
	if got := ids(m); got != "u-1 u-7 u-8 u-9" {
		t.Errorf("shows %q, want u-1 u-7 u-8 u-9", got)
	}
}

// findingsSnapshot has unit a with a ★, a plain and a withdrawn finding,
// unit b with two plain ones, unit c with only a withdrawn one.
func findingsSnapshot() Snapshot {
	s := filterSnapshot()
	s.Recent = []Item{
		{ID: "a/2", Unit: "a", State: Found, Text: "flagged of a", At: minute(1)},
		{ID: "b/2", Unit: "b", State: Done, Text: "newer of b", At: minute(5)},
		{ID: "a/3", Unit: "a", State: Done, Text: "newest plain of a", At: minute(9)},
		{ID: "b/1", Unit: "b", State: Done, Text: "older of b", At: minute(2)},
		{ID: "a/1", Unit: "a", State: Done, Text: "withdrawn of a", At: minute(3), Status: "retracted", Why: "wrong"},
		{ID: "c/2", Unit: "c", State: Done, Text: "newest withdrawn of c", At: minute(4), Status: "dismissed", Why: "x"},
		{ID: "c/1", Unit: "c", State: Done, Text: "older withdrawn of c", At: minute(1), Status: "superseded", Why: "superseded by attempt 2"},
	}
	return s
}

// minute is minute n of a test's day.
func minute(n int) time.Time { return time.Date(2026, 12, 3, 10, n, 0, 0, time.UTC) }

func listIDs(items []Item) string {
	var out []string
	for _, it := range items {
		out = append(out, it.ID)
	}
	return strings.Join(out, " ")
}

// Findings are one line a unit: its open ★ one, else its newest open one,
// else its newest withdrawn one, with +N for the rest; f and / match
// single findings. The title counts findings.
func TestFindingsOneLineAUnit(t *testing.T) {
	tests := []struct {
		name  string
		keys  []string
		want  string
		lines []string // on the screen
	}{
		{"a line a unit", []string{"tab"}, "a/2 b/2 c/2", []string{"a +2", "b +1", "c +1", "7 findings (3 withdrawn), 1 flagged ★"}},
		{"enter opens a unit's findings under it", []string{"tab", "enter"}, "a/2 a/3 a/1 b/2 c/2", nil},
		{"esc folds them away", []string{"tab", "enter", "esc"}, "a/2 b/2 c/2", nil},
		{"another unit's enter moves the opening", []string{"tab", "enter", "esc", "down", "enter"}, "a/2 b/2 b/1 c/2", nil},
		{"f matches single findings", []string{"f"}, "a/2", nil},
		{"/ matches single findings", []string{"/", "o", "l", "d", "e", "r", "enter"}, "b/1 c/1", []string{"older of b", "older withdrawn of c"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newFilterModel(t, findingsSnapshot(), 120)
			send(t, m, tc.keys...)
			if got := listIDs(m.findings()); got != tc.want {
				t.Errorf("lines %q, want %q", got, tc.want)
			}
			out := ansi.Strip(m.View())
			for _, l := range tc.lines {
				if !strings.Contains(out, l) {
					t.Errorf("missing %q:\n%s", l, out)
				}
			}
		})
	}
}

// ⏎ on a member line, or on a unit with one finding, opens its unit.
func TestFindingsEnterOpensTheUnit(t *testing.T) {
	m := newFilterModel(t, findingsSnapshot(), 120)
	send(t, m, "tab", "enter", "down", "enter")
	if m.detailFor != "a" {
		t.Errorf("open = %q, want a", m.detailFor)
	}
}

// The selection stays on a unit's line by its finding's id across a
// refresh, and on the unit when another finding comes to stand for it.
func TestFindingsSelectionKeptByUnit(t *testing.T) {
	m := newFilterModel(t, findingsSnapshot(), 120)
	send(t, m, "tab", "down") // b/2
	next := findingsSnapshot()
	next.Recent = append([]Item{{ID: "d/1", Unit: "d", State: Found, Text: "new d", At: minute(20)}}, next.Recent...)
	update(t, m, snapMsg{s: next})
	if it, _ := m.selected(); it.ID != "b/2" {
		t.Fatalf("selected %q after a new unit above, want b/2", it.ID)
	}
	next.Recent = append([]Item{{ID: "b/3", Unit: "b", State: Found, Text: "flagged now of b", At: minute(21)}}, next.Recent...)
	update(t, m, snapMsg{s: next})
	if it, _ := m.selected(); it.ID != "b/3" {
		t.Errorf("selected %q once b/3 stands for b, want b/3", it.ID)
	}
}

// A finding's detail says its unit's state now.
func TestFindingDetailSaysTheUnitNow(t *testing.T) {
	s := filterSnapshot()
	s.Recent = []Item{{ID: "g1fable-008/1", Unit: "g1fable-008", State: Done, Kind: KindBlocker, Text: "~/wsp is missing",
		Status: "superseded", Why: "its unit ended done", UnitNow: "done, attempt 1"}}
	m := newFilterModel(t, s, 120)
	send(t, m, "tab")
	if out := ansi.Strip(m.View()); !strings.Contains(out, "unit g1fable-008 · now done, attempt 1") {
		t.Errorf("detail lacks the unit's state now:\n%s", out)
	}
}

func TestFindingsUnderTheGridAreOneLineAUnit(t *testing.T) {
	m := newFilterModel(t, findingsSnapshot(), 120)
	out := ansi.Strip(m.View())
	if strings.Contains(out, "newest plain of a") || !strings.Contains(out, "flagged of a") {
		t.Errorf("under the grid a unit is not one line:\n%s", out)
	}
}

// A line of the alerts list is drawn selected only when a click picked it
// or the map is filtered to its group: a unit's line alone never is, in a
// campaign, a pool or the home view.
func TestAlertLineSelectedOnlyWhenPickedOrFiltered(t *testing.T) {
	pool := filterSnapshot()
	pool.AlertsTitle = "Failed or stuck"
	pool.Alerts = []Item{{Unit: "u-1", State: Failed, Text: "failed: no data"}}
	home := filterSnapshot()
	home.Noun, home.AlertsTitle = "campaign", "Stopped or failing"
	home.Alerts = []Item{{Unit: "u-1", State: Failed, Text: "stopped at its budget"}}
	for name, s := range map[string]Snapshot{"campaign": groupSnapshot(), "pool": pool, "home": home} {
		t.Run(name, func(t *testing.T) {
			m := newFilterModel(t, s, 120)
			for _, it := range m.snap.Alerts {
				if m.alertSelected(it) {
					t.Errorf("%s's line is selected with no filter and no click", it.Unit)
				}
			}
		})
	}
	m := newFilterModel(t, groupSnapshot(), 120)
	send(t, m, "1")
	if !m.alertSelected(m.snap.Alerts[0]) || m.alertSelected(m.snap.Alerts[1]) {
		t.Errorf("filtered to the group: selected %v, %v; want true, false", m.alertSelected(m.snap.Alerts[0]), m.alertSelected(m.snap.Alerts[1]))
	}
}

// Once the cursor moves after a click picked an alerts line, ⏎ opens the
// cursor's unit, not the line's.
func TestCursorMoveDropsTheAlertPick(t *testing.T) {
	m := newFilterModel(t, groupSnapshot(), 120)
	clickZone(t, m, zoneOf(t, m, zAlert, 1, "")) // u-6, picked
	send(t, m, "right", "enter")
	if want := m.visible()[1].ID; m.detailFor != want {
		t.Errorf("open = %q, want the cursor's %q", m.detailFor, want)
	}
}

// A group's filter is keyed by its cause, not its words: a reset time that
// changes keeps it, and a group that is gone gives way to the line that
// holds its first unit.
func TestFailedGroupFilterKeyedByCause(t *testing.T) {
	keyed := func() Snapshot {
		s := groupSnapshot()
		s.Alerts[0].Group = "refusal usage acct3"
		return s
	}
	m := newFilterModel(t, keyed(), 120)
	send(t, m, "1")
	next := keyed()
	next.Alerts[0].Text = "usage limit · acct3, resets 06:10"
	next.Alerts[0].Units = []string{"u-1", "u-8"}
	update(t, m, snapMsg{s: next})
	if got := ids(m); got != "u-1 u-8" {
		t.Errorf("after the reset changed: shows %q, want u-1 u-8", got)
	}
	if out := ansi.Strip(m.View()); !strings.Contains(out, "showing 2 · usage limit · acct3, resets 06:10") {
		t.Errorf("note does not follow the cause's words:\n%s", out)
	}
	gone := keyed()
	gone.Alerts[0] = Item{Unit: "u-1", State: Failed, Text: "lost: its worker pod … is gone", Units: []string{"u-1", "u-9"}, Group: "lost"}
	update(t, m, snapMsg{s: gone})
	if got := ids(m); got != "u-1 u-9" {
		t.Errorf("after the group went: shows %q, want u-1 u-9", got)
	}
}

// The findings help says what ⏎ and esc do on the line: expand a unit
// with more, fold it again. The grid's no longer says 1-6: the digits
// stand before the list's lines, and the Keys page says what they do.
func TestFindingsHelpSaysExpandAndFold(t *testing.T) {
	m := newFilterModel(t, findingsSnapshot(), 120)
	if out := ansi.Strip(m.View()); strings.Contains(out, "1-6") || !strings.Contains(out, "\n 1 ✖ ") {
		t.Errorf("grid help says 1-6, or the list lacks its digits:\n%s", out)
	}
	send(t, m, "tab")
	if out := ansi.Strip(m.View()); !strings.Contains(out, "Enter expand") {
		t.Errorf("help lacks Enter expand:\n%s", out)
	}
	send(t, m, "enter")
	out := ansi.Strip(m.View())
	if !strings.Contains(out, "Esc fold") || !strings.Contains(out, "Enter open its unit") {
		t.Errorf("help lacks Esc fold or Enter open its unit:\n%s", out)
	}
}

// An expanded unit folds away when the findings view is left with tab, and
// when a refresh leaves it no findings to list under its line.
func TestExpandedUnitFolds(t *testing.T) {
	m := newFilterModel(t, findingsSnapshot(), 120)
	send(t, m, "tab", "enter", "tab", "tab")
	if got := listIDs(m.findings()); got != "a/2 b/2 c/2" {
		t.Errorf("after tab out and back: %q, want a/2 b/2 c/2", got)
	}
	send(t, m, "enter")
	next := findingsSnapshot()
	next.Recent = slices.DeleteFunc(next.Recent, func(it Item) bool { return it.Unit == "a" && it.ID != "a/2" })
	update(t, m, snapMsg{s: next})
	if m.expanded != "" {
		t.Errorf("expanded = %q after a's other findings went", m.expanded)
	}
}
