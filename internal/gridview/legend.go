package gridview

// The legend under the map: what each state counts, which a click filters
// by, and a note: a filter's, the bucket hint, the source's hint.
// It is the one place that counts units by state. Narrow, it
// gives up its spacing, its local count and its note's wording, then
// wraps onto more lines: it never leaves a state out, nor the note it
// keeps. In the modes that
// show little or none of a unit's line, the cursor's unit has a line of
// its own under it, the focus line, once the cursor has moved or a unit
// was clicked; its row is kept from the start, so the map never shifts.

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// legendItem is one item of the legend: its text as drawn, and the state
// a click on it filters to ("" for an item that is not clickable); local
// for the count of units on this laptop.
type legendItem struct {
	text, state, word string
	local             bool
}

// legendItems counts the cells of the zoom, filtered or not, so another
// state stays one click away.
func (m *Model) legendItems() []legendItem {
	// Counted by the word a cell shows: its own (Cell.Word) or its state's.
	counts := map[string]map[string]int{}
	var words []string
	for _, c := range m.zoomed() {
		w := cellWord(c)
		if counts[c.State] == nil {
			counts[c.State] = map[string]int{}
		}
		if !slices.Contains(words, w) { // once, though two states share it ("finished")
			words = append(words, w)
		}
		counts[c.State][w]++
	}
	var items []legendItem
	for _, s := range Order {
		lk := lookOf(s)
		for _, w := range words {
			if n := counts[s][w]; n > 0 {
				word := fg(theme.Subtext0)
				if m.filterKey == legendKey(s, w) { // the item that asked for the filter
					word = fg(theme.Select).Bold(true)
				}
				said := w
				if l := legendWords[s]; l != "" && w == lk.Word {
					said = l
				}
				items = append(items, legendItem{text: fg(lk.Color()).Render(lk.Glyph) + " " + word.Render(fmt.Sprintf("%s %s", Count(n), said)), state: s, word: w})
			}
		}
	}
	if n := m.localCount(); n > 0 {
		items = append(items, legendItem{text: fg(theme.Text).Render(LocalMark) + " " + fg(theme.Subtext0).Render(Count(n)+" local"), local: true})
	}
	return items
}

// legendNotes are the ways the legend's note may be said, longest first;
// the last is what it always keeps: a filter's note, the bucket hint, the
// source's hint and the zoom.
func (m *Model) legendNotes(lay Layout) []string {
	if len(m.filter) > 0 {
		return []string{m.filterNote()}
	}
	noun, zoom := m.noun(), ""
	if m.hi > m.lo {
		zoom = fmt.Sprintf("zoomed to %s–%s, Esc zooms out", m.snap.Cells[m.lo].ID, m.snap.Cells[m.hi-1].ID)
	}
	if m.banded() {
		return m.bandNotes(lay, zoom)
	}
	if lay.Per > 1 {
		return []string{
			joinNote(fmt.Sprintf("one cell per %d %ss, showing the most urgent; Enter zooms in", lay.Per, noun), zoom),
			joinNote(fmt.Sprintf("1 cell = %d %ss", lay.Per, noun), zoom),
		}
	}
	if m.snap.Home != nil { // the caption above says what a site is
		return []string{zoom}
	}
	return []string{joinNote("one cell per "+noun, m.snap.Hint, zoom), joinNote(m.snap.Hint, zoom)}
}

