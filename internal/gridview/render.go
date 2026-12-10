package gridview

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

func fg(c string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(c)) }

// chromeRows is the rows around the grid: the header (headerRows), the
// report line, the cards, progress lines or summary (statRows), the
// accounts line, the legend (legendRows), the help and a spare. The
// strip and the focus line are the map's (fitMap).
func (m *Model) chromeRows() int {
	if m.banded() {
		return m.bandChrome()
	}
	return 2 + m.headerRows() + m.reportRows() + m.statRows() + m.acctRows() + m.legendRows()
}

// showFacts says the source's facts in words stand in place of its cards:
// under cardsMin columns, or when a card would cut its label or value.
func (m *Model) showFacts() bool {
	if len(m.snap.Facts) == 0 || m.snap.Progress != nil {
		return false
	}
	_, _, fit := m.cardWidths()
	return m.w < cardsMin || !fit
}

// statLines are the lines that stand in place of the cards when the view
// says its numbers in words: an ended campaign's summary, wrapped at the
// dots between its groups, then at the commas inside a group; a view's
// note; a source's facts, wrapped at their commas. nil when the cards or
// the progress lines stand.
func (m *Model) statLines() []string {
	room := max(m.w-2, 2)
	switch {
	case m.snap.Outcome != nil && m.banded():
		return m.snap.Outcome.fit(room)
	case m.snap.Summary != "":
		return flow(summaryGroups(m.snap.Summary), segSep, room, wrapCommas)
	case m.snap.Note != "":
		return wrapWords(m.snap.Note, room)
	case m.showFacts():
		return flow(m.snap.Facts, ", ", room, wrapWords)
	}
	return nil
}

// statRows is the rows of the summary, note or facts (statLines), the
// progress lines (1–3) or the cards (4).
func (m *Model) statRows() int {
	switch lines := m.statLines(); {
	case lines != nil:
		return len(lines)
	case m.showProgress():
		return m.progressRows()
	}
	return 4
}

// stats draws, at row y, an ended campaign's summary, a view's note or
// facts, a running campaign's progress lines, or the cards.
func (m *Model) stats(y int) string {
	switch lines := m.statLines(); {
	case lines != nil:
		for i, l := range lines {
			lines[i] = " " + fg(theme.Subtext0).Render(l)
		}
		return strings.Join(lines, "\n")
	case m.showProgress():
		return m.progress(y)
	}
	return m.cards(y)
}

// listRows is how many rows the lists below the grid take.
func (m *Model) listRows() int {
	n := m.findingsRows()
	if len(m.snap.Alerts) > 0 {
		n += 1 + min(len(m.snap.Alerts), alertRows)
	}
	return n
}

// findingsRows is the rows kept for the findings under the grid: their
// title and four.
func (m *Model) findingsRows() int {
	switch {
	case m.results() && len(m.snap.Recent) == 0: // "no findings yet"
		return 1
	case len(m.snap.Recent) == 0:
		return 0
	case m.results() && m.resultsWide(): // and the column header
		return 2 + m.listLines(4)
	}
	return 1 + m.listLines(4)
}

func (m *Model) layout() Layout { return m.fitMap(m.visible()) }

// fitMap lays cells out in the rows the map has: the screen less the
// chrome, the lists and the now strip, and less the focus line in a mode
// that shows one.
//
// A line per unit is worth the findings' rows (tab still opens them), not
// the Failed list's: when lines fit in them too, the map takes them.
func (m *Model) fitMap(cells []Cell) Layout {
	if m.snap.Home != nil {
		return m.planFor(cells).combined()
	}
	if m.banded() { // cells are the visible ones: the bands count them so
		return m.bandPlan().combined()
	}
	taken := m.chromeRows() + m.listRows() + m.stripRows()
	lay := m.fitMapIn(cells, taken)
	// The chrome counted the legend with its note for a cell a unit: the
	// note of a map of buckets may take another count of lines.
	if lines, _ := m.legendSet(lay); len(lines) != m.legendRows() {
		lay = m.fitMapIn(cells, taken+len(lines)-m.legendRows())
	}
	return lay
}

// fitMapIn is fitMap with taken rows of the screen not the map's. A map
// that would fall to dots first takes the spare row and then the
// findings' rows, as a line per unit does: names are worth more than a
// longer list (tab still opens it). On a pane too short for the chrome,
// the lists and minMapRows of map, the lists give way first (lists), and
// the map keeps what rows are left, one at least.
func (m *Model) fitMapIn(cells []Cell, taken int) Layout {
	h := m.h - taken
	if h < minMapRows {
		h = max(min(minMapRows, h+m.listRows()), 1)
	}
	if lay := m.fit(cells, h); !focused(lay) {
		return lay
	}
	r := m.findingsRows()
	if r > 0 {
		if lay := m.fit(cells, h+r); lay.Mode == ModeLine {
			return lay
		}
	}
	lay := m.fit(cells, max(h-1, 1))
	most := min(1+r, m.h-(h+taken-r-1)) // the spare row and the findings' rows, while the screen holds them
	for extra := 1; lay.Mode == ModeDot && extra <= most; extra++ {
		if named := m.fit(cells, h-1+extra); named.Mode != ModeDot {
			return named
		}
	}
	return lay
}

