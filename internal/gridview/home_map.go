package gridview

// The home's map: one section of this session's campaigns, and
// with e a second of the earlier ones under a heading of its own, never
// mixed in. A few campaigns are element tiles; more are lines, rows,
// chips or dots, as any map. The cursor is one count across the
// sections' cells, so the keys, the clicks and the record follow it.

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// homeSection is one section of the map: its heading ("" for none), the
// visible cells from..from+n it holds, and how they are laid out.
type homeSection struct {
	title   string
	from, n int
	lay     Layout
}

// homePlan is the map as laid out: its sections, and whether a bond is
// drawn between two tiles.
type homePlan struct {
	secs   []homeSection
	bonded bool
}

// dense says the map shows names, not tiles.
func (p homePlan) dense() bool { return len(p.secs) > 0 && p.secs[0].lay.Mode != ModeSite }

// combined is the map as one Layout, for what counts its cells (the
// cursor's bounds, the legend's note, a zoom).
func (p homePlan) combined() Layout {
	if len(p.secs) == 0 {
		return Layout{Mode: ModeDot, Per: 1, CellW: 2, TileH: 1, Cols: 1}
	}
	l := p.secs[0].lay
	for _, s := range p.secs[1:] {
		l.Rows += s.lay.Rows
		l.Cells += s.lay.Cells
		l.Per = 1
	}
	return l
}

func (m *Model) homePlan() homePlan { return m.planFor(m.visible()) }

// homeMapRows is the rows the map may take: the pane less the chrome; on a
// pane too short, the lists give way first.
func (m *Model) homeMapRows() int {
	h := m.h - m.homeChrome()
	if h < minMapRows {
		h = max(min(minMapRows, h+m.listRows()), 1)
	}
	return h
}

// planFor lays cells out in the map's rows: this session's first, then,
// when the cells hold them, the earlier ones under their heading.
func (m *Model) planFor(cells []Cell) homePlan {
	h, w := m.homeMapRows(), max(m.w-2, 10)
	nameW := rowName(cells) + m.markW()
	split := slices.IndexFunc(cells, func(c Cell) bool { return c.Site != nil && c.Site.Earlier })
	var p homePlan
	switch {
	case split < 0:
		p.secs = []homeSection{{from: 0, n: len(cells), lay: homeFit(cells, nameW, w, h)}}
	case split == 0:
		p.secs = []homeSection{{title: "Earlier · " + Count(len(cells)), n: len(cells), lay: homeFit(cells, nameW, w, h-1)}}
	default:
		first := cut(fitDense(split, nameW, w, h-3), split, w, h-3)
		left := h - 2 - first.Rows*first.TileH
		rest := len(cells) - split
		p.secs = []homeSection{
			{title: "This session · " + Count(split), n: split, lay: first},
			{title: "Earlier · " + Count(rest), from: split, n: rest, lay: cut(fitDense(rest, nameW, w, left), rest, w, left)},
		}
	}
	for i, s := range p.secs {
		if s.lay.Mode == ModeSite {
			p.bonded = p.bonded || bondedAny(cells[s.from:s.from+s.n], s.lay)
		}
		if s.title != "" && s.lay.Cells < s.n {
			p.secs[i].title += fmt.Sprintf(", the first %s shown", Count(s.lay.Cells))
		}
	}
	return p
}

// homeFit is Fit for the home: element tiles when they fit, else the
// dense modes.
func homeFit(cells []Cell, nameW, w, h int) Layout {
	if l, ok := fitSites(cells, w, h); ok {
		return l
	}
	return fitDense(len(cells), nameW, w, h)
}

// cut keeps a section of two to a cell a dot: a map of buckets would zoom
// across both sections, so what does not fit is left out, and its heading
// says how many show.
func cut(l Layout, n, w, h int) Layout {
	if l.Per <= 1 {
		return l
	}
	h = max(h, 0)
	return Layout{Mode: ModeDot, Per: 1, CellW: 1, TileH: 1, Cols: w, Rows: min(h, (n+w-1)/w), Cells: min(n, w*h)}
}