// joinNote joins the parts of a note that say something.
func joinNote(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

// legendAt is where a clickable item of the legend is drawn: its line,
// its first column and its width.
type legendAt struct {
	line, x, w  int
	state, word string
}

// legendSet is the legend as drawn for layout lay: its lines, and where
// its clickable items are. On one line when that fits, giving up first
// its spacing, then its local count, then its note's wording; else it
// wraps onto as many lines as it needs, every state on the map whole, its
// note last: the legend is the one place that counts units by
// state, so no state is ever left out.
func (m *Model) legendSet(lay Layout) ([]string, []legendAt) {
	items, notes := m.legendItems(), m.legendNotes(lay)
	states := slices.DeleteFunc(slices.Clone(items), func(it legendItem) bool { return it.local })
	limit := max(m.w-1, 2)
	tries := []struct {
		sep   string
		items []legendItem
		note  string
	}{{"   ", items, notes[0]}, {"  ", items, notes[0]}, {"  ", states, notes[0]}}
	for _, n := range notes[1:] {
		tries = append(tries, tries[len(tries)-1])
		tries[len(tries)-1].note = n
	}
	for _, t := range tries {
		if lines, at := legendWrap(t.items, t.note, t.sep, limit); len(lines) == 1 {
			return lines, at
		}
	}
	last := tries[len(tries)-1]
	return legendWrap(last.items, last.note, last.sep, limit)
}

// legendWrap sets items and then note on lines of limit columns, sep
// between those that share a line, each whole; a note wider than a line
// wraps at its words.
func legendWrap(items []legendItem, note, sep string, limit int) (lines []string, at []legendAt) {
	x := 0 // the width of the last line
	put := func(text string) int {
		w := lipgloss.Width(text)
		if len(lines) > 0 && x+len(sep)+w <= limit {
			lines[len(lines)-1] += sep + text
			x += len(sep) + w
			return x - w
		}
		lines, x = append(lines, " "+text), 1+w
		return 1
	}
	for _, it := range items {
		from := put(it.text)
		if it.state != "" {
			at = append(at, legendAt{line: len(lines) - 1, x: from, w: lipgloss.Width(it.text), state: it.state, word: it.word})
		}
	}
	switch {
	case note == "":
	case 1+lipgloss.Width(note) > limit:
		for _, l := range wrapText(note, limit-1) {
			lines = append(lines, " "+fg(theme.Idle).Render(l))
		}
	default:
		put(fg(theme.Idle).Render(note))
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	return lines, at
}

// legendRows is the rows the legend takes when a cell is a unit, which is
// what the chrome counts before the map is laid out; a map of buckets,
// whose note differs, is fitted again when its legend needs another count
// (fitMap).
func (m *Model) legendRows() int {
	lines, _ := m.legendSet(Layout{Per: 1, bonds: m.banded() && m.anyBond()})
	return len(lines)
}

// legend is the legend under the grid from row y. Its items filter when
// clicked.
func (m *Model) legend(y int) string {
	lines, at := m.legendSet(m.layout())
	for _, a := range at {
		m.zones = append(m.zones, zone{x0: a.x, x1: a.x + a.w, y0: y + a.line, y1: y + a.line + 1, kind: zLegend, key: a.state, word: a.word})
	}
	return strings.Join(lines, "\n")
}

// focused says the map shows little or none of a unit's line (rows of
// names, chips, dots), so the cursor's unit has a line of its own.
func focused(lay Layout) bool {
	return lay.Mode == ModeRow || lay.Mode == ModeChip || lay.Mode == ModeDot
}

// focus is the line of the unit under the cursor, read as a row of line
// mode: its glyph, its name, its state, how long it has run and its whole
// line, so the arrows read through units; on a bucket, what the bucket
// holds. It is "" until the cursor has moved or a unit was clicked: a
// view just opened points at nothing the user chose.
func (m *Model) focus(lay Layout) string {
	cells := m.visible()
	first, to, ok := m.slotSpan(m.cursor)
	if !m.moved || !ok {
		return ""
	}
	c := cells[first]
	lk := lookOf(c.State)
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	line := " " + fg(theme.Select).Render("▸") + " "
	if to-first > 1 {
		group := cells[first:to]
		c = Bucket(group, len(group))[0]
		lk = lookOf(c.State)
		line += fg(lk.Color()).Render(lk.Glyph) + " " + bold.Render(group[0].ID+"–"+group[len(group)-1].ID) +
			fg(theme.Subtext0).Render(fmt.Sprintf("  %d %ss, the most urgent ", len(group), m.noun())) + fg(lk.Color()).Render(lk.Word) +
			fg(theme.Subtext0).Render(", Enter zooms in")
		return ansi.Truncate(line, m.w-1, "…")
	}
	where := ""
	if c.Local {
		where = fg(theme.Text).Render(LocalMark)
	}
	line += fg(lk.Color()).Render(lk.Glyph) + " " + where + bold.Render(c.ID) + "  " + wordAndClock(c)
	if text := strings.Join(strings.Fields(withoutName(c.Line, c.ID)), " "); text != "" {
		line += fg(theme.Subtext0).Render("  " + text)
	}
	return ansi.Truncate(line, m.w-1, "…")
}

// noun is what one cell stands for: "unit" unless the source says.
func (m *Model) noun() string {
	if m.snap.Noun == "" {
		return "unit"
	}
	return m.snap.Noun
}
