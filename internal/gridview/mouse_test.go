package gridview

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// zoneOf is where the last frame drew the zone of kind k (i, or key):
// its top-left corner.
func zoneOf(t *testing.T, m *Model, k zoneKind, i int, key string) zone {
	t.Helper()
	m.View()
	for _, z := range m.zones {
		if z.kind == k && (k == zKey && z.key == key || k != zKey && z.i == i) {
			return z
		}
	}
	t.Fatalf("no zone %d/%d/%q on screen", k, i, key)
	return zone{}
}

// textAt is the screen's text in a zone's first row.
func textAt(m *Model, z zone) string {
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	if z.y0 >= len(rows) {
		return ""
	}
	return ansi.Cut(rows[z.y0], z.x0, z.x1)
}

func press(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
}

func clickZone(t *testing.T, m *Model, z zone) tea.Model {
	t.Helper()
	next, cmd := m.Update(press(z.x0, z.y0))
	if cmd != nil {
		update(t, m, cmd())
	}
	return next
}

// Every zone a frame keeps covers what it stands for: a cell's name, an
// item's text, a help item's words.
func TestZonesCoverWhatTheyStandFor(t *testing.T) {
	src := &fakeSource{snap: endedSnapshot()}
	src.snap.Alerts = []Item{{Unit: "u-002", State: Failed, Text: "failed after 3 attempts"}}
	for _, size := range [][2]int{{120, 40}, {80, 30}} {
		m := New(t.Context(), src)
		update(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]}, snapMsg{s: src.snap})
		cells := Bucket(m.visible(), m.layout().Per)
		for i := range 3 {
			if got := textAt(m, zoneOf(t, m, zCell, i, "")); !strings.Contains(got, ShortID(cells[i].ID, 3)) {
				t.Errorf("%dx%d: cell %d's zone shows %q, want %s", size[0], size[1], i, got, cells[i].ID)
			}
		}
		if got := textAt(m, zoneOf(t, m, zAlert, 0, "")); !strings.Contains(got, "failed after 3 attempts") {
			t.Errorf("alert zone shows %q", got)
		}
		if got := textAt(m, zoneOf(t, m, zFinding, 0, "")); !strings.Contains(got, "finding of u-001") {
			t.Errorf("finding zone shows %q", got)
		}
		if got := textAt(m, zoneOf(t, m, zKey, 0, "tab")); got != "Tab read" {
			t.Errorf("%dx%d: the findings title's key zone shows %q, want tab read", size[0], size[1], got)
		}
		if got := textAt(m, zoneOf(t, m, zKey, 0, "?")); got != "? keys" {
			t.Errorf("%dx%d: help zone shows %q, want ? keys", size[0], size[1], got)
		}
		if size[0] >= 120 { // narrow, ⏎ open is one of the first items to go
			if got := textAt(m, zoneOf(t, m, zKey, 0, "enter")); got != "Enter open" {
				t.Errorf("help zone shows %q, want Enter open", got)
			}
		}
	}
}

// A click selects; a click on what is selected opens it; a click on the
// help bar presses its key; releases, drags and other buttons do nothing.
func TestClicks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(m *Model)
		kind  zoneKind
		i     int
		key   string
		times int
		check func(m *Model) bool
	}{
		{"a cell is selected", nil, zCell, 3, "", 1, func(m *Model) bool { return m.cursor == 3 && m.detail == nil }},
		{"the selected cell opens", nil, zCell, 3, "", 2, func(m *Model) bool { return m.detailFor == "u-004" }},
		{"an alert is selected", nil, zAlert, 0, "", 1, func(m *Model) bool { return m.picked != "" && m.detail == nil }},
		{"the selected alert opens", nil, zAlert, 0, "", 2, func(m *Model) bool { return m.detailFor == "u-002" }},
		{"a finding under the grid is selected", nil, zFinding, 1, "", 1, func(m *Model) bool { return m.picked != "" && !m.inList }},
		{"the selected finding opens the findings at it", nil, zFinding, 1, "", 2, func(m *Model) bool { return m.inList && m.listSel == 1 }},
		{"a finding in the findings view is selected", func(m *Model) { m.inList = true }, zFinding, 2, "", 1, func(m *Model) bool { return m.listSel == 2 && m.detail == nil }},
		{"the selected one opens its unit", func(m *Model) { m.inList = true }, zFinding, 2, "", 2, func(m *Model) bool { return m.detailFor == "u-003" }},
		{"tab read, after the findings' title", nil, zKey, 0, "tab", 1, func(m *Model) bool { return m.inList }},
		{"? keys", nil, zKey, 0, "?", 1, func(m *Model) bool { return m.keysOpen }},
		{"esc back from the keys", func(m *Model) { m.keysOpen = true }, zKey, 0, "esc", 1, func(m *Model) bool { return !m.keysOpen }},
		{"n next ✖ ★ ●", nil, zKey, 0, "n", 1, func(m *Model) bool { return m.cursor == 3 }}, // u-004, the next ★ after u-001
		{"⏎ open", func(m *Model) { m.cursor = 4 }, zKey, 0, "enter", 1, func(m *Model) bool { return m.detailFor == "u-005" }},
		{"esc back from a unit", func(m *Model) { m.openCell("u-001") }, zKey, 0, "esc", 1, func(m *Model) bool { return m.detail == nil }},
		{"esc or tab back to the grid", func(m *Model) { m.inList = true }, zKey, 0, "tab", 1, func(m *Model) bool { return !m.inList }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := &fakeSource{snap: endedSnapshot()}
			src.snap.Alerts = []Item{{Unit: "u-002", State: Failed, Text: "failed after 3 attempts"}}
			m := New(t.Context(), src)
			update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
			if tc.setup != nil {
				tc.setup(m)
				if m.detail != nil {
					update(t, m, detailMsg{cell: m.detailFor, d: Detail{Lines: []string{"x"}}})
				}
			}
			for range tc.times {
				clickZone(t, m, zoneOf(t, m, tc.kind, tc.i, tc.key))
			}
			if !tc.check(m) {
				t.Errorf("after %d click(s): cursor %d, picked %q, inList %v, listSel %d, detail %q", tc.times, m.cursor, m.picked, m.inList, m.listSel, m.detailFor)
			}
		})
	}
	src := &fakeSource{snap: endedSnapshot()}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
	z := zoneOf(t, m, zCell, 0, "")
	for _, msg := range []tea.MouseMsg{
		{X: z.x0, Y: z.y0, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft},
		{X: z.x0, Y: z.y0, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft},
		{X: z.x0, Y: z.y0, Action: tea.MouseActionPress, Button: tea.MouseButtonRight},
	} {
		m.Update(msg)
		m.Update(msg)
	}
	if m.detail != nil || m.cursor != 0 {
		t.Errorf("a release, a drag or a right click acted: cursor %d, detail %v", m.cursor, m.detail != nil)
	}
}

