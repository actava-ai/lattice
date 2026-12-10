package gridview

// The mouse: a click selects a cell, an alert or a
// finding, and a click on the one already selected opens it, so the click
// that moves tmux's focus from the left pane never opens anything by
// itself. A click on an item of the help bar presses its key. The wheel
// scrolls what is under the pointer. Drags and releases are ignored.
// Every view fills m.zones as it draws: where each thing it drew is.

import (
	"slices"

	tea "github.com/charmbracelet/bubbletea"
)

type zoneKind int

const (
	zCell     zoneKind = iota // a cell of the grid, i its index on screen
	zAlert                    // an item of the alerts list, i its index
	zFinding                  // a finding in a list, i its index in m.findings()
	zKey                      // an item of the help bar: key is what it presses
	zFindText                 // the findings view's text (the wheel scrolls it)
	zLists                    // the lists under the grid (the wheel scrolls the findings)
	zCard                     // a stat card that stands for units, i its index in the snapshot's Stats
	zLegend                   // a legend item: key is its state, word what it says
	zCount                    // a count of the progress lines, i its index (Progress.stat)
	zNow                      // a tile of the now strip: key is its unit, "" the retrying units'
	zAccounts                 // the accounts line: a click opens the accounts page
	zBand                     // a band's header: i its index in the snapshot's Bands
	zBond                     // a bond's words: i the band it needs
)

// zone is a rectangle of the screen, x0..x1 by y0..y1 (ends excluded).
type zone struct {
	x0, y0, x1, y1 int
	kind           zoneKind
	i              int
	key            string
	word           string
}

// wheelStep is the lines one turn of the wheel scrolls.
const wheelStep = 3

// zoneAt is the thing a click at x, y is on; the areas only the wheel
// reads (zFindText, zLists) are not things.
func (m *Model) zoneAt(x, y int) (zone, bool) {
	for _, z := range slices.Backward(m.zones) {
		if z.kind != zFindText && z.kind != zLists && x >= z.x0 && x < z.x1 && y >= z.y0 && y < z.y1 {
			return z, true
		}
	}
	return zone{}, false
}

// over says whether x, y is in a zone of kind k.
func (m *Model) over(x, y int, k zoneKind) bool {
	for _, z := range m.zones {
		if z.kind == k && x >= z.x0 && x < z.x1 && y >= z.y0 && y < z.y1 {
			return true
		}
	}
	return false
}

func (m *Model) mouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if msg.Action != tea.MouseActionPress || m.dismissing || m.askingRetry {
		return m, nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.wheel(msg.X, msg.Y, -wheelStep)
	case tea.MouseButtonWheelDown:
		m.wheel(msg.X, msg.Y, wheelStep)
	case tea.MouseButtonLeft:
		return m.click(msg.X, msg.Y)
	}
	return m, nil
}

// click selects what is at x, y, or opens it when it was selected.
func (m *Model) click(x, y int) (tea.Model, tea.Cmd) {
	z, ok := m.zoneAt(x, y)
	if !ok {
		return m, nil
	}
	switch z.kind {
	case zKey:
		return m.key(z.key)
	case zAccounts:
		m.openAccounts()
	case zCard:
		m.clickCard(z.i)
	case zLegend:
		m.clickLegend(z.key, z.word)
	case zCount:
		if m.snap.Progress == nil {
			break
		}
		if s, ok := m.snap.Progress.stat(z.i); ok {
			m.clickStat(s)
		}
	case zNow:
		if z.key == "" { // the retrying units' tile
			m.clickRetrying()
			break
		}
		m.moved = true
		return m, m.clickNow(z.key)
	case zCell:
		m.moved = true
		if m.cursor == z.i {
			return m, m.open()
		}
		m.cursor, m.picked = z.i, ""
	case zAlert:
		if z.i < len(m.snap.Alerts) {
			it := m.snap.Alerts[z.i]
			if m.pick("n", it) {
				return m, m.openAlert(it)
			}
		}
	case zFinding:
		return m, m.clickFinding(z.i)
	case zBand:
		m.clickBand(z.i)
	case zBond:
		m.toBand(z.i)
	}
	return m, nil
}

// pick selects a list item; it says whether it was selected already.
func (m *Model) pick(kind string, it Item) bool {
	id := pickID(kind, it)
	if m.picked == id {
		m.picked = ""
		return true
	}
	m.picked = id
	return false
}

func pickID(kind string, it Item) string { return kind + "\x00" + it.Unit + "\x00" + it.Text }

// clickFinding selects finding i. In the findings view a click on the
// selected one opens its unit; under the grid it opens the findings view
// at it.
func (m *Model) clickFinding(i int) tea.Cmd {
	items := m.findings()
	if i >= len(items) {
		return nil
	}
	if m.inList {
		if m.listSel == i {
			if m.expandOrOpen(items[i]) {
				return nil
			}
			return m.openItem(items[i].Unit)
		}
		m.listSel = i
		return nil
	}
	if m.pick("f", items[i]) {
		m.inList, m.listSel = true, i
	}
	return nil
}

// wheel scrolls what is under x, y by d lines.
func (m *Model) wheel(x, y, d int) {
	switch {
	case m.keysOpen:
		m.keysScroll(d)
	case m.reader != nil:
		m.readerScroll(d)
	case m.acctOpen:
		m.acctScroll(d)
	case m.detail != nil:
		m.unitScroll(d)
	case m.inList && m.over(x, y, zFindText):
		m.findScroll(d)
	case m.inList:
		step := 1
		if d < 0 {
			step = -1
		}
		m.listSel = max(0, min(m.listSel+step, len(m.findings())-1))
	case m.over(x, y, zLists):
		m.listTop = max(0, m.listTop+d)
	}
}

// gridZones are the cells' rectangles of a grid drawn at row y0.
func (m *Model) gridZones(lay Layout, n, y0 int) {
	for r := range lay.Rows {
		for c := range lay.Cols {
			i := r*lay.Cols + c
			if lay.Mode == ModeRow {
				i = rowAt(lay, r, c)
			}
			if i >= n {
				continue
			}
			x := 1 + c*lay.CellW
			m.zones = append(m.zones, zone{x0: x, x1: x + lay.CellW, y0: y0 + r*lay.TileH, y1: y0 + (r+1)*lay.TileH, kind: zCell, i: i})
		}
	}
}
