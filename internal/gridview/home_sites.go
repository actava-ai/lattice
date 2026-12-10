package gridview

// Element tiles: with few campaigns, each is a tile on the
// lattice, read as an element in a periodic table is. Top left, n, the
// units it plans; top right, its failed units (✖, only when there are
// some) and findings (★, when they are known); its name in the middle;
// at the bottom its state's glyph, done of n and what it spent. Under the
// tile, dim, its pool. A dim bond joins two tiles side by side on the same
// pool, and nothing else: every mark means data. Corners are square; the
// cursor's tile is the heavy box in the accent.

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// Tile geometry: a tile is siteH rows and its pool's line under it, at
// least siteMinW columns and wider for a long name, up to siteMaxW, with
// siteGap columns to the next, where a bond goes. Panes narrower than
// sitePane show names, not tiles.
const (
	siteIndent         = 3
	siteGap            = 4
	siteH              = 7
	siteRowH           = siteH + 1
	siteMinW, siteMaxW = 16, 22
	sitePane           = 70
	bondRow            = 2 // the tile line a bond is drawn on
)

// fitSites lays cells out as element tiles in w×h, w the pane less two
// columns, when they all fit.
func fitSites(cells []Cell, w, h int) (Layout, bool) {
	n := len(cells)
	if n == 0 || w+2 < sitePane {
		return Layout{}, false
	}
	tw := siteMinW
	for _, c := range cells {
		tw = max(tw, lipgloss.Width(c.label())+4)
	}
	tw = min(tw, siteMaxW)
	cols := (w + 1 - siteIndent + siteGap) / (tw + siteGap)
	if cols < 1 {
		return Layout{}, false
	}
	rows := (n + cols - 1) / cols
	if rows*siteRowH > h {
		return Layout{}, false
	}
	return Layout{Mode: ModeSite, Per: 1, CellW: tw + siteGap, TileH: siteRowH, Cols: cols, Rows: rows, Cells: n}, true
}

// bond says a and b, side by side, run on one pool.
func bond(a, b Cell) bool {
	return a.Site != nil && b.Site != nil && a.Site.Pool != "" && a.Site.Pool == b.Site.Pool
}

// bondedAny says a bond is drawn between two of cells laid out as lay.
func bondedAny(cells []Cell, lay Layout) bool {
	for i := 1; i < len(cells); i++ {
		if i%lay.Cols != 0 && bond(cells[i-1], cells[i]) {
			return true
		}
	}
	return false
}

// siteGrid draws cells as rows of tiles, the cursor's count of the first
// being base, and records each tile's zone from row y.
func (m *Model) siteGrid(lay Layout, cells []Cell, base, y int) string {
	tw := lay.CellW - siteGap
	pad := strings.Repeat(" ", siteIndent)
	var b strings.Builder
	for r := range lay.Rows {
		row := cells[r*lay.Cols : min((r+1)*lay.Cols, len(cells))]
		tiles := make([][]string, len(row))
		var pools strings.Builder
		pools.WriteString(pad)
		for j, c := range row {
			tiles[j] = m.siteTile(c, tw, base+r*lay.Cols+j == m.cursor)
			x := siteIndent + j*lay.CellW
			m.zones = append(m.zones, zone{x0: x, x1: x + tw, y0: y + r*lay.TileH, y1: y + (r+1)*lay.TileH, kind: zCell, i: base + r*lay.Cols + j})
			if j > 0 {
				pools.WriteString(strings.Repeat(" ", siteGap))
			}
			pools.WriteString(fg(theme.Idle).Render(padRight(" "+clip(sitePool(c), tw-1), tw)))
		}
		for l := range siteH {
			b.WriteString(pad)
			for j := range row {
				b.WriteString(tiles[j][l])
				if j < len(row)-1 {
					gap := strings.Repeat(" ", siteGap)
					if l == bondRow && bond(row[j], row[j+1]) {
						gap = fg(theme.Overlay0).Render(strings.Repeat("─", siteGap))
					}
					b.WriteString(gap)
				}
			}
			b.WriteString("\n")
		}
		b.WriteString(strings.TrimRight(pools.String(), " ") + "\n")
	}
	return b.String()
}

// sitePool is the line under a tile: its campaign's pool, or this machine.
func sitePool(c Cell) string {
	if c.Site == nil || c.Site.Pool == "" {
		return "this machine"
	}
	return c.Site.Pool
}

// siteTile is one tile, tw columns by siteH rows, a line each.
func (m *Model) siteTile(c Cell, tw int, cursor bool) []string {
	iw := tw - 2
	lk := lookOf(c.State)
	name := fg(c.nameColor(theme.Text)).Bold(true).Render(clip(c.label(), iw-2))
	glyph := fg(lk.Color()).Render(lk.Glyph)
	// Not a campaign (the local agents): its line's first part top left
	// ("4 agents"), its next, the most urgent, at the bottom.
	first, rest, _ := strings.Cut(c.Line, " · ")
	next, _, _ := strings.Cut(rest, " · ")
	top, bottom := fg(theme.Text).Render(clip(first, iw)), glyph+" "+fg(theme.Subtext0).Render(clip(next, iw-2))
	if s := c.Site; s != nil {
		var marks []string
		if s.Failed > 0 {
			marks = append(marks, fg(looks[Failed].Color()).Render(fmt.Sprintf("✖%d", s.Failed)))
		}
		if s.Findings >= 0 {
			marks = append(marks, fg(theme.Text).Render(fmt.Sprintf("★%d", s.Findings)))
		}
		top = apart(fg(theme.Text).Render(Count(s.Units)), strings.Join(marks, " "), iw)
		bottom = apart(glyph+" "+fg(theme.Text).Render(fmt.Sprintf("%d/%d", s.Done, s.Units)), fg(theme.Subtext0).Render(tileMoney(s.Spent))+" ", iw)
	}
	mid := (iw - lipgloss.Width(name)) / 2
	lines := []string{top, "", strings.Repeat(" ", max(mid, 0)) + name, "", bottom}
	border, bc := lipgloss.NormalBorder(), theme.Surface2
	if cursor {
		border, bc = lipgloss.ThickBorder(), theme.Select
	}
	box := lipgloss.NewStyle().Border(border).BorderForeground(lipgloss.Color(bc)).Width(iw).Height(siteH - 2)
	return strings.Split(box.Render(strings.Join(lines, "\n")), "\n")
}

// apart is left and right on one line of w columns, right dropped when
// both do not fit.
func apart(left, right string, w int) string {
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

// padRight pads s with blanks to w columns.
func padRight(s string, w int) string {
	return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
}

// tileMoney is spend in the room a tile has: "$1.2", "$63", "$1,204".
func tileMoney(v float64) string {
	switch {
	case v >= 1000:
		return Money(v)
	case v >= 10:
		return fmt.Sprintf("$%.0f", v)
	}
	return fmt.Sprintf("$%.1f", v)
}
