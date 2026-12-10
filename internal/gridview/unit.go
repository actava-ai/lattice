package gridview

// The unit view: one unit opened over the whole view, drawn as the reader
// draws the report. Its state and attempts, its findings, its summary,
// then its whole step log and, after a peek, its screen. While its agent
// runs the view refreshes and follows the end, unless the user has
// scrolled up; scrolling back to the end follows again.

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// unitLines is the open unit wrapped to the screen.
func (m *Model) unitLines() []string {
	d, w := m.detail, m.textW()
	var out []string
	for _, l := range d.Lines[min(1, len(d.Lines)):] { // the first is pinned (unitPinned)
		out = append(out, wrapText(l, w)...)
	}
	if len(d.Items) > 0 {
		out = append(out, "", section(fmt.Sprintf("findings (%d)", len(d.Items))))
		for _, it := range d.Items {
			line := lookOf(it.State).Glyph + " " + it.headline(it.Text)
			if it.Status != "" { // no longer stands: dimmed, with why, never ★
				line = it.withdrawn(line)
				for _, l := range wrapText(line, w) {
					out = append(out, fg(theme.Gone).Render(l))
				}
			} else {
				out = append(out, wrapText(line, w)...)
			}
			if it.Evidence != "" {
				out = append(out, wrapText("  evidence: "+it.Evidence, w)...)
			}
		}
	}
	if len(d.Files) > 0 {
		title, files := filesHead(d)
		out = append(out, "", section(title))
		out = append(out, wrapText(strings.Join(files, "\n"), w)...)
	}
	if d.Steps || strings.TrimSpace(d.Log) != "" {
		head := "step log"
		if d.LogAge != "" {
			head += " · " + d.LogAge
		}
		out = append(out, "", section(head))
		if strings.TrimSpace(d.Log) == "" {
			out = append(out, "(no step log yet)")
		} else {
			out = append(out, wrapText(d.Log, w)...)
		}
	}
	if d.Screen != "" {
		head := "screen"
		if !d.PeekAt.IsZero() {
			head += " · peeked " + d.PeekAt.Format("15:04:05") + ", p again"
		}
		out = append(out, "", section(head))
		for _, l := range tail(d.Screen, 200) { // a screen keeps its layout: cut, not wrapped
			out = append(out, ansi.Truncate(strings.TrimRight(l, " "), w, "…"))
		}
	}
	return out
}

// filesHead is the heading of a unit's files and the files under it. The
// first file's own "=== name ===" divider is the heading, said once;
// the dividers of the files after it stay.
func filesHead(d *Detail) (string, []string) {
	title := d.FilesTitle
	if title == "" {
		title = "summary.md"
	}
	first := strings.TrimSpace(d.Files[0])
	if name, ok := strings.CutPrefix(first, "=== "); ok && strings.HasSuffix(name, " ===") && d.FilesTitle == "" {
		return strings.TrimSuffix(name, " ==="), d.Files[1:]
	}
	return title, d.Files
}

// unitPinned is the unit's state line, which stays under the title while
// the log scrolls (state · attempt (fails) · spend · box · account, then
// how old its log is): at most two rows for the state and one more for
// the log age when it does not fit beside it. A running unit's Now line
// (how long it has run, what runs under it) follows on at most two rows
// of its own.
func (m *Model) unitPinned() []string {
	d := m.detail
	if d == nil || len(d.Lines) == 0 {
		return nil
	}
	w := m.textW()
	rows := wrapText(d.Lines[0], w)
	if len(rows) > 2 { // the rest of a very long state is cut, not dropped silently
		rows = append(rows[:1], clip(strings.Join(rows[1:], " "), w))
	}
	if d.LogAge != "" { // beside the state when it fits, else a row of its own, whole
		age := "log " + d.LogAge
		if last := rows[len(rows)-1]; ansi.StringWidth(last+" · "+age) <= w {
			rows[len(rows)-1] = last + " · " + age
		} else {
			rows = append(rows, clip(age, w))
		}
	}
	if d.Now != "" {
		now := wrapText(d.Now, w)
		if len(now) > 2 {
			now = append(now[:1], clip(strings.Join(now[1:], " "), w))
		}
		rows = append(rows, now...)
	}
	return rows
}

// unitRows is the rows the unit's text gets: a page's, less the rows its
// pinned state line takes beyond the blank row it stands in for.
func (m *Model) unitRows() int {
	return max(m.pageRows()-max(0, len(m.unitPinned())-1), 1)
}

// section is a heading line of a page.
func section(s string) string { return "── " + s + " ──" }

// unitTopNow is the first line on screen: the end while following a
// running agent, else where the user scrolled to.
func (m *Model) unitTopNow(n int) int {
	last := max(0, n-m.unitRows())
	if m.unitFollow && m.detail.Live {
		return last
	}
	return min(m.unitTop, last)
}

// unitScroll moves the unit view d lines; at the end it follows again.
func (m *Model) unitScroll(d int) {
	n := len(m.unitLines())
	last := max(0, n-m.unitRows())
	m.unitTop = max(0, min(m.unitTopNow(n)+d, last))
	m.unitFollow = m.unitTop >= last
}

// unitView draws the open unit.
func (m *Model) unitView() string {
	lines := m.unitLines()
	top := m.unitTopNow(len(lines))
	if m.unitFollow && m.detail.Live {
		m.unitTop = top // when the agent ends, the end it reached stays on screen
	}
	// p and a are what a live unit's page is for: the scroll keys go
	// before them on a narrow pane, then q and p; a attach and ? keys
	// outlast them, beside the way back.
	help := []hk{{key: "esc", text: "Esc back", keep: true}}
	quit := m.quitHelp()
	if m.detail.Live {
		help = append(help, hk{key: "p", text: "p peek"}, hk{key: "a", text: "a attach", hold: true})
		quit.keep = false
	} else {
		help = append(help, hk{key: "", text: "its agent has ended"})
	}
	help = append(help, hk{key: "", text: "↑↓ scroll", soft: true}, hk{key: "g", text: "g start", soft: true}, hk{key: "G", text: "G end", soft: true}, quit)
	title := m.detailFor
	if m.snap.Title != "" {
		title += " · " + m.fullTitle()
	}
	return m.page(title, m.unitPinned(), lines, top, withKeys(help), m.whereIn(m.unitRows(), top, len(lines)))
}
