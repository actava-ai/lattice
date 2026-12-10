package gridview

// A unit's tile in a band: a smaller element tile. Its name is
// in the top border with its state's glyph at the right, its result under
// it, and its findings, time and spend (★N · Δt · $) in the bottom border.
// Square corners; the cursor's tile is the heavy box in the accent. A
// narrow tile cuts the name before it drops a part of the foot, $ first,
// then Δt.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// bandTiles draws a band's cells as rows of tiles from column x and row y,
// the cursor's count of the first being base (the renderers' m.cursor is
// already relative to it).
func (m *Model) bandTiles(lay Layout, cells []Cell, base, x, y int) []string {
	var out []string
	box := lay.CellW - 1
	for r := range lay.Rows {
		row := cells[r*lay.Cols : min((r+1)*lay.Cols, len(cells))]
		tiles := make([][]string, len(row))
		for j, c := range row {
			i := r*lay.Cols + j
			tiles[j] = m.bandTile(c, box, lay.TileH-2, i == m.cursor && !m.inList)
			x0 := x + j*lay.CellW
			m.zones = append(m.zones, zone{x0: x0, x1: x0 + box, y0: y + r*lay.TileH, y1: y + (r+1)*lay.TileH, kind: zCell, i: base + i})
		}
		for l := range lay.TileH {
			var b strings.Builder
			b.WriteString(strings.Repeat(" ", x))
			for j := range tiles {
				if j > 0 {
					b.WriteString(" ")
				}
				b.WriteString(tiles[j][l])
			}
			out = append(out, b.String())
		}
	}
	return out
}

// bandTile is one unit's tile, w columns by lines+2 rows, a string a row.
func (m *Model) bandTile(c Cell, w, lines int, cursor bool) []string {
	lk := lookOf(c.State)
	bd, bc := lipgloss.NormalBorder(), theme.Surface2
	if slices.Contains(liveBorders, c.State) {
		bc = lk.Color()
	}
	if cursor {
		bd, bc = lipgloss.ThickBorder(), theme.Select
	}
	line := fg(bc)
	in := max(w-2, 4)
	// The top border: ┌ name ──── glyph ┐, the glyph with how long a
	// running unit has run.
	right := lk.Glyph
	if t := c.clock(true); t != "" {
		right += " " + t
	}
	right = " " + right + " "
	name := clip(c.label(), max(in-lipgloss.Width(right)-3, 3))
	fill := max(in-lipgloss.Width(name)-2-lipgloss.Width(right), 0)
	top := line.Render(bd.TopLeft+" ") + fg(c.nameColor(theme.Text)).Bold(true).Render(name) + line.Render(" "+strings.Repeat(bd.Top, fill)) +
		fg(lk.Color()).Render(right) + line.Render(bd.TopRight)
	out := []string{top}
	body := m.tileBody(c, max(in-2, 1), lines)
	textSt := fg(theme.Text)
	if _, screen := m.screenOf(c); screen {
		textSt = fg(theme.Subtext0)
	}
	for i := range lines {
		t := ""
		if i < len(body) {
			t = body[i]
		}
		out = append(out, line.Render(bd.Left)+" "+textSt.Render(padRight(t, in-2))+" "+line.Render(bd.Right))
	}
	foot := tileFoot(c.Unit, in-2)
	if foot != "" {
		foot = " " + foot + " "
	}
	bottom := line.Render(bd.BottomLeft+strings.Repeat(bd.Bottom, max(in-lipgloss.Width(foot), 0))) + fg(theme.Subtext0).Render(foot) + line.Render(bd.BottomRight)
	return append(out, bottom)
}

// tileFoot is a unit's foot, ★N · Δt · $, in at most w columns: $ goes
// first, then Δt.
func tileFoot(u *UnitInfo, w int) string {
	if u == nil {
		return ""
	}
	var parts []string
	if u.Findings > 0 {
		parts = append(parts, fmt.Sprintf("★%d", u.Findings))
	}
	if u.Ran > 0 {
		parts = append(parts, "Δt "+tileSpan(u.Ran))
	}
	if u.Spent > 0 {
		parts = append(parts, Money(u.Spent))
	}
	for len(parts) > 0 && lipgloss.Width(strings.Join(parts, " · ")) > w {
		parts = parts[:len(parts)-1]
	}
	return strings.Join(parts, " · ")
}

// tileSpan is a unit's time: "45s", "4m02" under ten minutes, then as span
// says it ("12m", "1h21m").
func tileSpan(d time.Duration) string {
	if d >= time.Minute && d < 10*time.Minute {
		return fmt.Sprintf("%dm%02d", int(d.Minutes()), int(d.Seconds())%60)
	}
	return span(d)
}
