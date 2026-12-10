package gridview

// The campaign view as a lattice, top to bottom: the header,
// the summary or progress lines, the report line, the accounts line (not
// under 80 columns: A still opens them), the now strip while it runs,
// the bands, the legend with what a bond means, the selected unit's
// record, the Failed list and the Results table; the help bar keeps the
// last row.

import (
	"fmt"
	"strings"
)

// bandView draws the campaign as bands.
func (m *Model) bandView() string {
	var b strings.Builder
	row := func() int { return strings.Count(b.String(), "\n") }
	b.WriteString(m.header() + "\n")
	b.WriteString(m.stats(row()) + "\n")
	b.WriteString(m.reportView(row()))
	b.WriteString(m.acctLine(row()))
	b.WriteString(m.strip(row()))
	b.WriteString("\n")
	p := m.bandPlan()
	b.WriteString(m.bandMap(p, row()))
	b.WriteString("\n")
	b.WriteString(m.legend(row()) + "\n")
	for _, l := range m.recordLines(p) {
		b.WriteString(l + "\n")
	}
	b.WriteString("\n")
	spare := m.h - row() - m.listRows() - 1
	b.WriteString(m.lists(spare, row(), true))
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	lines = lines[:min(len(lines), max(m.h-1, 1))]
	for len(lines) < m.h-1 {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n") + "\n" + m.help(len(lines))
}

// bandChrome is the rows of the band view that are neither its map, its
// strip nor its lists: the header, the numbers, the report and accounts
// lines, a blank above and below the map, the legend, the record, a blank
// under it and the help bar.
func (m *Model) bandChrome() int {
	return m.headerRows() + m.statRows() + m.reportRows() + m.acctRows() + 3 + m.legendRows() + m.recordRows() + 1
}

// bandMapRows is the rows the bands may take; on a pane too short, the
// lists give way first.
func (m *Model) bandMapRows() int {
	h := m.h - m.bandChrome() - m.stripRows() - m.listRows()
	if h < minMapRows {
		h = max(min(minMapRows, h+m.listRows()), 1)
	}
	return h
}

// bandPlan is the visible cells laid out as bands. The chrome counted the
// legend with the note of a map of single units: a map of buckets, or the
// flat fallback, may need another count of its lines. A map that would
// fall back to one flat band takes the Results table's rows first.
func (m *Model) bandPlan() bandPlan {
	cells, h := m.visible(), m.bandMapRows()
	p := m.bandPlanFor(cells, h)
	if lines, _ := m.legendSet(p.combined()); len(lines) != m.legendRows() {
		h = max(h-len(lines)+m.legendRows(), 1)
		p = m.bandPlanFor(cells, h)
	}
	// The bands are worth the Results' rows but its title and one: the
	// table's page is a Tab away.
	if r := m.findingsRows() - 2; p.flat > 0 && r > 0 {
		q := m.bandPlanFor(cells, h+r)
		if lines, _ := m.legendSet(q.combined()); len(lines) > m.legendRows() { // a bucket's note took a row more
			q = m.bandPlanFor(cells, h+r-len(lines)+m.legendRows())
		}
		if q.flat == 0 {
			return q
		}
	}
	return p
}

// anyBond says a band of the snapshot is bonded to the one above it.
func (m *Model) anyBond() bool {
	for _, b := range m.snap.Bands {
		if b.Bond != "" {
			return true
		}
	}
	return false
}

// bandNotes are the legend's notes for the bands, longest first: what a
// bond means when one is drawn, or where a unit's needs are when the map
// is one flat band.
func (m *Model) bandNotes(lay Layout, zoom string) []string {
	noun := m.noun()
	what, per, short := "", "one cell per "+noun, ""
	switch {
	case lay.flat > 0:
		what = Count(lay.flat) + " layers: a " + noun + "'s needs are in its record"
	case lay.bonds:
		what = "a bond: a group needs the group above"
	}
	if lay.Per > 1 {
		per = fmt.Sprintf("one cell per %d %ss, showing the most urgent; Enter zooms in", lay.Per, noun)
		short = fmt.Sprintf("1 cell = %d %ss", lay.Per, noun)
	} else if what != "" {
		per = ""
	}
	keep := "" // what a narrow legend keeps: the flat map's caption, never a bond's
	if lay.flat > 0 {
		keep = what
	}
	return []string{joinNote(per, what, m.snap.Hint, zoom), joinNote(short, what, m.snap.Hint, zoom), joinNote(short, keep, m.snap.Hint, zoom), joinNote(short, keep, zoom)}
}

// clickBand shows only band i's units; the same click again, or Esc,
// shows all.
func (m *Model) clickBand(i int) {
	if i < 0 || i >= len(m.snap.Bands) {
		return
	}
	b := m.snap.Bands[i]
	key := bandKey(b.Name)
	if m.filterKey == key {
		m.clearFilter()
		return
	}
	ids := map[string]bool{}
	for _, c := range m.snap.Cells[b.From:min(b.From+b.N, len(m.snap.Cells))] {
		ids[c.ID] = true
	}
	m.lo, m.hi, m.zoomFiltered = 0, 0, false
	m.filter, m.filterKey, m.filterWord, m.filterMatch, m.filterIDs = append([]string(nil), Order...), key, b.Name, "", ids
	m.cursor = 0
	m.unpickNow()
	m.clamp()
}

// bandKey is the filter key of a band's header.
func bandKey(name string) string { return "band\x00" + name }

// bandFiltered says the map is filtered to a band.
func (m *Model) bandFiltered() bool { return strings.HasPrefix(m.filterKey, "band\x00") }

// toBand moves the cursor to band i's first unit in view: a click on a
// bond's words goes to the band it needs.
func (m *Model) toBand(i int) {
	if i < 0 || i >= len(m.snap.Bands) {
		return
	}
	b := m.snap.Bands[i]
	for v, idx := range m.visibleAt() {
		if idx >= b.From && idx < b.From+b.N {
			m.cursor, m.moved = m.slotOf(v), true
			m.unpickNow()
			return
		}
	}
}

// bandHelp are the band view's own items of the help bar: Tab to the
// Results page, [ ] when the campaign has a bond, R while there is a
// report.
func (m *Model) bandHelp() []hk {
	keys := []hk{{key: "tab", text: "Tab results"}}
	if m.anyBond() {
		keys = append(keys, hk{key: "[", text: "[ ] needs, needed by", soft: true})
	}
	if m.snap.Report != "" && is[Reporter](m) {
		keys = append(keys, hk{key: "R", text: "R report", soft: true})
	}
	return keys
}
