package gridview

// The header: the title on the left, the state on the right with what
// holds a running campaign back. The title is the campaign's
// name, bold, then where it runs, dim, its clauses parted by commas.
// Narrow, whole clauses of where it runs go first, from the
// end, then the age, then the title's own " · " parts from the end, then
// the title is cut, never below its first part (the campaign's name)
// while the state fits beside it; the state never goes. When the state's
// note does not fit beside that, it takes lines of its own under the
// header, its parts whole.

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/theme"
)

var stateLook = map[string]struct {
	glyph string
	color func() string
}{
	"running":  {"●", func() string { return theme.Working }},
	"finished": {"■", func() string { return theme.Idle }},
	"stopped":  {"■", func() string { return theme.Idle }},
	"budget":   {"●", func() string { return theme.Waiting }},
	// a campaign with units left and no runner
	"runner stopped": {"●", func() string { return theme.Waiting }},
	// The most urgent state of a view of many things, the grid's home or
	// the local agents, as the legend says it (Pulse).
	PulseError:   {"✖", func() string { return theme.Error }},
	PulseWaiting: {"●", func() string { return theme.Waiting }},
	PulseStuck:   {"⧗", func() string { return theme.Stuck }},
	PulseWorking: {"►", func() string { return theme.Working }},
	PulseIdle:    {"○", func() string { return theme.Idle }},
}

// The states Pulse says, in the words of the legend.
const (
	PulseError   = "error"
	PulseWaiting = "waiting"
	PulseStuck   = "stuck"
	PulseWorking = "working"
	PulseIdle    = "idle"
)

// Pulse is the header's state for a view of many things: the most urgent
// of errors, waiting, stuck and working, with how many are in it (a
// Snapshot's State and Count: "✖ 1 error"), else idle with no count.
func Pulse(errors, waiting, stuck, working int) (string, int) {
	for _, s := range []struct {
		state string
		n     int
	}{{PulseError, errors}, {PulseWaiting, waiting}, {PulseStuck, stuck}, {PulseWorking, working}} {
		if s.n > 0 {
			return s.state, s.n
		}
	}
	return PulseIdle, 0
}

// stateWord is the state as the header says it, with its note when
// withNote, and its colour.
func (m *Model) stateWord(withNote bool) (string, string) {
	st := stateLook[m.snap.State]
	if strings.HasPrefix(m.snap.State, "stopped: ") {
		st = stateLook["budget"] // a provider's time limit: units wait for a resume
	}
	if st.color == nil {
		st = stateLook["running"]
	}
	word := m.snap.State
	if m.snap.Count > 0 {
		if word == PulseError && m.snap.Count > 1 {
			word += "s"
		}
		word = Count(m.snap.Count) + " " + word
	}
	if word == "budget" {
		word = "stopped at its budget"
	}
	if withNote && m.snap.StateNote != "" {
		word += " · " + m.snap.StateNote
	}
	color := st.color()
	if m.snap.StateHeld {
		color = theme.Waiting
	}
	return st.glyph + " " + word, color
}

// titleMin is the width of the title's first part ("Campaign c1203"),
// which the header never cuts.
func (m *Model) titleMin() int {
	first, _, _ := strings.Cut(m.snap.Title, " · ")
	return 1 + lipgloss.Width(first)
}

// noteBelow says the state's note goes under the header: beside the
// title's first part it does not fit.
func (m *Model) noteBelow() bool {
	if m.snap.StateNote == "" {
		return false
	}
	word, _ := m.stateWord(true)
	return m.titleMin()+1+lipgloss.Width(word) > m.w-1
}

// noteLines are the note's parts flowed over lines, each part whole (one
// wider than a line, on a screen too narrow for any, wraps at its words).
func (m *Model) noteLines() []string {
	return flow(strings.Split(m.snap.StateNote, segSep), segSep, max(m.w-2, 2), wrapWords)
}

// staleNote is the header's line while the source cannot reach what it
// reads live (Snapshot.Stale): the campaign runs fine, only this view is
// behind, so it takes the Waiting colour. staleShort says it on a pane too
// narrow for staleNote.
const (
	staleNote  = "this view could not reconnect: cells are as last read, r tries again"
	staleShort = "view not reconnected, r tries again"
)

// staleLines are the lines that say the view is stale, nil when it is
// not: staleNote whole when it fits, else staleShort, wrapped at its
// words on a pane too narrow for that. Nothing is cut through a word.
func (m *Model) staleLines() []string {
	if !m.snap.Stale {
		return nil
	}
	room := max(m.w-2, 2)
	if lipgloss.Width(staleNote) <= room {
		return []string{staleNote}
	}
	return wrapWords(staleShort, room)
}

