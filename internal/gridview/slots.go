package gridview

// The cursor counts the map's cells as drawn: a unit each, or a bucket
// of units. A map of bands buckets each band on its own, so a
// cell never holds units of two bands; slotSpan and slotOf turn the
// cursor's count into the visible units it stands for, and back.

// slotSpan is the visible units cell i of the map stands for: from..to.
func (m *Model) slotSpan(i int) (from, to int, ok bool) {
	n := len(m.visible())
	if i < 0 {
		return 0, 0, false
	}
	if m.banded() {
		base := 0
		for _, s := range m.bandPlan().secs {
			if i < base+s.lay.Cells {
				f := s.from + (i-base)*s.lay.Per
				return f, min(f+s.lay.Per, s.from+s.n), f < s.from+s.n
			}
			base += s.lay.Cells
		}
		return 0, 0, false
	}
	per := max(m.layout().Per, 1)
	if i*per >= n {
		return 0, 0, false
	}
	return i * per, min((i+1)*per, n), true
}

// slotOf is the cell of the map that visible unit v is in.
func (m *Model) slotOf(v int) int {
	if m.banded() {
		base := 0
		for _, s := range m.bandPlan().secs {
			if v < s.from+s.n {
				return base + max(v-s.from, 0)/max(s.lay.Per, 1)
			}
			base += s.lay.Cells
		}
		return max(base-1, 0)
	}
	return v / max(m.layout().Per, 1)
}

// slotCell is cell i of the map as drawn: a unit, or a bucket shown as its
// most urgent unit, with how many units it stands for.
func (m *Model) slotCell(i int) (Cell, int, bool) {
	from, to, ok := m.slotSpan(i)
	if !ok {
		return Cell{}, 0, false
	}
	group := m.visible()[from:to]
	return Bucket(group, len(group))[0], len(group), true
}

// slotCells are the map's cells in the cursor's order, each a unit or a
// bucket shown as its most urgent unit, laid out once.
func (m *Model) slotCells() []Cell {
	cells := m.visible()
	if !m.banded() {
		return Bucket(cells, m.layout().Per)
	}
	var out []Cell
	for _, s := range m.bandPlan().secs {
		out = append(out, Bucket(cells[s.from:s.from+s.n], s.lay.Per)...)
	}
	return out
}
