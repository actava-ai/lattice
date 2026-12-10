package gridview

// How the bands share the map's rows: one mode for the whole
// map, the biggest in which every band fits under its header and bond:
// tiles, else lines, else rows, else chips, else dots, two columns a dot,
// then one, then buckets of the same size in every band. A band of one
// unit is a tile of its own in tile mode and a line in every other mode,
// never a lone dot.

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Band tiles: at least bandTileMin columns with their gap, at most
// bandTileMax, and two to bandTileLines lines of text under the name.
const (
	bandTileMin   = 28
	bandTileMax   = 44
	bandTileLines = 4
	bandIndent    = 3 // the columns before a dense band's cells
)

// fitBands lays secs out in h rows: the biggest mode that fits them all.
func (m *Model) fitBands(cells []Cell, secs []bandSec, h int, rail bool) bandPlan {
	if p, ok := m.fitBandTiles(cells, secs, h); ok {
		return p
	}
	nameW := rowName(cells) + m.markW()
	wd := max(m.w-bandIndent-1, 10)
	avail := h - m.bandOverhead(secs, rail)
	line := Layout{Mode: ModeLine, Per: 1, CellW: wd, TileH: 1, Cols: 1, Rows: 1, Cells: 1}
	try := func(mode string, per int, lay func(n int) (Layout, bool)) (bandPlan, bool) {
		p := bandPlan{mode: mode, per: per, rail: rail}
		rows := 0
		for _, s := range secs {
			l, ok := lay(s.n)
			if s.one() {
				l, ok = line, true
			}
			if !ok {
				return p, false
			}
			s.lay = l
			rows += l.Rows * l.TileH
			p.secs = append(p.secs, s)
		}
		return p, rows <= avail
	}
	grid := func(mode string, cw, per int) func(n int) (Layout, bool) {
		return func(n int) (Layout, bool) {
			cols := wd / cw
			if cols < 1 {
				return Layout{}, false
			}
			k := (n + per - 1) / per
			return Layout{Mode: mode, Per: per, CellW: cw, TileH: 1, Cols: min(cols, k), Rows: (k + cols - 1) / cols, Cells: k}, true
		}
	}
	rowW := min(nameW, maxRowName) + 2 + rowGap
	tries := []struct {
		mode string
		cw   int
	}{{ModeRow, rowW}, {ModeChip, ChipW}, {ModeDot, 2}, {ModeDot, 1}}
	if wd >= min(nameW, maxRowName)+lineText {
		if p, ok := try(ModeLine, 1, func(n int) (Layout, bool) {
			return Layout{Mode: ModeLine, Per: 1, CellW: wd, TileH: 1, Cols: 1, Rows: n, Cells: n}, true
		}); ok {
			return p
		}
	}
	for _, t := range tries {
		if p, ok := try(t.mode, 1, grid(t.mode, t.cw, 1)); ok {
			if t.mode == ModeRow {
				for i := range p.secs {
					if !p.secs[i].one() {
						p.secs[i].lay.CellW = wd / max(wd/rowW, 1)
					}
				}
			}
			return p
		}
	}
	total := 0
	for _, s := range secs {
		total += s.n
	}
	per := max(2, (total+wd*max(avail, 1)-1)/(wd*max(avail, 1)))
	for {
		p, ok := try(ModeDot, per, grid(ModeDot, 1, per))
		if ok || per >= total {
			return p
		}
		per += max(1, per/8)
	}
}

// fitBandTiles lays secs out as tiles when the pane is wide enough and
// they all fit: as many columns as bandTileMin allows, as tall as the
// longest line needs (two lines at least, three for a live screen).
func (m *Model) fitBandTiles(cells []Cell, secs []bandSec, h int) (bandPlan, bool) {
	w := m.w - 2
	if m.w < sitePane {
		return bandPlan{}, false
	}
	cols0 := max(1, w/bandTileMin)
	most := 0
	for _, s := range secs {
		most = max(most, s.n)
	}
	tw := min(w/max(min(cols0, most), 1), bandTileMax)
	need := 2
	for _, s := range secs {
		in := tw - 5 // the gap, the borders and a blank each side
		if s.one() {
			in = min(w, 2*tw) - 5
		}
		for _, c := range cells[s.from : s.from+s.n] {
			if c.Live {
				need = max(need, tailRows)
			}
			if text := strings.Join(strings.Fields(c.Line), " "); text != "" {
				need = max(need, strings.Count(ansi.Wrap(text, max(in, 4), " "), "\n")+1)
			}
		}
	}
	over := m.bandOverhead(secs, false)
	for l := min(need, bandTileLines); l >= 2; l-- {
		p := bandPlan{mode: ModeTile, per: 1, tileW: tw, tileL: l}
		rows := over
		for _, s := range secs {
			cols := min(cols0, s.n)
			s.lay = Layout{Mode: ModeTile, Per: 1, CellW: tw, TileH: 2 + l, Cols: cols, Rows: (s.n + cols - 1) / cols, Cells: s.n}
			if s.one() {
				s.lay.CellW = min(w, 2*tw)
			}
			rows += s.lay.Rows * s.lay.TileH
			p.secs = append(p.secs, s)
		}
		if rows <= h {
			return p, true
		}
	}
	return bandPlan{}, false
}
