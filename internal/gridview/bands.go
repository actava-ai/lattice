package gridview

// A campaign as a lattice: the map is a stack of bands, one a
// group of units, top to bottom from the inputs to the units nothing
// builds on. Each band has a dim header with its numbers; a bond in words
// joins a band to the one above it that it needs. The units sit in a band
// in the map's modes (tiles, lines, rows, chips, dots, buckets), one mode
// for the whole map: the biggest in which every band fits. When the bands'
// headers and bonds would take more than a third of the map, it falls back
// to one flat band, and the legend says where a unit's needs are.

import (
	"time"
)

// UnitInfo is a campaign unit as its tile and its record say it.
type UnitInfo struct {
	Group string
	// Item is the unit's item, when its group lists them ("ledger"): rows
	// name the unit by its number and item.
	Item string
	// Attempt is its latest attempt, of Attempts it may have.
	Attempt, Attempts int
	Findings          int // its findings, withdrawn ones too
	Spent             float64
	// Ran is how long its latest attempt ran, or has run; Ended when it
	// ended (zero while it runs).
	Ran   time.Duration
	Ended time.Time
	// Needs are the units it needs, and NeedsText says them in words with
	// how they went ("needs 9 research, all done").
	Needs     []string
	NeedsText string
	// Wrote is what a done unit left in its folder ("summary.md, data.csv").
	Wrote string
}

// Band is one band of the map: the snapshot's cells From..From+N.
type Band struct {
	Name    string
	From, N int
	// Depth is its layer, 0 for the inputs: bands of one depth are one
	// layer of the lattice.
	Depth int
	// Done and Failed count its units that ended; Findings, Spent and Ran
	// are its numbers (Ran from its first start to its last end).
	Done, Failed, Findings int
	Spent                  float64
	Ran                    time.Duration
	// Bond says what it needs of the band above, in words; "" for none.
	// Also names the other bands it needs, which no line is drawn to.
	Bond string
	Also []string
}

// bandSec is one band as the map lays it out: the band (-1 for the flat
// fallback), its visible cells from..from+n, and how they are laid out.
type bandSec struct {
	band    int
	from, n int
	lay     Layout
	bond    bool // a bond to the section above is drawn
}

// one says the section is a band of one unit: a line, or a tile of its
// own in tile mode.
func (s bandSec) one() bool { return s.n == 1 }

// bandPlan is the map as laid out: its sections, the mode they share, and
// for tiles their width (with the gap) and body lines. rail says bonds are
// drawn as a rail at the left (a narrow pane); flat, when above 0, is the
// fallback's count of layers.
type bandPlan struct {
	secs         []bandSec
	mode         string
	per          int
	tileW, tileL int
	rail         bool
	flat         int
}

// combined is the map as one Layout, for what counts its cells.
func (p bandPlan) combined() Layout {
	l := Layout{Mode: p.mode, Per: max(p.per, 1), CellW: 2, TileH: 1, Cols: 1, flat: p.flat, bonds: p.bonded()}
	for i, s := range p.secs {
		if i == 0 {
			l.CellW, l.TileH, l.Cols = s.lay.CellW, s.lay.TileH, s.lay.Cols
		}
		l.Rows += s.lay.Rows
		l.Cells += s.lay.Cells
	}
	return l
}

// bonded says a bond is drawn.
func (p bandPlan) bonded() bool {
	for _, s := range p.secs {
		if s.bond {
			return true
		}
	}
	return false
}

// banded says the view draws its map as bands.
func (m *Model) banded() bool { return len(m.snap.Bands) > 0 && m.snap.Home == nil }

// bandSecs splits cells, the visible ones, into their bands' sections, in
// order; a band with no cell in view has none.
func (m *Model) bandSecs(cells []Cell) []bandSec {
	at := m.visibleAt()
	if len(at) != len(cells) { // cells are not the view's: take them in order
		at = make([]int, len(cells))
		for i := range at {
			at[i] = i
		}
	}
	var secs []bandSec
	b := 0
	for i, idx := range at {
		for b < len(m.snap.Bands) && idx >= m.snap.Bands[b].From+m.snap.Bands[b].N {
			b++
		}
		if b >= len(m.snap.Bands) {
			break
		}
		if len(secs) == 0 || secs[len(secs)-1].band != b {
			secs = append(secs, bandSec{band: b, from: i})
		}
		secs[len(secs)-1].n++
	}
	for i := 1; i < len(secs); i++ {
		secs[i].bond = secs[i].band == secs[i-1].band+1 && m.snap.Bands[secs[i].band].Bond != ""
	}
	return secs
}

// bandFlatRows is the rows of the map a band needs, at least, before the
// map falls back to one flat band: many small groups, or a short pane.
const bandFlatRows = 3

// bandPlanFor lays cells out as bands in the map's rows.
func (m *Model) bandPlanFor(cells []Cell, h int) bandPlan {
	secs := m.bandSecs(cells)
	rail := m.w < 80
	if len(secs) > 1 && (len(secs) > max(h/bandFlatRows, 1) || m.bandOverhead(secs, rail)+len(secs) > h) {
		depths := map[int]bool{}
		for _, b := range m.snap.Bands {
			depths[b.Depth] = true
		}
		layers := len(depths)
		secs = []bandSec{{band: -1, n: len(cells)}}
		p := m.fitBands(cells, secs, h, rail)
		p.flat = layers
		return p
	}
	return m.fitBands(cells, secs, h, rail)
}

// bandOverhead is the rows the sections take besides their cells: a
// header each (none for the flat band), and each bond's rows: a rail's
// one, a stem's one under a band of one unit, else a bus and a stem.
func (m *Model) bandOverhead(secs []bandSec, rail bool) int {
	n := 0
	for i, s := range secs {
		if s.band >= 0 {
			n++
		}
		if s.bond {
			n += m.bondRows(secs[i-1], rail)
		}
	}
	return n
}

// bondRows is the rows a bond under section up takes.
func (m *Model) bondRows(up bandSec, rail bool) int {
	if rail || up.one() {
		return 1
	}
	return 2
}