// headerRows is the rows the header takes: 1, its note's own lines and
// the lines that say the view is stale.
func (m *Model) headerRows() int {
	n := 1 + len(m.staleLines())
	if m.noteBelow() {
		n += len(m.noteLines())
	}
	return n
}

// staleAfter is how many refresh periods old a snapshot is before the
// header says its age: a view that refreshes on time does not say so.
const staleAfter = 3

// age closes the header's first line: why the last refresh failed, in the
// Error colour, else how old the snapshot is, only once it is older than
// staleAfter refresh periods. An ended campaign does not change,
// and a stale view says so on a line of its own.
func (m *Model) age() string {
	if m.err != nil {
		return fg(theme.Error).Render("  " + clip(m.err.Error(), 60))
	}
	if m.snap.Taken.IsZero() || m.snap.Summary != "" || m.snap.Stale || m.src == nil {
		return ""
	}
	old := m.clock().Sub(m.snap.Taken)
	if old <= staleAfter*m.src.Every() {
		return ""
	}
	return fg(theme.Idle).Render("  updated " + ago(old))
}

// ago is how old a snapshot is in plain words: "14s ago" under a minute,
// then as the accounts say an age ("3 min ago", "4 h ago", "2 days ago").
func ago(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	}
	return accounts.Ago(d)
}

// whereSep parts the clauses of where a campaign runs.
const whereSep = ", "

// whereText is the first n clauses of where the campaign runs as the
// header draws them after the title, "" for none.
func (m *Model) whereText(n int) string {
	if n <= 0 || m.snap.Where == "" {
		return ""
	}
	return fg(theme.Idle).Render("  " + strings.Join(strings.Split(m.snap.Where, whereSep)[:n], whereSep))
}

// fullTitle is the title and where the campaign runs, as a page's title
// says them.
func (m *Model) fullTitle() string {
	if m.snap.Where == "" {
		return m.snap.Title
	}
	return m.snap.Title + "  " + m.snap.Where
}

// refresh is r: a snapshot now, and, while the view is stale, the source
// tries its connection again for it.
func (m *Model) refresh() tea.Cmd {
	if rc, ok := m.src.(Reconnector); ok && m.snap.Stale {
		rc.Reconnect()
	}
	return m.fetch()
}

func (m *Model) header() string { return m.headerFor(m.snap.Title) }

// headerFor is the header with text as its title: the home's says more
// than its snapshot's Title (homeTitle).
func (m *Model) headerFor(text string) string {
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	parts := strings.Split(text, " · ")
	title := bold.Render(" " + text)
	below := m.noteBelow()
	word, color := m.stateWord(!below)
	right := fg(color).Render(word)
	age := m.age()
	clauses := 0
	if m.snap.Where != "" {
		clauses = strings.Count(m.snap.Where, whereSep) + 1
	}
	over := func() int {
		return lipgloss.Width(title) + lipgloss.Width(m.whereText(clauses)) + 1 + lipgloss.Width(right) + lipgloss.Width(age) - (m.w - 1)
	}
	for clauses > 0 && over() > 0 { // whole clauses, from the end
		clauses--
	}
	if m.err == nil && over() > 0 { // then the age: a view that is behind says so as long as it can
		age = ""
	}
	for len(parts) > 1 && over() > 0 { // then the title's own parts, whole, from the end
		parts = parts[:len(parts)-1]
		title = bold.Render(" " + strings.Join(parts, " · "))
	}
	if o := over(); o > 0 {
		// The name whole, and its "…", while the state fits beside it;
		// the state is never what goes.
		keep := max(lipgloss.Width(title)-o, min(m.titleMin()+1, m.w-2-lipgloss.Width(right)), 2)
		if keep < lipgloss.Width(title) {
			title = ansi.Truncate(title, keep, "…")
		}
	}
	where := m.whereText(clauses)
	gap := max(1, m.w-lipgloss.Width(title)-lipgloss.Width(where)-lipgloss.Width(right)-lipgloss.Width(age)-1)
	out := []string{ansi.Truncate(title+where+strings.Repeat(" ", gap)+right+age, m.w-1, "…")}
	if below {
		for _, l := range m.noteLines() {
			out = append(out, " "+fg(color).Render(l))
		}
	}
	for _, l := range m.staleLines() {
		out = append(out, " "+fg(theme.Waiting).Render(l))
	}
	return strings.Join(out, "\n")
}
