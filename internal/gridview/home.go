package gridview

// The grid's home as a lattice: this session's campaigns are
// the sites of a lattice. A few are element tiles, campaigns on one pool
// joined by a bond (home_sites.go); many fall back to lines, rows, chips
// and dots; the selected one's record sits under the map (home_panel.go).
// An empty session shows an unfilled lattice that teaches (home_empty.go).
// e adds the campaigns from before this session as a second section, and
// / searches the campaigns (home_keys.go). Nothing moves.

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// Site is a campaign as the home draws it: its tile and its record.
type Site struct {
	Name string // its short name; the cell's ID when ""
	Pool string // the pool it runs on; "" is this machine
	// Units is n, the units it plans; the rest count them by state.
	Units, Done, Working, Queued, Failed int
	// Findings is how many open findings it has, -1 when they are not
	// known cheaply (a running campaign keeps them on its hub).
	Findings      int
	Spent, Budget float64
	// Started is its log's first event; Ended, zero while it runs, its
	// log's last change.
	Started, Ended time.Time
	// Running says it has not ended: it runs, or its runner stopped with
	// units left. Its record says live counts and how long so far.
	Running  bool
	Finding  string // its newest flagged finding, else its newest
	Headline string // its report's headline
	Earlier  bool   // it is from before this session: shown under e
}

// Home is what the home says beyond its cells.
type Home struct {
	// Since follows the title ("since 00:18"), the first part a narrow
	// header drops; Facts follow it ("3 campaigns", "n = 99 units",
	// "★ 5", "$71"), the units the next.
	Since string
	Facts []string
	// Earlier is how many campaigns on this machine are from before this
	// session, EarlierShown whether the cells hold them (e), and Last the
	// newest of them in words ("lr-sweep finished yesterday 17:40").
	Earlier      int
	EarlierShown bool
	Last         string
}

// Earliers is a home source that can add the campaigns from before this
// session to its cells (e).
type Earliers interface {
	ShowEarlier(on bool)
}

// label is the name a cell shows: its campaign's short name, a unit's
// number and item, else its ID.
func (c Cell) label() string {
	if c.Site != nil && c.Site.Name != "" {
		return c.Site.Name
	}
	if c.Unit != nil && c.Unit.Item != "" { // a unit of items: its number and item ("020 ledger")
		return ShortID(c.ID, 6) + " " + c.Unit.Item
	}
	return c.ID
}

// homeView draws the home: the header, then the empty lattice, or the
// accounts line, the map, the selected campaign's record, the lists, the
// caption and the legend; the help bar keeps the last row.
func (m *Model) homeView() string {
	var b strings.Builder
	b.WriteString(m.headerFor(m.homeTitle()) + "\n")
	if len(m.snap.Cells) == 0 {
		b.WriteString(m.emptyHome(m.headerRows()))
	} else {
		b.WriteString(m.homeBody(m.headerRows()))
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	lines = lines[:min(len(lines), max(m.h-1, 1))]
	for len(lines) < m.h-1 {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n") + "\n" + m.help(len(lines))
}

// homeBody is the home with campaigns, from row y0.
func (m *Model) homeBody(y0 int) string {
	var b strings.Builder
	row := func() int { return y0 + strings.Count(b.String(), "\n") }
	b.WriteString(m.acctLine(row()))
	b.WriteString("\n")
	plan := m.homePlan()
	b.WriteString(m.homeMap(plan, row()))
	sep := "\n"
	if plan.dense() { // rows of names: a rule holds the record apart
		sep = " " + fg(theme.Surface2).Render(strings.Repeat("─", max(m.w-3, 1))) + "\n"
	}
	b.WriteString(sep)
	for _, l := range m.panelLines(plan) {
		b.WriteString(l + "\n")
	}
	b.WriteString(sep)
	spare := m.h - row() - m.listRows() - 1 - 1 - m.legendRows()
	b.WriteString(m.lists(spare, row(), true))
	b.WriteString(m.caption(plan) + "\n")
	b.WriteString(m.legend(row()) + "\n")
	return b.String()
}

// homeChrome is the rows of the home that are not its map.
func (m *Model) homeChrome() int {
	return m.headerRows() + m.acctRows() + 1 + 2 + m.panelRows() + m.listRows() + 1 + m.legendRows() + 1
}

// homeTitle is the header's title: "This session · since 00:18" and the
// facts, dropping since first, then the units, when the header is
// narrow; the header drops the rest from the end.
func (m *Model) homeTitle() string {
	h := m.snap.Home
	word, _ := m.stateWord(true)
	room := m.w - 3 - lipgloss.Width(word)
	var noUnits []string
	for _, f := range h.Facts {
		if !strings.HasPrefix(f, "n = ") {
			noUnits = append(noUnits, f)
		}
	}
	tries := [][]string{append([]string{m.snap.Title, h.Since}, h.Facts...), append([]string{m.snap.Title}, h.Facts...), append([]string{m.snap.Title}, noUnits...)}
	title := ""
	for _, parts := range tries {
		title = joinNote(parts...)
		if 1+lipgloss.Width(title) <= room {
			break
		}
	}
	return title
}

// caption names what the map shows, dim, in plain words: how many
// campaigns, in what order, and what a bond means when one is drawn.
func (m *Model) caption(p homePlan) string {
	n, earlier := 0, 0
	for _, c := range m.visible() {
		switch {
		case c.Site != nil && c.Site.Earlier:
			earlier++
		case c.Site != nil:
			n++
		}
	}
	what := counted(n, "campaign")
	if m.siteQuery != "" {
		what += " matching \"" + m.siteQuery + "\""
	}
	text := what + ", most urgent first"
	if earlier > 0 { // two sections, each in its own order
		text = Count(n) + " this session, " + Count(earlier) + " earlier"
		if m.siteQuery != "" {
			text += " matching \"" + m.siteQuery + "\""
		}
		text += "; each most urgent first"
	}
	if p.bonded {
		text += "; a bond joins campaigns on one pool"
	}
	return " " + fg(theme.Idle).Render(ansi.Truncate(text, max(m.w-2, 1), "…"))
}

// counted is n of noun in words: "1 campaign", "3 campaigns".
func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return Count(n) + " " + noun + "s"
}

// span is a duration as the record says it: "45s", "12m", "1h21m", "2d3h".
func span(d time.Duration) string {
	d = max(d, 0)
	hours, mins := int(d.Hours()), int(d.Minutes())%60
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", mins)
	case d < 24*time.Hour && mins == 0:
		return fmt.Sprintf("%dh", hours)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%dm", hours, mins)
	case hours%24 == 0:
		return fmt.Sprintf("%dd", hours/24)
	}
	return fmt.Sprintf("%dd%dh", hours/24, hours%24)
}
