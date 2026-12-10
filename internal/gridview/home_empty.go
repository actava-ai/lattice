package gridview

// The empty home: an unfilled lattice, faint, as structure and
// not status, beside a few sentences on what a campaign is and three asks
// to start one: one from science, one from analysis, one from
// engineering. When earlier campaigns are on this machine, the asks give
// way to a line about them and e. Under sitePane columns the lattice goes
// and the words stay. Nothing on it is a zone: the cursor never lands
// there and a click on it does nothing.

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// homeAsks are the example asks of an empty home.
var homeAsks = []string{
	`"Screen the 200 candidates in ~/assay against the notes"`,
	`"Score the S&P 500 on their latest 10-K and rank them"`,
	`"Upgrade the 40 repos in ~/src to Go 1.26"`,
}

// The empty lattice's place: emptyIndent columns in, emptyGap between it
// and the words, which want emptyText columns.
const (
	emptyIndent = 5
	emptyGap    = 6
	emptyText   = 46
	// emptyWant is the columns the words want: the asks whole.
	emptyWant = 60
	// The empty lattice's size at most: wider or taller says no more.
	emptyMaxCols, emptyMaxRows = 16, 10
	// emptyMaxText is the widest the words get: a line longer reads badly.
	emptyMaxText = 56
)

// emptyCaption says what the empty lattice is.
const emptyCaption = "An empty lattice: each site will hold one unit."

// emptyLegend is the states a unit's site takes, in the legend's glyphs
// and words.
var emptyLegend = []string{Working, Waiting, Failed, Done, Recovered, Queued}

// emptyHome is the home of a session with no campaigns, from row y.
func (m *Model) emptyHome(y int) string {
	cols, rows := m.emptyLattice()
	textX := 1
	if cols > 0 {
		textX = emptyIndent + 4*cols - 3 + emptyGap
	}
	room := max(m.w-1-textX, 10)
	words := m.emptyWords(min(room, emptyMaxText), room, cols > 0)
	var left, under []string
	if cols > 0 {
		left = latticeLines(cols, rows)
		// The caption may take two columns of the gap; a lattice too
		// narrow for it in two lines has it under the words instead.
		caption := wrapWords(emptyCaption, 4*cols-1)
		if len(caption) > 2 {
			caption = wrapWords(emptyCaption, max(m.w-1-emptyIndent, 10))
		}
		for i, l := range caption {
			caption[i] = fg(theme.Idle).Render(l)
		}
		if len(caption) > 2 || len(words) > len(left)+1+len(caption) {
			under = caption
		} else {
			left = append(append(left, ""), caption...)
		}
	}
	lines := []string{""}
	for i := range max(len(left), len(words)) {
		l, r := "", ""
		if i < len(left) {
			l = strings.Repeat(" ", emptyIndent) + left[i]
		}
		if i < len(words) {
			r = words[i]
		}
		if r != "" {
			l = padRight(l, textX) + r
		}
		lines = append(lines, strings.TrimRight(l, " "))
	}
	if len(under) > 0 {
		lines = append(lines, "")
		for _, l := range under {
			lines = append(lines, strings.Repeat(" ", emptyIndent)+l)
		}
	}
	lines = append(lines, "")
	indent := strings.Repeat(" ", min(textX, emptyIndent))
	if cols == 0 {
		indent = " "
	}
	for _, l := range m.emptyLegendLines(max(m.w-1-len(indent), 10)) {
		lines = append(lines, indent+l)
	}
	// The block sits a third of the way down what the pane leaves: a tall
	// pane is not all blank below it.
	if top := (m.h - y - 1 - len(lines) - 2*m.acctRows()) / 3; top > 0 {
		lines = append(make([]string, top), lines...)
	}
	out := strings.Join(lines, "\n") + "\n"
	if acct := m.acctLine(y + len(lines) + 1); acct != "" {
		out += "\n" + acct
	}
	return out
}

// emptyLattice is the empty lattice's size, in sites across and down: the
// words keep emptyWant columns (down to emptyText on a narrower pane),
// the lattice as many columns as the rest holds, up to emptyMaxCols, and
// as many rows as the pane's height, up to emptyMaxRows; none under 3x2,
// under sitePane columns, or on a pane too short.
func (m *Model) emptyLattice() (cols, rows int) {
	if m.w < sitePane {
		return 0, 0
	}
	for text := emptyWant; text >= emptyText; text-- {
		if cols = min((m.w-1-text-emptyGap-emptyIndent+3)/4, emptyMaxCols); cols >= 3 {
			break
		}
	}
	free := m.h - m.headerRows() - 1 - 3 - 3 - 2 - 2*m.acctRows()
	rows = min((free+1)/2, emptyMaxRows)
	if cols < 3 || rows < 2 {
		return 0, 0
	}
	return cols, rows
}

// latticeLines draws the empty lattice, cols sites by rows, faint.
func latticeLines(cols, rows int) []string {
	faint := fg(theme.Overlay0)
	site := faint.Render(strings.Repeat("∘───", cols-1) + "∘")
	link := faint.Render(strings.Repeat("│   ", cols-1) + "│")
	var out []string
	for r := range rows {
		if r > 0 {
			out = append(out, link)
		}
		out = append(out, site)
	}
	return out
}

// emptyWords are the words beside the lattice, wrapped to w, the asks to
// room: what a campaign is and how to start one, or, with earlier
// campaigns on this machine, where they are.
func (m *Model) emptyWords(w, room int, lattice bool) []string {
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	text := fg(theme.Text)
	var out []string
	add := func(s string) {
		for _, l := range wrapWords(s, w) {
			out = append(out, text.Render(l))
		}
	}
	if h := m.snap.Home; h != nil && h.Earlier > 0 {
		out = append(out, bold.Render("No campaigns this session."))
		add("Ask Claude on the left to start one.")
		out = append(out, "")
		earlier := "Earlier: " + counted(h.Earlier, "campaign")
		if h.Last != "" {
			earlier += ", the last " + h.Last
		}
		add(earlier + " · e show them")
		return out
	}
	out = append(out, bold.Render("No campaigns yet."))
	add("A campaign splits one goal into units and gives each unit its own agent, on this machine or in sandboxes.")
	if lattice {
		add("Every unit fills one site of the lattice.")
	}
	out = append(out, "")
	add("Ask Claude on the left, for example:")
	for _, ask := range homeAsks {
		for i, l := range wrapWords(ask, max(room-3, 10)) {
			lead := "   "
			if i == 0 {
				lead = "  "
			}
			out = append(out, fg(theme.Subtext0).Render(lead+l))
		}
	}
	return out
}

// emptyLegendLines are the glyphs a unit's site takes, with their words,
// on as many lines of w as they need.
func (m *Model) emptyLegendLines(w int) []string {
	var out []string
	line := ""
	for _, s := range emptyLegend {
		lk := lookOf(s)
		item := fg(lk.Color()).Render(lk.Glyph) + " " + fg(theme.Subtext0).Render(lk.Word)
		switch {
		case line == "":
			line = item
		case lipgloss.Width(line)+2+lipgloss.Width(item) <= w:
			line += "  " + item
		default:
			out, line = append(out, line), item
		}
	}
	return append(out, line)
}
