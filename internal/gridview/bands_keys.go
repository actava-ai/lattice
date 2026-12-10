package gridview

// Walking the lattice: the arrows move within a band, and ↓
// from a band's last row lands on the next band's nearest column (↑ the
// reverse), so walking down the map follows its bonds. [ goes to a unit
// the cursor's unit needs, ] to one that needs it, the most urgent first
// (✖, ●, ▲, then the newest ended); the same key again goes to the next.

import (
	"slices"
	"time"
)

// hopBind is [ and ] on the map of bands; the Keys page lists them only
// when the campaign has a bond, drawn unless a filter or the flat map
// hides it: the keys go to units hidden too.
func hopBind() bind {
	return key([]string{"[", "]"}, "[ ]", "go to a unit it needs, or one that needs it; again for the next", act2((*Model).hop)).
		only(func(m *Model) bool { return m.banded() && m.anyBond() }, "no unit here needs another")
}

// bandMove moves the cursor within its band, and across to the next or
// the one above past its edge.
func (m *Model) bandMove(k string) {
	p := m.bandPlan()
	base := 0
	for i, s := range p.secs {
		if m.cursor >= base+s.lay.Cells && i < len(p.secs)-1 {
			base += s.lay.Cells
			continue
		}
		j, lay := m.cursor-base, s.lay
		to, x, ok := moveIn(lay, j, k)
		switch {
		case ok:
			m.cursor = base + to
		case (k == "down" || k == "j" || k == "right" || k == "l") && i < len(p.secs)-1:
			m.cursor = base + lay.Cells + cellAt(p.secs[i+1].lay, x, true, k == "right" || k == "l")
		case (k == "up" || k == "k" || k == "left" || k == "h") && i > 0:
			up := p.secs[i-1].lay
			m.cursor = base - up.Cells + cellAt(up, x, false, k == "left" || k == "h")
		}
		return
	}
}

// moveIn is cell j of lay moved by key k: where it lands, and the column
// it was at, in cells' widths from the band's left; ok is false past the
// band's edge.
func moveIn(lay Layout, j int, k string) (to, x int, ok bool) {
	rows, cols := max(lay.Rows, 1), max(lay.Cols, 1)
	r, c := j/cols, j%cols
	if lay.Mode == ModeRow { // down a column, then the next
		r, c = j%rows, j/rows
	}
	x = c*lay.CellW + lay.CellW/2
	dr, dc := map[string]int{"up": -1, "k": -1, "down": 1, "j": 1}[k], map[string]int{"left": -1, "h": -1, "right": 1, "l": 1}[k]
	r, c = r+dr, c+dc
	if r < 0 || r >= rows || c < 0 || c >= cols {
		return j, x, false
	}
	to = r*cols + c
	if lay.Mode == ModeRow {
		to = c*rows + r
	}
	if to >= lay.Cells {
		return j, x, false
	}
	return to, x, true
}

// cellAt is the cell of lay nearest column x on its first row (top) or
// its last; with edge, its first cell (top) or its last.
func cellAt(lay Layout, x int, top, edge bool) int {
	n := max(lay.Cells, 1)
	if edge {
		if top {
			return 0
		}
		return n - 1
	}
	rows, cols := max(lay.Rows, 1), max(lay.Cols, 1)
	c := min(max(x/max(lay.CellW, 1), 0), cols-1)
	r := 0
	if !top {
		r = rows - 1
	}
	i := r*cols + c
	if lay.Mode == ModeRow {
		i = c*rows + r
	}
	return min(i, n-1)
}

// hop is [ or ]: the next unit the cursor's unit needs, or that needs it.
func (m *Model) hop(k string) {
	c, n, ok := m.slotCell(m.cursor)
	switch {
	case !ok:
		return
	case n > 1 || c.Unit == nil:
		m.flash(k + ": one unit at a time, Enter zooms in")
		return
	}
	if m.hopKey == k && m.hopAt < len(m.hopList) && m.hopList[m.hopAt] == c.ID {
		m.hopAt = (m.hopAt + 1) % len(m.hopList)
		m.goUnit(m.hopList[m.hopAt])
		return
	}
	list := m.hopTargets(c, k == "[")
	if len(list) == 0 {
		m.hopKey = ""
		if k == "[" {
			m.flash("[: " + c.ID + " needs nothing")
		} else {
			m.flash("]: nothing needs " + c.ID)
		}
		return
	}
	m.hopKey, m.hopList, m.hopAt = k, list, 0
	m.goUnit(list[0])
}

// hopTargets are the units that c needs (needs), or that need it, the
// most urgent first: failed, waiting, retrying, then the newest ended.
// They are looked for among all the units, not only those a filter shows.
func (m *Model) hopTargets(c Cell, needs bool) []string {
	var out []Cell
	if needs {
		set := unitSet(c.Unit.Needs)
		for _, v := range m.snap.Cells {
			if set[v.ID] {
				out = append(out, v)
			}
		}
	} else {
		// A group's units share their needs: one look a group.
		seen := map[string]bool{}
		for _, v := range m.snap.Cells {
			if v.Unit == nil {
				continue
			}
			g := v.Unit.Group
			has, ok := seen[g]
			if !ok || g == "" {
				has = slices.Contains(v.Unit.Needs, c.ID)
				seen[g] = has
			}
			if has {
				out = append(out, v)
			}
		}
	}
	urgency := func(s string) int {
		if i := slices.Index([]string{Failed, Waiting, Retrying}, s); i >= 0 {
			return i
		}
		return 3
	}
	slices.SortStableFunc(out, func(a, b Cell) int {
		if d := urgency(a.State) - urgency(b.State); d != 0 {
			return d
		}
		return ended(b).Compare(ended(a))
	})
	ids := make([]string, len(out))
	for i, v := range out {
		ids[i] = v.ID
	}
	return ids
}

// ended is when c's unit's latest attempt ended; zero when unknown.
func ended(c Cell) time.Time {
	if c.Unit != nil {
		return c.Unit.Ended
	}
	return time.Time{}
}

// goUnit moves the cursor to unit id; a filter or a zoom that hides it
// goes first, as Esc would take it away.
func (m *Model) goUnit(id string) {
	at := func() int { return slices.IndexFunc(m.visible(), func(c Cell) bool { return c.ID == id }) }
	i := at()
	if i < 0 && (len(m.filter) > 0 || m.siteQuery != "" || m.hi > m.lo) {
		m.clearFilter()
		m.siteQuery, m.lo, m.hi, m.zoomFiltered = "", 0, 0, false
		i = at()
	}
	if i >= 0 {
		m.cursor, m.moved = m.slotOf(i), true
		m.unpickNow()
	}
}