// homeMap draws the map's sections from row y0 and records where each
// cell is, by its place in the cursor's count.
func (m *Model) homeMap(p homePlan, y0 int) string {
	var b strings.Builder
	cells := m.visible()
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	base, y := 0, y0
	for _, s := range p.secs {
		if s.title != "" {
			b.WriteString(" " + bold.Render(clip(s.title, m.w-2)) + "\n")
			y++
		}
		own := Bucket(cells[s.from:s.from+s.n], s.lay.Per)
		own = own[:min(len(own), s.lay.Cells)]
		b.WriteString(m.section(s.lay, own, base, y))
		base += s.lay.Cells
		y += s.lay.Rows * s.lay.TileH
	}
	return b.String()
}

// section draws one section's cells with the cursor's count starting at
// base, and records their zones from row y.
func (m *Model) section(lay Layout, cells []Cell, base, y int) string {
	if lay.Mode == ModeSite {
		return m.siteGrid(lay, cells, base, y)
	}
	for r := range lay.Rows {
		for c := range lay.Cols {
			i := r*lay.Cols + c
			if lay.Mode == ModeRow {
				i = rowAt(lay, r, c)
			}
			if i < len(cells) {
				x := 1 + c*lay.CellW
				m.zones = append(m.zones, zone{x0: x, x1: x + lay.CellW, y0: y + r*lay.TileH, y1: y + (r+1)*lay.TileH, kind: zCell, i: base + i})
			}
		}
	}
	saved := m.cursor
	m.cursor -= base // the renderers mark the cell at m.cursor
	defer func() { m.cursor = saved }()
	switch lay.Mode {
	case ModeLine:
		return m.lineGrid(lay, cells)
	case ModeRow:
		return m.rowGrid(lay, cells)
	case ModeChip:
		return m.chipGrid(lay, cells)
	}
	return m.dotGrid(lay, cells)
}

// homeCellAt is the cell at place slot of the cursor's count, with how
// many campaigns it stands for (more than one in a bucket).
func (m *Model) homeCellAt(p homePlan, slot int) (Cell, int, bool) {
	cells := m.visible()
	base := 0
	for _, s := range p.secs {
		if slot >= base+s.lay.Cells {
			base += s.lay.Cells
			continue
		}
		from := s.from + (slot-base)*s.lay.Per
		if slot < base || from >= s.from+s.n {
			return Cell{}, 0, false
		}
		group := cells[from:min(from+s.lay.Per, s.from+s.n)]
		return Bucket(group, s.lay.Per)[0], len(group), true
	}
	return Cell{}, 0, false
}

// homeMove moves the cursor within its section, and across to the next
// or the last one past its edge.
func (m *Model) homeMove(k string) {
	p := m.homePlan()
	base := 0
	for i, s := range p.secs {
		if m.cursor >= base+s.lay.Cells && i < len(p.secs)-1 {
			base += s.lay.Cells
			continue
		}
		d := map[string]int{"left": -1, "h": -1, "right": 1, "l": 1, "up": -s.lay.Cols, "k": -s.lay.Cols, "down": s.lay.Cols, "j": s.lay.Cols}[k]
		if s.lay.Mode == ModeRow {
			d = rowMoves(s.lay)[k]
		}
		to := m.cursor - base + d
		switch {
		case to >= 0 && to < s.lay.Cells:
			m.cursor = base + to
		case d > 0 && i < len(p.secs)-1:
			m.cursor = base + s.lay.Cells
		case d < 0 && i > 0:
			m.cursor = base - 1
		default:
			m.cursor = base + max(0, min(to, s.lay.Cells-1))
		}
		return
	}
}

// homeNext moves the cursor to the next campaign that calls for a look.
func (m *Model) homeNext() {
	p := m.homePlan()
	n := p.combined().Cells
	for step := 1; step <= n; step++ {
		i := (m.cursor + step) % n
		if c, _, ok := m.homeCellAt(p, i); ok && c.urgent() {
			m.cursor = i
			return
		}
	}
}