// The wheel scrolls what is under the pointer.
func TestWheel(t *testing.T) {
	src := &fakeSource{snap: endedSnapshot()}
	src.snap.Recent[0].Text = strings.Repeat("a long finding that wraps ", 200)
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24}, snapMsg{s: src.snap})
	wheel := func(z zone) {
		m.Update(tea.MouseMsg{X: z.x0, Y: z.y0, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	}
	wheel(zoneOf(t, m, zFinding, 0, ""))
	if m.listTop != wheelStep {
		t.Errorf("wheel over the findings under the grid: top %d, want %d", m.listTop, wheelStep)
	}
	m.key("tab")
	wheel(zoneOf(t, m, zFindText, 0, ""))
	if m.findTop != wheelStep || m.listSel != 0 {
		t.Errorf("wheel over a finding's text: text top %d, selected %d; want %d, 0", m.findTop, m.listSel, wheelStep)
	}
	wheel(zoneOf(t, m, zFinding, 0, ""))
	if m.listSel != 1 {
		t.Errorf("wheel over the list: selected %d, want 1", m.listSel)
	}
}

// A help bar too narrow for all its items drops open first, then whole
// items from the right, the way to the Keys page after them, and keeps q
// as long as it can.
func TestHelpDropsWholeItems(t *testing.T) {
	for _, tc := range []struct {
		w    int
		want []string
	}{
		{120, []string{"Enter open", "n next ✖ ★ ●", "? keys", "q quit"}},
		{54, []string{"Enter open", "n next ✖ ★ ●", "? keys", "q quit"}},
		{45, []string{"Enter open", "n next ✖ ★ ●", "? keys", "q quit"}},
		{44, []string{"n next ✖ ★ ●", "? keys", "q quit"}},
		{32, []string{"n next ✖ ★ ●", "? keys", "q quit"}},
		{31, []string{"? keys", "q quit"}},
		{17, []string{"? keys", "q quit"}},
		{16, []string{"q quit"}},
	} {
		src := &fakeSource{snap: endedSnapshot()}
		m := New(t.Context(), src)
		update(t, m, tea.WindowSizeMsg{Width: tc.w, Height: 30}, snapMsg{s: src.snap})
		rows := strings.Split(ansi.Strip(m.View()), "\n")
		bar := strings.TrimSpace(rows[len(rows)-1])
		if want := strings.Join(tc.want, " · "); bar != want {
			t.Errorf("%d columns: help bar %q, want %q", tc.w, bar, want)
		}
	}
}

// A click that opens a finding's unit while a search is typed ends the
// typing: p, a and q are keys again, and the query stays.
func TestClickWhileTypingEndsTheTyping(t *testing.T) {
	src := &fakeSource{snap: endedSnapshot()}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
	send(t, m, "/", "u", "-", "0")
	z := zoneOf(t, m, zFinding, 0, "")
	clickZone(t, m, z)
	clickZone(t, m, z)
	if m.detail == nil || m.typing || m.query != "u-0" {
		t.Fatalf("open while typing: detail %v, typing %v, query %q", m.detail != nil, m.typing, m.query)
	}
	_, cmd := m.key("q")
	if cmd == nil || m.query != "u-0" {
		t.Errorf("q after the click went to the search (query %q)", m.query)
	}
}
