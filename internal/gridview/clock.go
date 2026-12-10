package gridview

// What a running unit's cell says beside its state: how long its attempt
// has run, against the time it is given when it has a limit
// ("41m of 2h"), and what runs under its agent, in a boxed tile's bottom border
// ("3 processes, 340% CPU, GPU 92%"). Both give way before a
// unit's name is cut.

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// clockGap parts a state's word from the time after it.
const clockGap = "  "

// lineClockText is the least of a unit's latest line that a line per unit
// keeps before its time gives up "of 2h".
const lineClockText = 16

// clock is how long the cell's unit has run as its tile and line say it:
// "41m of 2h", "41m" with no limit or when short, "" when it is not
// running.
func (c Cell) clock(short bool) string {
	if c.Ran == "" || c.Limit == "" || short {
		return c.Ran
	}
	return c.Ran + " of " + c.Limit
}

// clockColor is the secondary text colour, and the Waiting colour for a
// unit past its limit.
func (c Cell) clockColor() string {
	if c.Over {
		return theme.Waiting
	}
	return theme.Subtext0
}

// wordAndClock is the cell's state word and, for a running unit, the time
// after it, as a line says them.
func wordAndClock(c Cell) string {
	word := fg(lookOf(c.State).Color()).Render(cellWord(c))
	if t := c.clock(false); t != "" {
		word += clockGap + fg(c.clockColor()).Render(t)
	}
	return word
}

// headRight is what a tile's head says right of its name in free columns:
// the state's word, then how long the unit has run ("working  41m of 2h").
// Too narrow, "of 2h" goes first, then the word (the glyph says it), then
// the time; the name is cut only after them. Past its limit the time
// stands in place of the word, in the Waiting colour.
func headRight(c Cell, free int) string {
	word := fg(lookOf(c.State).Color()).Render(cellWord(c))
	tries := []string{word}
	if c.Ran != "" {
		full, short := fg(c.clockColor()).Render(c.clock(false)), fg(c.clockColor()).Render(c.clock(true))
		tries = []string{word + clockGap + full, word + clockGap + short, short}
		if c.Over {
			tries = []string{full, short}
		}
	}
	for _, t := range tries {
		if lipgloss.Width(t) <= free {
			return t
		}
	}
	return ""
}

// useBorder is a boxed tile's bottom border, inW columns between its
// corners, with what runs under the unit's agent at its right end:
// "╰───── 3 processes, 340% CPU, GPU 92% ╯", so the agent's screen keeps
// every row. Too narrow for it all, the process count goes first, then
// the CPU, the GPU last; "" when there is nothing to say or no room.
func useBorder(c Cell, b lipgloss.Border, color string, inW int) string {
	use := strings.TrimLeft(c.Use, ", ") // a use whose first part is empty (no process name) has no leading comma
	for text, more := use, use != ""; more; _, text, more = strings.Cut(text, ", ") {
		if n := inW - lipgloss.Width(text) - 2; n >= 1 {
			return fg(color).Render(b.BottomLeft+strings.Repeat(b.Bottom, n)) + " " +
				fg(theme.Subtext0).Render(text) + " " + fg(color).Render(b.BottomRight)
		}
	}
	return ""
}

// lineClocks is the width of the time column of a line per unit, 0 when no
// unit runs, and whether the times are said short: with them whole, less
// than lineClockText columns would be left for a unit's latest line.
func (m *Model) lineClocks(cells []Cell, taken int) (w int, short bool) {
	width := func(short bool) int {
		w := 0
		for _, c := range cells {
			w = max(w, lipgloss.Width(c.clock(short)))
		}
		return w
	}
	if w = width(false); w > 0 && m.w-1-taken-len(clockGap)-w-2 < lineClockText {
		return width(true), true
	}
	return w, false
}
