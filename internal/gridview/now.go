package gridview

// The now strip: while a campaign runs, one row of tiles
// above the map holds its units waiting, then working, with their live
// screens, so the few that move are not lost among hundreds that are done;
// the units retrying (no agent, no screen) fold into one last tile, so a
// storm of rate limits cannot crowd the live agents out. The map below keeps
// every unit where it was, and the strip keeps its rows while the campaign
// runs, a dim line when nothing moves, so the map never shifts. A click on
// a unit's tile selects it, a second opens it, as on the map; a click on the
// retrying tile shows only those units.

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/actava-ai/lattice/internal/theme"
)

// nowStates are the states that get a tile of their own, most urgent
// first.
var nowStates = []string{Waiting, Stalled, Working, Background}

const (
	// minMapRows is the fewest rows the map keeps under the strip.
	minMapRows = 3
	// tallScreen is the shortest screen whose strip shows three lines of
	// each agent's screen; a shorter one shows two.
	tallScreen = 40
)

// stripOn says the view keeps a strip: a running campaign's.
func (m *Model) stripOn() bool { return m.snap.Now && m.snap.Summary == "" }

// stripCols is the most tiles the strip holds: one row of them at this
// width, and no more screens than a refresh reads.
func (m *Model) stripCols() int { return min(maxTails, max(m.w-2, 0)/minTileW) }

// retrying is how many units are retrying: they share the last tile.
func (m *Model) retrying() []string {
	var ids []string
	for _, c := range m.snap.Cells {
		if c.State == Retrying {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// nowCells are the units with a tile of their own in the strip.
func (m *Model) nowCells() []Cell {
	if !m.stripOn() {
		return nil
	}
	limit := m.stripCols()
	if len(m.retrying()) > 0 {
		limit-- // the retrying tile's
	}
	var out []Cell
	for _, s := range nowStates {
		for _, c := range m.snap.Cells {
			if c.State == s && len(out) < limit {
				out = append(out, c)
			}
		}
	}
	return out
}

// stripRows is the rows the strip takes from the map, while the campaign
// runs whether anything moves or not: boxed tiles with three lines of
// screen on a tall screen, two on a short one, and none when the map,
// less a focus line, would keep fewer than minMapRows.
func (m *Model) stripRows() int {
	if !m.stripOn() || m.stripCols() == 0 {
		return 0
	}
	room := m.h - m.chromeRows() - m.listRows() - 1 // the focus line
	for _, h := range []int{boxTileH + 1, boxTileH} {
		if room-h >= minMapRows && (h == boxTileH || m.h >= tallScreen) {
			return h
		}
	}
	return 0
}

// strip draws the strip at row y, its tiles as the map draws tiles.
func (m *Model) strip(y int) string {
	h := m.stripRows()
	if h == 0 {
		return ""
	}
	cells, retry := m.nowCells(), m.retrying()
	n := len(cells)
	if len(retry) > 0 {
		n++
	}
	if n == 0 { // its rows stay, so the map does not move
		return " " + fg(theme.Idle).Render(m.quietNote()) + strings.Repeat("\n", h)
	}
	lay := Layout{Mode: ModeTile, Per: 1, CellW: min((m.w-2)/n, maxTileW), TileH: h, Cols: n, Rows: 1, Cells: n}
	at := m.cursorUnit()
	tiles := make([]string, 0, n)
	for i, c := range cells {
		tiles = append(tiles, m.tile(c, lay, c.ID == at || m.picked == nowPick(c.ID)))
		x := 1 + i*lay.CellW
		m.zones = append(m.zones, zone{x0: x, x1: x + lay.CellW, y0: y, y1: y + h, kind: zNow, key: c.ID})
	}
	if len(retry) > 0 {
		noun := m.noun()
		if len(retry) != 1 {
			noun += "s"
		}
		fold := Cell{ID: Count(len(retry)) + " " + noun, State: Retrying, Line: strings.Join(retry, ", ")}
		tiles = append(tiles, m.tile(fold, lay, m.filterKey == retryKey()))
		x := 1 + len(cells)*lay.CellW
		m.zones = append(m.zones, zone{x0: x, x1: x + lay.CellW, y0: y, y1: y + h, kind: zNow})
	}
	return m.tileRow(tiles)
}

// quietNote is the strip's line when nothing is working, waiting or
// retrying.
func (m *Model) quietNote() string {
	n := 0
	for _, c := range m.snap.Cells {
		if c.State == Queued {
			n++
		}
	}
	if n == 0 {
		return "nothing running"
	}
	return "nothing running · " + Count(n) + " queued"
}

func retryKey() string { return legendKey(Retrying, looks[Retrying].Word) }

// clickRetrying shows only the units retrying, as their legend item does;
// a second click shows all. The strip counts the whole campaign, so the
// zoom goes; filterBy drops a picked tile.
func (m *Model) clickRetrying() {
	m.lo, m.hi, m.zoomFiltered = 0, 0, false
	m.filterBy(retryKey(), looks[Retrying].Word, "", []string{Retrying})
}

// cursorUnit is the unit under the map's cursor; "" on a bucket, and while
// the keys move in the findings.
func (m *Model) cursorUnit() string {
	cells := m.visible()
	if m.inList || m.cursor >= len(cells) || m.layout().Per > 1 {
		return ""
	}
	return cells[m.cursor].ID
}

func nowPick(id string) string { return "now\x00" + id }

// unpickNow drops a strip tile's or an alerts line's pick once the cursor
// moves: ⏎ then opens the cursor's unit, not what was picked before.
func (m *Model) unpickNow() {
	if strings.HasPrefix(m.picked, nowPick("")) || strings.HasPrefix(m.picked, "n\x00") {
		m.picked = ""
	}
}

// clickNow selects a strip tile's unit: the map's cursor goes to it when
// the map shows it as a cell of its own, else the tile is picked. A click
// on the unit already selected opens it. The keys move in the map again.
func (m *Model) clickNow(id string) tea.Cmd {
	m.inList = false
	if m.cursorUnit() == id || m.picked == nowPick(id) {
		m.picked = ""
		return m.openItem(id)
	}
	m.picked = nowPick(id)
	if i := slices.IndexFunc(m.visible(), func(c Cell) bool { return c.ID == id }); i >= 0 && m.layout().Per == 1 {
		m.cursor, m.picked = i, ""
	}
	return nil
}
