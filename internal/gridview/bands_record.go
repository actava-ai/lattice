package gridview

// The selected unit's record, under the map as the home's is
// under its: a lab notebook's line for the unit. Its name, state, attempt
// of attempts, time, spend, what it needs and how that went, its
// findings; then why it failed, else its line when the map's mode does not
// show it, else the files it wrote. Under 80 columns it is one line.

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// recordRows is the rows the record takes: one under 80 columns, else two.
func (m *Model) recordRows() int {
	if m.w < 80 {
		return 1
	}
	return 2
}

// recordLines are the record's lines, recordRows of them.
func (m *Model) recordLines(p bandPlan) []string {
	out := make([]string, m.recordRows())
	head := " " + fg(theme.Select).Render("▸") + " "
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	dim := fg(theme.Subtext0)
	c, n, ok := m.slotCell(m.cursor)
	switch {
	case !ok:
	case n > 1:
		from, to, _ := m.slotSpan(m.cursor)
		cells := m.visible()
		lk := lookOf(c.State)
		out[0] = head + bold.Render(cells[from].ID+"–"+cells[to-1].ID) + dim.Render(fmt.Sprintf("  %d %ss, the most urgent ", n, m.noun())) +
			fg(lk.Color()).Render(lk.Word) + dim.Render(", Enter zooms in")
	default:
		name := c.ID
		if c.Unit != nil && c.Unit.Item != "" {
			name += " " + c.Unit.Item
		}
		out[0] = head + bold.Render(name) + "  " + m.recordFacts(c, p.flat > 0)
		if len(out) > 1 {
			out[1] = "   " + dim.Render(m.recordMore(c, p))
		}
	}
	for i, l := range out {
		out[i] = ansi.Truncate(l, max(m.w-1, 1), "…")
	}
	return out
}

// recordFacts is the record's first line after the name: the state's
// glyph and word, then its facts parted by dots; narrow, fewer of them,
// but its needs while the map is flat: the legend says they are here.
func (m *Model) recordFacts(c Cell, flat bool) string {
	lk := lookOf(c.State)
	narrow := m.w < 80
	facts := []string{}
	if u := c.Unit; u != nil {
		if u.Attempt > 0 {
			k := fmt.Sprintf("attempt %d of %d", u.Attempt, max(u.Attempts, u.Attempt))
			if narrow {
				k = fmt.Sprintf("attempt %d/%d", u.Attempt, max(u.Attempts, u.Attempt))
			}
			facts = append(facts, k)
		}
		switch {
		case c.Ran != "":
			facts = append(facts, c.clock(narrow))
		case u.Ran > 0:
			facts = append(facts, "Δt "+tileSpan(u.Ran))
		}
		switch {
		case u.Spent > 0 && c.Ran != "":
			facts = append(facts, Money(u.Spent)+" so far")
		case u.Spent > 0:
			facts = append(facts, Money(u.Spent))
		}
		switch {
		case u.NeedsText == "":
		case narrow && flat: // first, so the narrow line never cuts it
			facts = append([]string{u.NeedsText}, facts...)
		case !narrow:
			facts = append(facts, u.NeedsText)
		}
		facts = append(facts, "★ "+Count(u.Findings))
	}
	word := fg(lk.Color()).Render(lk.Glyph) + " " + fg(theme.Subtext0).Render(cellWord(c))
	if len(facts) == 0 {
		return word
	}
	return word + fg(theme.Subtext0).Render(" · "+strings.Join(facts, " · "))
}

// recordMore is the record's second line: why the unit failed, with the
// line of the Failed list that holds it; else its line when the map does
// not show it; else what it wrote; else what it waits for.
func (m *Model) recordMore(c Cell, p bandPlan) string {
	text := oneLine(withoutName(c.Line, c.ID))
	shown := p.mode == ModeTile || p.mode == ModeLine
	switch {
	case c.State == Failed:
		return text + m.causeNote(c.ID)
	case !shown && text != "":
		if c.State == Found {
			return "★ " + text
		}
		return text
	case c.Unit != nil && c.Unit.Wrote != "":
		return "wrote " + c.Unit.Wrote + " · Enter reads them"
	case c.Unit != nil && c.Unit.NeedsText != "" && m.w < 80:
		return c.Unit.NeedsText
	}
	return ""
}

// causeNote is where a failed unit is on the Failed list: "(same cause as
// 9 others, Failed 1)"; "" when it is not there.
func (m *Model) causeNote(id string) string {
	at := m.alertAt
	if at == nil {
		at = m.alertLines(0)
	}
	keys := m.alertKeys(at)
	for i, it := range m.snap.Alerts {
		if it.Unit != id && !slices.Contains(it.Units, id) {
			continue
		}
		where := m.alertsTitle()
		if k := slices.Index(keys, i); k >= 0 {
			where += fmt.Sprintf(" %d", k+1)
		}
		if others := len(it.Units) - 1; others > 0 {
			return fmt.Sprintf(" (same cause as %s, %s)", counted(others, "other"), where)
		}
		return " (" + where + ")"
	}
	return ""
}