// fit lays cells out in h rows at the snapshot's tile height.
func (m *Model) fit(cells []Cell, h int) Layout {
	tileH := maxTileH
	if m.snap.TileH > 0 {
		tileH = m.snap.TileH
	}
	lay := FitTiles(len(cells), rowName(cells)+m.markW(), max(m.w-2, 10), h, tileH)
	if lay.Mode != ModeTile || m.snap.TileH > 0 || slices.ContainsFunc(cells, func(c Cell) bool { return c.Live }) {
		return lay
	}
	// No tile shows a live screen: a tile is as tall as its longest line
	// needs, not the screen.
	if need := tileNeed(cells, lay.CellW-3); need < lay.TileH {
		return FitTiles(len(cells), rowName(cells)+m.markW(), max(m.w-2, 10), h, need)
	}
	return lay
}

// tileNeed is the rows a boxed tile w columns wide inside needs to show
// the longest line of cells whole: its border, its head and that line.
func tileNeed(cells []Cell, w int) int {
	most := 1
	for _, c := range cells {
		if text := strings.Join(strings.Fields(c.Line), " "); text != "" && w > 0 {
			most = max(most, strings.Count(ansi.Wrap(text, w, " "), "\n")+1)
		}
	}
	return 3 + most
}

// View draws the screen: the Keys page, the report, the accounts, a unit
// or the findings over all of it, else the grid with the lists under it.
func (m *Model) View() string {
	m.zones = m.zones[:0]
	switch {
	case m.w == 0:
		return "loading…"
	case m.keysOpen:
		return m.keysView()
	case m.reader != nil:
		return m.readerView()
	case m.acctOpen:
		return m.acctView()
	case m.detail != nil:
		return m.unitView()
	case m.inList:
		return m.findingsView()
	case m.snap.Home != nil:
		return m.homeView()
	case m.banded():
		return m.bandView()
	}
	var b strings.Builder
	row := func() int { return strings.Count(b.String(), "\n") }
	b.WriteString(m.header() + "\n")
	b.WriteString(m.reportView(row()))
	b.WriteString(m.stats(row()) + "\n")
	b.WriteString(m.acctLine(row()))
	b.WriteString(m.strip(row()))
	lay := m.layout()
	m.gridZones(lay, lay.Cells, row())
	b.WriteString(m.grid())
	b.WriteString(m.legend(row()) + "\n")
	// The focus line's row is the map's whether it is drawn or not, so the
	// map never shifts when it first shows.
	blank := false
	if focused(lay) {
		line := m.focus(lay)
		blank = line == ""
		b.WriteString(line + "\n")
	}
	// The grid seldom fills its rows exactly: the lists take what it left.
	spare := m.h - row() - m.listRows() - 1 // below 0: lines took the findings' rows
	b.WriteString(m.lists(spare, row(), blank))
	for row() < m.h-1 { // content shorter than the pane: the help bar keeps the last row
		b.WriteString("\n")
	}
	b.WriteString(m.help(row()))
	return b.String()
}

func (m *Model) grid() string {
	lay := m.layout()
	cells := Bucket(m.visible(), lay.Per)
	switch lay.Mode {
	case ModeTile:
		return m.tileGrid(lay, cells)
	case ModeLine:
		return m.lineGrid(lay, cells)
	case ModeRow:
		return m.rowGrid(lay, cells)
	case ModeChip:
		return m.chipGrid(lay, cells)
	}
	return m.dotGrid(lay, cells)
}

// dotGrid is a glyph per unit, or per bucket of units.
func (m *Model) dotGrid(lay Layout, cells []Cell) string {
	var b strings.Builder
	for r := range lay.Rows {
		b.WriteString(" ")
		for c := range lay.Cols {
			i := r*lay.Cols + c
			if i >= len(cells) {
				break
			}
			lk := lookOf(cells[i].State)
			if cells[i].Alert { // an alert cell, or a bucket holding one, is a ✖
				lk = looks[Failed]
			}
			st := fg(lk.Color())
			if i == m.cursor {
				st = st.Underline(true).Bold(true).Background(lipgloss.Color(theme.Surface1))
			}
			b.WriteString(st.Render(lk.Glyph))
			if lay.CellW == 2 {
				b.WriteString(" ")
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if n < 2 || lipgloss.Width(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) > n-1 {
		r = r[:n-1]
	}
	return string(r) + "…"
}

func tail(s string, n int) []string {
	var lines []string
	for l := range strings.SplitSeq(strings.TrimRight(s, "\n "), "\n") {
		lines = append(lines, l)
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines[max(0, len(lines)-n):]
}
