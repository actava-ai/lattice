package gridview

// The progress lines: while a campaign runs, under
// cardsMin columns its cards give way to a bar of what is done, running
// and queued, and three facts: how far (the units done of those planned,
// and those running, which a click filters by as the cards do),
// how much (the money spent of the budget) and when (the time it should
// end). With room they are one line; narrower, the money and the end time
// take a second line. Nothing is cut and no count wraps. Units by state
// are counted in one place only, the legend.

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// cardsMin is the narrowest screen that shows a running campaign's cards
// in place of its progress lines.
const cardsMin = 160

// Bar widths: the narrowest the bar is drawn beside the counts, the
// widest, and the narrowest it is drawn at all.
const barMin, barMax, barLeast = 10, 40, 4

// factGap parts the three facts of the progress line.
const factGap = "   "

// Progress is a running campaign in the numbers of its progress lines.
type Progress struct {
	// The bar: units done, failed, skipped, running and queued (pending,
	// retrying ones too) of Planned.
	Planned, Done, Failed, Skipped, Running, Queued int
	// Finished and Active are the cards that "37 of 47 done" and
	// "5 running" act as: a click on one filters as that card does. Their
	// Values are not drawn.
	Finished, Active Stat
	// Spend is the money: "$71.30 of $150", or "$71.30 spent" with no
	// budget. Heading follows it in the Waiting colour only when the
	// campaign heads past its budget: "heading for $163".
	Spend, Heading string
	// Ends is when it should end, "about 16:20"; "" while there is no
	// pace, or nothing starts new units.
	Ends string
}

// stat is the i-th clickable count: Finished, then Active.
func (p *Progress) stat(i int) (Stat, bool) {
	switch i {
	case 0:
		return p.Finished, true
	case 1:
		return p.Active, true
	}
	return Stat{}, false
}

// counts are the two counts after the bar, "37 of 47 done" and
// "5 running".
func (p *Progress) counts() (done, running string) {
	return Count(p.Done) + " of " + Count(p.Planned) + " done", Count(p.Running) + " running"
}

// facts are the money and the end time as the lines say them, without
// colour: "$71.30 of $150, heading for $163" and "ends about 16:20".
func (p *Progress) facts() []string {
	var out []string
	if money := joinNonEmpty(", ", p.Spend, p.Heading); money != "" {
		out = append(out, money)
	}
	if p.Ends != "" {
		out = append(out, "ends "+p.Ends)
	}
	return out
}

// joinNonEmpty joins the parts that say something with sep.
func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

// segSep parts the parts of the state's note in the header, and the
// phrases of an ended campaign's summary.
const segSep = " · "

// showProgress says the progress lines stand in place of the cards.
func (m *Model) showProgress() bool {
	if m.snap.Progress == nil || m.snap.Summary != "" {
		return false
	}
	_, _, fit := m.cardWidths()
	return m.w < cardsMin || !fit
}

// progressForm is how the progress lines are set at a width: the bar's
// cells (0 for none), whether the facts follow the counts on the bar's
// line, and else the lines under it.
type progressForm struct {
	bar   int
	one   bool
	under []string
}

// progressForm picks the one-line form when the bar at barMin cells, the
// counts and every fact fit; else the counts keep the bar's line, and the
// facts go under it, on one line when they fit and a line each when not.
func (m *Model) progressForm() progressForm {
	p := m.snap.Progress
	room := max(m.w-2, 1)
	done, running := p.counts()
	cw := lipgloss.Width(done + ", " + running)
	facts := p.facts()
	fw := 0
	for _, f := range facts {
		fw += len(factGap) + lipgloss.Width(f)
	}
	bar := func(rest int) int { // the bar's cells beside rest columns of text
		if p.Planned <= 0 {
			return 0
		}
		if w := min(barMax, room-2-rest); w >= barLeast {
			return w
		}
		return 0
	}
	if barMin+2+cw+fw <= room {
		return progressForm{bar: bar(cw + fw), one: true}
	}
	f := progressForm{bar: bar(cw)}
	switch joined := strings.Join(facts, ", "); {
	case len(facts) == 0:
	case lipgloss.Width(joined) <= room:
		f.under = []string{joined}
	default:
		f.under = facts
	}
	return f
}

// progressRows is how many rows the progress lines take.
func (m *Model) progressRows() int { return 1 + len(m.progressForm().under) }

// progress draws the progress lines at row y, and where their counts are.
func (m *Model) progress(y int) string {
	f, p := m.progressForm(), m.snap.Progress
	bar := progressBar(p, f.bar)
	if bar != "" {
		bar += "  "
	}
	x := 1 + lipgloss.Width(bar) // no bar (nothing planned, or no room): the counts start the line
	var first strings.Builder
	first.WriteString(" " + bar + m.drawCounts(x, y))
	if f.one {
		for _, fact := range p.facts() {
			first.WriteString(factGap + m.drawFact(fact))
		}
	}
	lines := []string{first.String()}
	for _, l := range f.under {
		lines = append(lines, " "+m.drawFact(l))
	}
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.w-1, "…") // a screen too narrow for a count
	}
	return strings.Join(lines, "\n")
}

