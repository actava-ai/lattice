package gridview

// The filter: a click on a card or a legend item shows only the
// units in its states; a second click on it, a card that stands for every
// state, or esc shows all. It is view state, kept across refreshes and composed with the zoom.

import (
	"slices"
	"strings"
)

// zoomed is the cells in the current zoom, whatever the filter.
func (m *Model) zoomed() []Cell {
	if m.hi > m.lo && m.hi <= len(m.snap.Cells) {
		return m.snap.Cells[m.lo:m.hi]
	}
	return m.snap.Cells
}

// shown says whether the filter lets a cell in state through.
func (m *Model) shown(c Cell) bool {
	if !m.matches(c) {
		return false
	}
	if len(m.filter) == 0 {
		return true
	}
	return slices.Contains(m.filter, c.State) && (m.filterMatch == "" || cellWord(c) == m.filterMatch) &&
		(m.filterIDs == nil || m.filterIDs[c.ID])
}

// cellWord is the word a cell's legend item says: its own or its state's.
func cellWord(c Cell) string {
	if c.Word != "" {
		return c.Word
	}
	return looks[c.State].Word
}

// visible is the cells in the current zoom that the filter lets through.
func (m *Model) visible() []Cell {
	if len(m.filter) == 0 && m.siteQuery == "" {
		return m.zoomed()
	}
	var out []Cell
	for _, c := range m.zoomed() {
		if m.shown(c) {
			out = append(out, c)
		}
	}
	return out
}

// visibleAt is where each visible cell is in the snapshot's Cells, so a
// bucket of them zooms to the right range.
func (m *Model) visibleAt() []int {
	lo, hi := 0, len(m.snap.Cells)
	if m.hi > m.lo && m.hi <= hi {
		lo, hi = m.lo, m.hi
	}
	var out []int
	for i := lo; i < hi; i++ {
		if m.shown(m.snap.Cells[i]) {
			out = append(out, i)
		}
	}
	return out
}

// filterBy shows only states, drawn as key and said as word; the same key
// again shows all. No states, or all of them, shows all.
// match, when set, also asks for the cell's own word (a legend item).
func (m *Model) filterBy(key, word, match string, states []string) {
	if key == m.filterKey || len(states) == 0 || len(states) >= len(Order) {
		m.clearFilter()
		return
	}
	m.filter, m.filterKey, m.filterWord, m.filterMatch, m.filterIDs = states, key, word, match, nil
	m.cursor = 0
	m.unpickNow()
	m.clamp()
}

func (m *Model) clearFilter() {
	m.filter, m.filterKey, m.filterWord, m.filterMatch, m.filterIDs = nil, "", "", "", nil
	if m.zoomFiltered { // a zoom entered under the filter spans too much without it
		m.lo, m.hi, m.zoomFiltered = 0, 0, false
	}
	m.cursor = 0
	m.unpickNow()
	m.clamp()
}

// clickCard filters to the states card i stands for.
func (m *Model) clickCard(i int) {
	if i < len(m.snap.Stats) {
		m.clickStat(m.snap.Stats[i])
	}
}

// clickStat filters to the states of s: a card, or a count of the progress
// lines acting as one.
func (m *Model) clickStat(s Stat) {
	m.lo, m.hi, m.zoomFiltered = 0, 0, false // cards count the whole campaign
	m.filterBy(cardKey(s), strings.ToLower(s.Label), "", s.States)
}

func cardKey(s Stat) string { return "card\x00" + s.Label }

func legendKey(state, word string) string { return "legend\x00" + state + "\x00" + word }

// clickLegend filters to the state of a legend item.
func (m *Model) clickLegend(state, word string) {
	m.filterBy(legendKey(state, word), word, word, []string{state})
}

// escHelp says what esc does in the grid now, in the order it does it.
func (m *Model) escHelp() string {
	switch {
	case len(m.filter) > 0 || m.siteQuery != "":
		return "Esc show all"
	case m.hi > m.lo:
		return "Esc zoom out"
	case m.parent != nil:
		return "Esc all campaigns"
	}
	return ""
}

// filterNote closes the legend while a filter is on: "showing 1 failed,
// click again or Esc for all". A group of the Failed list says its cause
// between dots, since a cause has commas of its own.
func (m *Model) filterNote() string {
	if m.bandFiltered() {
		return m.filterWord + " only · Esc shows all"
	}
	if m.filterIDs != nil {
		return "showing " + Count(len(m.visible())) + " · " + m.filterWord + " · click again or Esc for all"
	}
	return "showing " + Count(len(m.visible())) + " " + m.filterWord + ", click again or Esc for all"
}
