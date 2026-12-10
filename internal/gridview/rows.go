package gridview

// Lines and rows: the grid when units are too many for boxed tiles but few
// enough to name in full. When they all fit a line each, a line is a
// unit's glyph, name, state and latest line. Else a row is a
// unit's glyph and its whole name; the glyph and colour carry its state,
// which the legend names, and the focus line under the legend shows the
// unit under the cursor. Rows run down a column, then on to the next, as
// ls lists files, so units named alike stay together.

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// rowGap is the columns between two row columns.
const rowGap = 2

// rowAt is the cell shown at row r, column c of a row layout.
func rowAt(lay Layout, r, c int) int { return c*lay.Rows + r }

// rowMoves are the cursor steps of a row layout: down a column, and across
// to the same row of the next.
func rowMoves(lay Layout) map[string]int {
	return map[string]int{"up": -1, "k": -1, "down": 1, "j": 1, "left": -lay.Rows, "h": -lay.Rows, "right": lay.Rows, "l": lay.Rows}
}

func (m *Model) rowGrid(lay Layout, cells []Cell) string {
	nameW := min(rowName(cells), max(4, lay.CellW-rowGap-2-m.markW()))
	var b strings.Builder
	for r := range lay.Rows {
		var line strings.Builder
		line.WriteString(" ")
		for c := range lay.Cols {
			i := rowAt(lay, r, c)
			if i >= len(cells) {
				break
			}
			row := m.row(cells[i], nameW, i == m.cursor && !m.inList)
			if cells[i].Alert { // a mark in the gap: its name's colour alone would not say it
				row += fg(looks[Failed].Color()).Render(looks[Failed].Glyph)
			}
			line.WriteString(row + strings.Repeat(" ", max(0, lay.CellW-lipgloss.Width(row))))
		}
		b.WriteString(ansi.Truncate(strings.TrimRight(line.String(), " "), m.w-1, "") + "\n")
	}
	return b.String()
}

// lineGrid is a line per unit: its row, its state word, how long it has
// run when any unit runs ("41m of 2h", in the Waiting colour past its
// limit) and its latest line, cut with … at the screen's edge.
func (m *Model) lineGrid(lay Layout, cells []Cell) string {
	nameW, wordW := rowName(cells), 0
	for _, c := range cells {
		wordW = max(wordW, lipgloss.Width(cellWord(c)))
	}
	clockW, short := m.lineClocks(cells, 3+m.markW()+nameW+2+wordW)
	var b strings.Builder
	for i, c := range cells[:min(len(cells), lay.Rows)] {
		word := cellWord(c)
		line := " " + m.row(c, nameW, i == m.cursor && !m.inList) + "  " +
			fg(lookOf(c.State).Color()).Render(word+strings.Repeat(" ", wordW-lipgloss.Width(word)))
		if clockW > 0 {
			t := c.clock(short)
			line += clockGap + fg(c.clockColor()).Render(t+strings.Repeat(" ", clockW-lipgloss.Width(t)))
		}
		if text := strings.Join(strings.Fields(withoutName(c.Line, c.ID)), " "); text != "" {
			line += "  " + fg(theme.Subtext0).Render(text)
		}
		b.WriteString(ansi.Truncate(strings.TrimRight(line, " "), m.w-1, "…") + "\n")
	}
	return b.String()
}

// row is one unit: its glyph and its name, padded to nameW. The cursor's
// name is drawn in the accent, so it stands out from 99 others.
func (m *Model) row(c Cell, nameW int, cursor bool) string {
	lk := lookOf(c.State)
	glyph, name := fg(lk.Color()), fg(c.nameColor(theme.Text))
	if cursor {
		glyph = glyph.Bold(true)
		name = name.Bold(true).Foreground(lipgloss.Color(theme.Base)).Background(lipgloss.Color(theme.Select))
	}
	id := clip(c.label(), nameW)
	return glyph.Render(lk.Glyph+" ") + m.mark(c.Local) + name.Render(id+strings.Repeat(" ", nameW-lipgloss.Width(id)))
}

// markW is the width of the local-mark column: 1 when any unit in view is
// on this laptop, else none, so a campaign all on Modal looks as before.
func (m *Model) markW() int {
	if m.localCount() > 0 {
		return 1
	}
	return 0
}

// localCount is how many units in view are on this laptop.
func (m *Model) localCount() int {
	n := 0
	for _, c := range m.visible() {
		if c.Local {
			n++
		}
	}
	return n
}

// mark is the local-mark column for one unit.
func (m *Model) mark(local bool) string {
	switch {
	case local:
		return fg(theme.Text).Render(LocalMark)
	case m.markW() > 0:
		return " "
	}
	return ""
}

// withoutName is a unit's line without the name it often starts with
// ("ant-news-002: …", "ant-news-002 summary: …"), which the screen shows
// beside it.
func withoutName(line, id string) string {
	line = strings.TrimSpace(line)
	rest, ok := strings.CutPrefix(line, id)
	if !ok {
		return line
	}
	if r, _ := utf8.DecodeRuneInString(rest); unicode.IsLetter(r) || unicode.IsDigit(r) {
		return line // the name only starts a longer word ("fin" in "finished")
	}
	rest = strings.TrimPrefix(strings.TrimSpace(rest), "summary")
	rest = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(rest), ":—-·"))
	if rest == "" {
		return line
	}
	return rest
}
