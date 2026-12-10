package gridview

// The report line above the map: ▤ and the
// report's title, and R that reads it in full; with no report, why there
// is none. The final layer's tiles carry the answer, so the report is one
// line, not a block of its opening text.

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// reportKey follows the report's title at the line's right end.
const reportKey = "R report"

// reportRows is the rows the report line takes above the map.
func (m *Model) reportRows() int {
	if m.snap.Report == "" && m.snap.NoReport == "" {
		return 0
	}
	return 1
}

// reportView draws the report line at row y, ended by a newline.
func (m *Model) reportView(y int) string {
	glyph := fg(theme.Select).Render("▤") + " "
	switch {
	case m.snap.Report != "":
		room := max(m.w-6-lipgloss.Width(reportKey), 4)
		title := clip(m.snap.Report, room)
		line := " " + glyph + fg(theme.Text).Render(title)
		x := m.w - 2 - lipgloss.Width(reportKey)
		line += strings.Repeat(" ", max(x-lipgloss.Width(line), 2))
		m.zones = append(m.zones, zone{x0: lipgloss.Width(line), x1: lipgloss.Width(line) + lipgloss.Width(reportKey), y0: y, y1: y + 1, kind: zKey, key: "R"})
		return ansi.Truncate(line+fg(theme.Idle).Render(reportKey), m.w-1, "…") + "\n"
	case m.snap.NoReport != "":
		return ansi.Truncate(" "+glyph+fg(theme.Subtext0).Render(m.snap.NoReport), m.w-1, "…") + "\n"
	}
	return ""
}
