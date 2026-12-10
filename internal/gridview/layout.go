package gridview

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Layout modes, biggest first: a tile per unit (a box with its name,
// state and latest lines, like a wall pane), a line per unit (its glyph,
// name, state and latest line), a row per unit (its glyph and whole name),
// a chip per unit (its glyph and short name), or a dot per unit or bucket
// of units.
const (
	ModeTile = "tile"
	ModeLine = "line"
	ModeRow  = "row"
	ModeChip = "chip"
	ModeDot  = "dot"
	// ModeSite is the grid's home with few campaigns: each an element
	// tile on the lattice (home_sites.go).
	ModeSite = "site"
)

// Tile and chip sizes, in columns and rows.
const (
	minTileW, maxTileW = 22, 64
	maxTileH           = 14
	// boxTileH is the shortest tile: its border, its head and two lines.
	// Below it a unit is a row: its glyph and whole name, no line (the
	// legend shows the line of the unit under the cursor).
	boxTileH = 5
	// maxRowName is the widest name a row shows.
	maxRowName = 24
	// lineText is the least a line needs beside a unit's name: its glyph,
	// its state word and some of its latest line.
	lineText = 25
	ChipW    = 9
)

// Layout is how n cells fit a w×h area: Mode, Per units to a cell (1 when
// they all fit), CellW columns per cell, TileH rows per cell (1 but for
// tiles), and the grid's Cols and Rows. Rows fill a column before the
// next one, so units named alike stay together; the other modes fill a
// row first.
type Layout struct {
	Mode                                 string
	Per, CellW, TileH, Cols, Rows, Cells int
	// flat and bonds, for a map of bands, are the fallback's count of
	// layers and whether a bond is drawn: the legend's note says them.
	flat  int
	bonds bool
}

// Fit lays n units, whose names are up to nameW wide, into w×h at the
// biggest size that holds them all: tiles, else lines, else rows, else
// chips, else dots (two columns a dot, one, then buckets).
func Fit(n, nameW, w, h int) Layout { return FitTiles(n, nameW, w, h, maxTileH) }

// FitTiles is Fit with tiles no taller than tileH rows (at least
// boxTileH): for cells with one line to show, whose tiles would be mostly
// empty at full height.
func FitTiles(n, nameW, w, h, tileH int) Layout {
	w, h = max(w, 1), max(h, 1)
	if l, ok := fitTiles(n, w, h, min(max(tileH, boxTileH), maxTileH)); ok {
		return l
	}
	return fitDense(n, nameW, w, h)
}

// fitDense is Fit below tiles: lines, else rows, else chips, else dots.
func fitDense(n, nameW, w, h int) Layout {
	w, h = max(w, 1), max(h, 1)
	if l, ok := fitLines(n, nameW, w, h); ok {
		return l
	}
	if l, ok := fitRows(n, min(nameW, maxRowName), w, h); ok {
		return l
	}
	if cols := w / ChipW; n > 0 && cols > 0 && (n+cols-1)/cols <= h {
		return Layout{Mode: ModeChip, Per: 1, CellW: ChipW, TileH: 1, Cols: cols, Rows: (n + cols - 1) / cols, Cells: n}
	}
	if n <= 0 {
		return Layout{Mode: ModeDot, Per: 1, CellW: 2, TileH: 1, Cols: max(w/2, 1), Rows: 0}
	}
	for _, cw := range []int{2, 1} {
		cols := max(w/cw, 1)
		if n <= cols*h {
			return Layout{Mode: ModeDot, Per: 1, CellW: cw, TileH: 1, Cols: cols, Rows: (n + cols - 1) / cols, Cells: n}
		}
	}
	per := (n + w*h - 1) / (w * h)
	cells := (n + per - 1) / per
	return Layout{Mode: ModeDot, Per: per, CellW: 1, TileH: 1, Cols: w, Rows: (cells + w - 1) / w, Cells: cells}
}

// tileAspect is the tile shape fitTiles aims for, columns per row: about
// a wall pane's, since a terminal cell is twice as tall as it is wide.
const tileAspect = 3.5

// fitTiles picks the column count whose tiles are closest to tileAspect,
// then the largest, then the one with more columns: a few units get a
// wall of readable boxes, not one column of tall slivers or long strips.
func fitTiles(n, w, h, maxH int) (Layout, bool) {
	best, found := Layout{}, false
	bestOff, bestArea := 0.0, 0
	for cols := 1; cols <= n && cols*minTileW <= w; cols++ {
		rows := (n + cols - 1) / cols
		tw, th := min(w/cols, maxTileW), min(h/rows, maxH)
		if th < boxTileH {
			continue
		}
		off, area := math.Abs(math.Log(float64(tw)/float64(th)/tileAspect)), tw*th
		if !found || off < bestOff-0.05 || (off <= bestOff+0.05 && area >= bestArea) {
			best, bestOff, bestArea, found = Layout{Mode: ModeTile, Per: 1, CellW: tw, TileH: th, Cols: cols, Rows: rows, Cells: n}, off, area, true
		}
	}
	return best, found
}

// fitLines gives each unit a line of its own when they all fit, so its
// latest line shows in the map.
func fitLines(n, nameW, w, h int) (Layout, bool) {
	if n <= 0 || n > h || w < min(nameW, maxRowName)+lineText {
		return Layout{}, false
	}
	return Layout{Mode: ModeLine, Per: 1, CellW: w, TileH: 1, Cols: 1, Rows: n, Cells: n}, true
}

// fitRows packs names into as many columns as fit, so the grid takes the
// fewest rows and the lists below it the most.
func fitRows(n, nameW, w, h int) (Layout, bool) {
	if n <= 0 || nameW <= 0 {
		return Layout{}, false
	}
	cols := min(n, w/(nameW+2+rowGap))
	if cols < 1 {
		return Layout{}, false
	}
	rows := (n + cols - 1) / cols
	if rows > h {
		return Layout{}, false
	}
	return Layout{Mode: ModeRow, Per: 1, CellW: w / cols, TileH: 1, Cols: cols, Rows: rows, Cells: n}, true
}

// rowName is the name width rows show for cells.
func rowName(cells []Cell) int {
	n := 0
	for _, c := range cells {
		n = max(n, ansi.StringWidth(c.label()))
	}
	return min(n, maxRowName)
}

// Bucket folds cells into groups of per, each shown as its most urgent
// state. A group's ID is its first unit's.
func Bucket(cells []Cell, per int) []Cell {
	if per <= 1 {
		return cells
	}
	out := make([]Cell, 0, (len(cells)+per-1)/per)
	for i := 0; i < len(cells); i += per {
		group := cells[i:min(i+per, len(cells))]
		best, alert := group[0], group[0].Alert
		for _, c := range group[1:] {
			alert = alert || c.Alert
			if rank(c.State) < rank(best.State) {
				best = c
			}
		}
		out = append(out, Cell{ID: group[0].ID, State: best.State, Alert: alert})
	}
	return out
}

// Count formats n with thousands separators: 18,340.
func Count(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// Money formats dollars for a card: $0.42, $12.30, $1,204.
func Money(v float64) string {
	if v >= 1000 {
		return "$" + Count(int(v+0.5))
	}
	return fmt.Sprintf("$%.2f", v)
}
