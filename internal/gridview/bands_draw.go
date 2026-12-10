package gridview

// Drawing the bands: each band's header, dim, with its numbers;
// its cells in the map's mode; and between two bands the bond in words. A
// band that needs all of a band of many hangs from a bus under it
// (└──┬──┘) and a stem with the words; under a band of one unit the stem
// alone; on a narrow pane a rail at the left. Bonds are dim, the cursor's
// band's in the text colour, never the accent: the accent is the cursor's.

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// bandMap draws the plan from row y0, a newline after each row, and
// records where each band header, bond and cell is.
func (m *Model) bandMap(p bandPlan, y0 int) string {
	cells := m.visible()
	cur := m.cursorSec(p)
	xs, stems := m.bandGeom(p)
	var lines []string
	base := 0
	for i, s := range p.secs {
		if s.bond {
			lines = append(lines, m.bondLines(p, i, cur, y0+len(lines), xs[i-1], stems[i])...)
		}
		if s.band >= 0 {
			y := y0 + len(lines)
			m.zones = append(m.zones, zone{x0: 0, x1: m.w, y0: y, y1: y + 1, kind: zBand, i: s.band})
			lines = append(lines, m.bandHeader(m.snap.Bands[s.band]))
		}
		own := Bucket(cells[s.from:s.from+s.n], s.lay.Per)
		body := m.secLines(p, s, own, base, xs[i], y0+len(lines))
		if p.rail && i+1 < len(p.secs) && p.secs[i+1].bond {
			bc := m.bondColor(cur, i, i+1)
			for j, l := range body {
				body[j] = " " + fg(bc).Render("│") + strings.TrimPrefix(l, "  ")
			}
		}
		lines = append(lines, body...)
		base += s.lay.Cells
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// bandGeom is where each section's cells start (a band of one unit's tile
// hangs under the stem above it) and the column of the stem above each,
// -1 where no bond is drawn.
func (m *Model) bandGeom(p bandPlan) (xs, stems []int) {
	xs, stems = make([]int, len(p.secs)), make([]int, len(p.secs))
	for i, s := range p.secs {
		stems[i] = -1
		if s.bond {
			stems[i] = bandIndent
			if !p.rail {
				x0, x1 := m.secSpan(p, p.secs[i-1], xs[i-1])
				stems[i] = (x0 + x1) / 2
			}
		}
		xs[i] = 1
		if p.mode == ModeTile && s.one() {
			c := stems[i]
			if c < 0 {
				c = (m.w - 1) / 2
			}
			xs[i] = max(1, min(c-s.lay.CellW/2, m.w-1-s.lay.CellW))
		}
	}
	return xs, stems
}

// cursorSec is the index of the section that holds the cursor, -1 for none.
func (m *Model) cursorSec(p bandPlan) int {
	base := 0
	for i, s := range p.secs {
		if m.cursor < base+s.lay.Cells {
			return i
		}
		base += s.lay.Cells
	}
	return -1
}

// bondColor is the colour of the bond between sections up and down: the
// text colour when the cursor is in either, else dim.
func (m *Model) bondColor(cur, up, down int) string {
	if cur == up || cur == down {
		return theme.Text
	}
	return theme.Overlay0
}

// bandHeader is a band's header: its name, then n, how many succeeded
// (from two that ended, the interval from five), its findings, spend and
// time, and the bands it needs beyond the one above. Narrow, it keeps n,
// ★ and $.
func (m *Model) bandHeader(b Band) string {
	narrow := m.w < 80
	parts := []string{"n = " + Count(b.N)}
	if ended := b.Done + b.Failed; ended >= 2 && !narrow {
		parts = append(parts, Succeeded(b.Done, ended, false))
	}
	if b.Findings > 0 {
		parts = append(parts, "★ "+Count(b.Findings))
	}
	if b.Spent > 0 {
		parts = append(parts, Money(b.Spent))
	}
	if b.Ran > 0 && !narrow {
		parts = append(parts, "Δt "+span(b.Ran))
	}
	if len(b.Also) > 0 {
		parts = append(parts, "also needs "+strings.Join(b.Also, ", "))
	}
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	line := " " + bold.Render(b.Name) + fg(theme.Subtext0).Render(" · "+strings.Join(parts, " · "))
	return ansi.Truncate(line, max(m.w-1, 1), "…")
}

// secSpan is the columns a bus under section s runs between, and where
// its stem hangs: from its first to its last column of cells.
func (m *Model) secSpan(p bandPlan, s bandSec, x int) (x0, x1 int) {
	if p.mode == ModeTile {
		if s.one() {
			c := x + s.lay.CellW/2
			return c, c
		}
		return 1 + p.tileW/2 - 1, 1 + (s.lay.Cols-1)*p.tileW + p.tileW/2 - 1
	}
	if s.one() {
		return bandIndent, bandIndent
	}
	end := bandIndent
	switch s.lay.Mode {
	case ModeLine:
		end = m.w - 3
	case ModeRow:
		end += s.lay.Cols*s.lay.CellW - rowGap - 1
	case ModeChip:
		end += s.lay.Cols*ChipW - 2
	default:
		end += s.lay.Cols*s.lay.CellW - s.lay.CellW
	}
	return bandIndent, min(end, m.w-2)
}

// bondLines are the rows of the bond above section i, drawn from row y:
// a bus under the section above (its cells from column upX) and the stem
// at column stem with the words, or the rail's corner; a click on the
// words goes to the band it needs.
func (m *Model) bondLines(p bandPlan, i, cur, y, upX, stem int) []string {
	up, down := p.secs[i-1], p.secs[i]
	st := fg(m.bondColor(cur, i-1, i))
	words := m.snap.Bands[down.band].Bond
	if p.rail {
		text := " " + st.Render("└── "+clip(words, max(m.w-7, 4)))
		m.zones = append(m.zones, zone{x0: 1, x1: lipgloss.Width(text), y0: y, y1: y + 1, kind: zBond, i: up.band})
		return []string{text}
	}
	x0, x1 := m.secSpan(p, up, upX)
	var out []string
	if x1-x0 >= 2 {
		bus := strings.Repeat(" ", x0) + "└" + strings.Repeat("─", stem-x0-1) + "┬" + strings.Repeat("─", x1-stem-1) + "┘"
		out = append(out, st.Render(bus))
	}
	label := clip(words, max(m.w-stem-4, 4))
	out = append(out, strings.Repeat(" ", stem)+st.Render("│ "+label))
	m.zones = append(m.zones, zone{x0: stem, x1: stem + 2 + lipgloss.Width(label), y0: y + len(out) - 1, y1: y + len(out), kind: zBond, i: up.band})
	return out
}

// secLines are section s's cells drawn from row y, the cursor's count of
// its first being base; a tile row starts at column x.
func (m *Model) secLines(p bandPlan, s bandSec, cells []Cell, base, x, y int) []string {
	saved := m.cursor
	m.cursor -= base // the renderers mark the cell at m.cursor
	defer func() { m.cursor = saved }()
	if p.mode == ModeTile {
		return m.bandTiles(s.lay, cells, base, x, y)
	}
	nameW := rowName(m.visible()) // the same in every band, so lines align
	if s.lay.Mode == ModeLine {
		var out []string
		for i, c := range cells {
			m.zones = append(m.zones, zone{x0: bandIndent, x1: m.w, y0: y + i, y1: y + i + 1, kind: zCell, i: base + i})
			out = append(out, m.bandLine(c, nameW, i == m.cursor && !m.inList))
		}
		return out
	}
	for r := range s.lay.Rows {
		for c := range s.lay.Cols {
			i := r*s.lay.Cols + c
			if s.lay.Mode == ModeRow {
				i = rowAt(s.lay, r, c)
			}
			if i < len(cells) {
				x := bandIndent + c*s.lay.CellW
				m.zones = append(m.zones, zone{x0: x, x1: x + s.lay.CellW, y0: y + r, y1: y + r + 1, kind: zCell, i: base + i})
			}
		}
	}
	w := m.w
	m.w -= bandIndent - 1 // the renderers draw from column 1
	defer func() { m.w = w }()
	var text string
	switch s.lay.Mode {
	case ModeRow:
		text = m.rowGrid(s.lay, cells)
	case ModeChip:
		text = m.chipGrid(s.lay, cells)
	default:
		text = m.dotGrid(s.lay, cells)
	}
	out := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i := range out {
		out[i] = "  " + out[i]
	}
	return out
}

// bandLine is one unit on a line: its glyph and name, its findings, how
// long it has run while it runs, and its line: its result once done.
func (m *Model) bandLine(c Cell, nameW int, cursor bool) string {
	line := "   " + m.row(c, nameW, cursor)
	if u := c.Unit; u != nil && u.Findings > 0 {
		line += " " + fg(theme.Subtext0).Render(fmt.Sprintf("★%d", u.Findings))
	}
	if t := c.clock(false); t != "" {
		line += "  " + fg(c.clockColor()).Render(t)
	}
	if text := oneLine(withoutName(c.Line, c.ID)); text != "" {
		line += "  " + fg(theme.Text).Render(text)
	}
	return ansi.Truncate(line, max(m.w-1, 1), "…")
}