// drawCounts draws "37 of 47 done, 5 running" from column x on row y and
// keeps the zones of its two counts.
func (m *Model) drawCounts(x, y int) string {
	p := m.snap.Progress
	done, running := p.counts()
	var b strings.Builder
	for i, text := range []string{done, running} {
		if i > 0 {
			b.WriteString(fg(theme.Subtext0).Render(", "))
			x += 2
		}
		st := fg(theme.Subtext0)
		if c, _ := p.stat(i); m.filterKey == cardKey(c) { // the count that asked for the filter
			st = fg(theme.Select).Bold(true)
		}
		w := lipgloss.Width(text)
		m.zones = append(m.zones, zone{x0: x, x1: x + w, y0: y, y1: y + 1, kind: zCount, i: i})
		b.WriteString(st.Render(text))
		x += w
	}
	return b.String()
}

// drawFact draws a fact of the progress lines; where the campaign heads
// past its budget is in the Waiting colour.
func (m *Model) drawFact(fact string) string {
	h := m.snap.Progress.Heading
	before, after, found := strings.Cut(fact, h)
	if h == "" || !found {
		return fg(theme.Subtext0).Render(fact)
	}
	return fg(theme.Subtext0).Render(before) + fg(theme.Waiting).Render(h) + fg(theme.Subtext0).Render(after)
}

// progressBar is w cells of done (█), failed (▓), skipped (–), running
// (▒) and queued (░), each in its state's colour; the glyphs differ so
// colour is never the only signal. A part with any
// units has a cell at least, taken from the largest: one failed unit of
// 500 must not vanish.
func progressBar(p *Progress, w int) string {
	if p.Planned <= 0 || w <= 0 {
		return ""
	}
	shades := []struct {
		n     int
		glyph string
		color string
	}{
		{p.Done, "█", looks[Done].Color()},
		{p.Failed, "▓", looks[Failed].Color()},
		{p.Skipped, looks[Skipped].Glyph, looks[Skipped].Color()},
		{p.Running, "▒", looks[Working].Color()},
		{p.Queued, "░", looks[Queued].Color()},
	}
	cells := make([]int, len(shades))
	cum, at := 0, 0
	for i, s := range shades {
		cum += s.n
		end := max(at, min(w, (cum*w*2+p.Planned)/(p.Planned*2))) // rounded
		cells[i], at = end-at, end
	}
	for i, s := range shades {
		if big := largest(cells); s.n > 0 && cells[i] == 0 && cells[big] > 1 {
			cells[big]--
			cells[i] = 1
		}
	}
	var b strings.Builder
	for i, s := range shades {
		if cells[i] > 0 {
			b.WriteString(fg(s.color).Render(strings.Repeat(s.glyph, cells[i])))
		}
	}
	return b.String()
}

// largest is the index of the largest of ns, the first of equals.
func largest(ns []int) int {
	at := 0
	for i, n := range ns {
		if n > ns[at] {
			at = i
		}
	}
	return at
}

// tally counts findings as every view does: all of them,
// those withdrawn, and the open ones flagged ★.
func tally(items []Item) (all, withdrawn, flagged int) {
	for _, it := range items {
		all++
		switch {
		case it.Status != "":
			withdrawn++
		case it.State == Found:
			flagged++
		}
	}
	return all, withdrawn, flagged
}

// findingsWord is "118 findings (6 withdrawn)".
func findingsWord(items []Item) string {
	all, withdrawn, _ := tally(items)
	s := Count(all) + " findings"
	if all == 1 {
		s = "1 finding"
	}
	if withdrawn > 0 {
		s += fmt.Sprintf(" (%s withdrawn)", Count(withdrawn))
	}
	return s
}

// FindingsCount is the findings in one phrase, as an ended campaign's
// summary says them: "118 findings (6 withdrawn) · 4 ★"; "" for none. The
// list's title says the same numbers (findingsHead).
func FindingsCount(items []Item) string {
	all, _, flagged := tally(items)
	if all == 0 {
		return ""
	}
	s := findingsWord(items)
	if flagged > 0 {
		s += segSep + Count(flagged) + " " + looks[Found].Glyph
	}
	return s
}

// findingsHead is the findings as their list's title says them:
// "118 findings (6 withdrawn), 4 flagged ★"; "" for none.
func findingsHead(items []Item) string {
	all, _, flagged := tally(items)
	if all == 0 {
		return ""
	}
	s := findingsWord(items)
	if flagged > 0 {
		s += ", " + Count(flagged) + " flagged " + looks[Found].Glyph
	}
	return s
}
