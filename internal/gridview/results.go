package gridview

// The Results table: a campaign's findings
// a line a unit, under the map and on the page Tab opens, in columns:
// ★, the unit, n, at and the finding that stands for the unit, flagged
// first, then newest. n is the unit's findings, withdrawn ones too, in
// place of the "+N" after its name, which only the Failed list keeps (the
// other units that failed for the same cause). Unfolded with Enter, a
// unit's other findings follow under it, a withdrawn one dim and led by
// its status. Under 80 columns the table drops n and at.

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// results says the findings are the Results table: a campaign drawn as
// bands, a line a unit (not while f or / list single findings).
func (m *Model) results() bool { return m.banded() && m.grouped() }

// resultsWide says the table has its n and at columns.
func (m *Model) resultsWide() bool { return m.w >= 80 }

// resultsTitle heads the table under the map.
func (m *Model) resultsTitle() string {
	if len(m.snap.Recent) == 0 {
		return "Results · no findings yet"
	}
	all, withdrawn, _ := tally(m.snap.Recent)
	if !m.resultsWide() {
		return "Results · " + counted(all, "finding") + " · ★ first"
	}
	units := map[string]bool{}
	for _, it := range m.snap.Recent {
		units[it.Unit] = true
	}
	title := "Results · " + counted(all, "finding") + " from " + counted(len(units), m.noun())
	if withdrawn > 0 {
		title += ", " + Count(withdrawn) + " withdrawn"
	}
	return title + " · ★ first, then newest"
}

// resultsUnitW is the width the table pads unit names to.
func resultsUnitW(items []Item) int {
	w := 8
	for _, it := range items {
		w = max(w, ansi.StringWidth(it.Unit))
	}
	return min(w, maxRowName)
}

// resultsHead is the table's column header.
func (m *Model) resultsHead(unitW int) string {
	return "   " + fg(theme.Idle).Render(padRight(m.noun(), unitW)+"   n   at     finding")
}

// resultsTable draws the table under the map from row y: its title, the
// column header when wide, and rows lines of it; past them, on a narrow
// pane, its last line says how many more units Tab reads.
func (m *Model) resultsTable(items []Item, rows, y int) string {
	var b strings.Builder
	line := func(s string) { b.WriteString(ansi.Truncate(s, max(m.w-1, 1), "…") + "\n") }
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	title := " " + bold.Render(m.resultsTitle())
	if x := lipgloss.Width(title) + 3; len(items) > 0 && x+lipgloss.Width(tabResults) <= m.w-1 {
		gap := max(m.w-1-lipgloss.Width(title)-lipgloss.Width(tabResults), 3)
		m.zones = append(m.zones, zone{x0: lipgloss.Width(title) + gap, x1: lipgloss.Width(title) + gap + lipgloss.Width(tabResults), y0: y, y1: y + 1, kind: zKey, key: "tab"})
		title += strings.Repeat(" ", gap) + fg(theme.Idle).Render(tabResults)
	}
	line(title)
	unitW := resultsUnitW(items)
	if len(items) == 0 || rows <= 0 {
		return b.String()
	}
	if m.resultsWide() {
		line(m.resultsHead(unitW))
	}
	m.listTop = max(0, min(m.listTop, len(items)-rows))
	last := min(len(items), m.listTop+rows)
	more := !m.resultsWide() && last < len(items)
	if more {
		last--
	}
	for i := m.listTop; i < last; i++ {
		row := y + strings.Count(b.String(), "\n")
		m.zones = append(m.zones, zone{x0: 0, x1: m.w, y0: row, y1: row + 1, kind: zFinding, i: i})
		line(m.resultLine(items[i], unitW, m.picked == pickID("f", items[i])))
	}
	if more {
		units := 0
		for _, it := range items[last:] {
			if !it.member {
				units++
			}
		}
		noun := m.noun()
		if units != 1 {
			noun += "s"
		}
		line("   " + fg(theme.Idle).Render(fmt.Sprintf("…%s more %s, Tab reads all %s", Count(units), noun, Count(len(m.snap.Recent)))))
	}
	return b.String()
}

// tabResults follows the table's title: the key that opens the page.
const tabResults = "Tab results"

// resultLine is one row of the table: ★ for a flagged finding, the unit
// and its findings' count, when, and the finding; a member row (a unit's
// other finding, unfolded) has └ for its unit. A withdrawn finding is dim
// and led by its status word.
func (m *Model) resultLine(it Item, unitW int, sel bool) string {
	mark := " "
	if it.State == Found && it.Status == "" {
		mark = fg(looks[Found].Color()).Render(looks[Found].Glyph)
	}
	unitSt := fg(theme.Text)
	if sel {
		unitSt = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Base)).Background(lipgloss.Color(theme.Select))
	}
	unit, n := padRight(clip(it.Unit, unitW), unitW), fmt.Sprintf("%3d", it.more+1)
	if it.member {
		unit, n = padRight(" └", unitW), "   "
	}
	text, color := it.headline(withoutName(it.Text, it.Unit)), theme.Text
	if it.Status != "" {
		text, color = it.Status+": "+text, theme.Gone
	}
	head := " " + mark + " " + unitSt.Render(unit) + " "
	if m.resultsWide() {
		at := ""
		if !it.At.IsZero() {
			at = it.At.Local().Format("15:04")
		}
		head += fg(theme.Subtext0).Render(n+"   "+padRight(at, 5)) + "  "
	}
	return ansi.Truncate(head+fg(color).Render(clip(text, max(2, m.w-lipgloss.Width(head)-1))), max(m.w-1, 1), "…")
}
