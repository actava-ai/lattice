package gridview

// The cards: on a screen of cardsMin columns or more a
// running campaign's numbers are boxes, a label over its figure, as wide
// as the screen allows. A figure is never cut: a row that cannot hold its
// cards whole gives way to the progress lines. A card may carry a warning
// after its figure and a note in its bottom border, the way a tile's
// border carries its work's use (clock.go). A click on a card that stands
// for units filters to them.

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// figure is a card's value with its warning, without colour.
func (s Stat) figure() string { return joinNonEmpty(", ", s.Value, s.Warn) }

// cards are the stat boxes at row y.
func (m *Model) cards(y int) string {
	if len(m.snap.Stats) == 0 {
		return "\n\n\n"
	}
	ws, pad, _ := m.cardWidths()
	var out []string
	x := 1
	for i, s := range m.snap.Stats {
		w := ws[i]
		inner := w - 2 - 2*pad
		color, labelColor := theme.Surface2, theme.Idle
		if m.filterKey == cardKey(s) { // the card that asked for the filter
			color, labelColor = theme.Select, theme.Select
		}
		border := lipgloss.NormalBorder()
		box := lipgloss.NewStyle().Border(border).BorderForeground(lipgloss.Color(color)).Padding(0, pad).Width(w - 2)
		if len(s.States) > 0 {
			m.zones = append(m.zones, zone{x0: x, x1: min(x+w, m.w-1), y0: y, y1: y + 4, kind: zCard, i: i})
		}
		card := box.Render(fg(labelColor).Render(clip(s.Label, inner)) + "\n" + cardFigure(s, inner))
		if note := noteBorder(s.Note, border, color, w-2); note != "" {
			card = card[:strings.LastIndexByte(card, '\n')+1] + note
		}
		out = append(out, card)
		x += w
	}
	lines := strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, out...), "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(" "+l, m.w-1, "")
	}
	return strings.Join(lines, "\n")
}

// cardFigure is a card's figure in inner columns: its value bold, then
// its warning in the Waiting colour.
func cardFigure(s Stat, inner int) string {
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	if s.Warn == "" || lipgloss.Width(s.figure()) > inner {
		return bold.Render(clip(s.figure(), inner))
	}
	return bold.Render(s.Value+", ") + fg(theme.Waiting).Bold(true).Render(s.Warn)
}

// noteBorder is a card's bottom border, inW columns between its corners,
// with note at its right end: "└─────── $1.93 a unit ┘"; "" with no note
// or no room for it.
func noteBorder(note string, b lipgloss.Border, color string, inW int) string {
	n := inW - lipgloss.Width(note) - 2
	if note == "" || n < 1 {
		return ""
	}
	return fg(color).Render(b.BottomLeft+strings.Repeat(b.Bottom, n)) + " " +
		fg(theme.Subtext0).Render(note) + " " + fg(color).Render(b.BottomRight)
}

// levelOut shares slack columns among widths, the narrowest first: the short
// cards grow to one width, and a card that needs more keeps its own.
func levelOut(ws []int, slack int) {
	for slack > 0 {
		low := slices.Min(ws)
		for i := range ws {
			if ws[i] == low && slack > 0 {
				ws[i]++
				slack--
			}
		}
	}
}

// cardWidths is each card's width with its label, its figure and its
// border's note whole, the row's slack shared out (the short cards
// first, so all but one that needs more stay as wide as each other), and
// its padding, which goes before a figure is cut. fit is false when the row cannot
// hold them whole: they are then as wide as each other, cut.
func (m *Model) cardWidths() (ws []int, pad int, fit bool) {
	n := len(m.snap.Stats)
	if n == 0 {
		return nil, 1, true
	}
	room := m.w - 2
	for _, pad := range []int{1, 0} {
		need, sum, most := make([]int, n), 0, 0
		for i, s := range m.snap.Stats {
			need[i] = max(lipgloss.Width(s.Label), lipgloss.Width(s.figure())) + 2 + 2*pad
			if s.Note != "" {
				need[i] = max(need[i], lipgloss.Width(s.Note)+5) // its corners, a dash and a space each side
			}
			sum, most = sum+need[i], max(most, need[i])
		}
		if sum > room {
			continue
		}
		if even := room / n; most <= even { // as wide as each other, as before
			return slices.Repeat([]int{even}, n), pad, true
		}
		levelOut(need, room-sum)
		return need, pad, true
	}
	return slices.Repeat([]int{max(12, room/n)}, n), 1, false
}
