package gridview

// The findings view: tab, f or / open the findings over the whole view.
// The list takes the top third at most; the selected finding is below it:
// its unit, time and ★ when flagged high, its text wrapped in full, and its
// evidence: the start of the file when it is on this machine, else where
// it is on the volume. space and b, or the wheel over it, scroll the text.

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// evidence is the start of a finding's evidence file, once read.
type evidence struct {
	text string
	err  error
	done bool
}

type evidenceMsg struct {
	key  string
	text string
	err  error
}

func evidenceKey(it Item) string { return it.Unit + "\x00" + it.Evidence }

// selected is the finding the findings view shows; ok is false when none.
func (m *Model) selected() (Item, bool) {
	items := m.findings()
	if len(items) == 0 {
		return Item{}, false
	}
	return items[max(0, min(m.listSel, len(items)-1))], true
}

// loadEvidence reads the selected finding's evidence, once, when the
// findings view is open and the source can.
func (m *Model) loadEvidence() tea.Cmd {
	ev, ok := m.src.(Evidencer)
	if !ok || !m.inList || m.detail != nil || m.reader != nil {
		return nil
	}
	it, ok := m.selected()
	if !ok || it.Evidence == "" {
		return nil
	}
	key := evidenceKey(it)
	if _, seen := m.evidence[key]; seen {
		return nil
	}
	if m.evidence == nil {
		m.evidence = map[string]evidence{}
	}
	m.evidence[key] = evidence{}
	ctx := m.ctx
	return func() tea.Msg {
		text, err := ev.Evidence(ctx, it)
		return evidenceMsg{key, text, err}
	}
}

// findingLines is one finding in full, wrapped to w.
func (m *Model) findingLines(it Item, w int) []string {
	meta := []string{"unit " + it.Unit}
	if it.Local {
		meta[0] += " " + LocalMark
	}
	if it.UnitNow != "" {
		meta = append(meta, "now "+it.UnitNow)
	}
	if !it.At.IsZero() {
		meta = append(meta, it.At.Local().Format("15:04"))
	}
	switch {
	case it.Status != "":
		meta = append(meta, it.Status+": "+it.Why)
	case it.State == Found:
		meta = append(meta, "★ high")
	}
	if it.ID != "" {
		meta = append(meta, "id "+it.ID)
	}
	// At the dots between its parts, then at spaces: never through a
	// unit's name or a finding's id, which have hyphens.
	out := flow(meta, " · ", w, wrapWords)
	out = append(out, "")
	for l := range strings.SplitSeq(StripControl(strings.ReplaceAll(it.headline(it.Text), "\t", "    ")), "\n") {
		out = append(out, wrapWords(l, w)...)
	}
	if it.Evidence == "" {
		return out
	}
	out = append(out, "")
	ev := m.evidence[evidenceKey(it)]
	switch {
	case !ev.done && m.isEvidencer():
		out = append(out, wrapText("evidence: "+it.Evidence+" (reading…)", w)...)
	case ev.err != nil:
		out = append(out, wrapText("evidence: "+it.Evidence+": "+ev.err.Error(), w)...)
	case ev.text == "":
		out = append(out, wrapText("on the volume: "+it.Evidence, w)...)
	default:
		out = append(out, wrapText("evidence: "+it.Evidence, w)...)
		out = append(out, "", section("start of the evidence file"))
		out = append(out, wrapText(ev.text, w)...)
	}
	return out
}

func (m *Model) isEvidencer() bool { _, ok := m.src.(Evidencer); return ok }

// findListRows is how many rows the findings view's list takes: a third
// of the screen, and the rows the selected finding's text leaves unused
// under it, so no finding stays out of sight above empty rows.
func (m *Model) findListRows(n int) int {
	text := 0
	if it, ok := m.selected(); ok {
		text = len(m.findingLines(it, m.textW()))
	}
	return max(1, min(n, max(m.h/3, m.h-3-m.headRows()-text)))
}

// headRows is the Results page's column header: one row, when it has one.
func (m *Model) headRows() int {
	if m.results() && m.resultsWide() {
		return 1
	}
	return 0
}

// findListTop is the first finding the list draws: it scrolls to keep the
// selected one on screen.
func (m *Model) findListTop(n int) int {
	return max(0, max(0, min(m.listSel, n-1))-m.findListRows(n)+1)
}

// findWhere is how far down the findings the list is, as a scrolled page
// says it: findings out of sight below are never unannounced.
func (m *Model) findWhere() string {
	n := len(m.findings())
	return m.whereIn(m.findListRows(n), m.findListTop(n), n)
}

// findTextRows is the rows under the list: all but the title, the list,
// the rule under it and the help.
func (m *Model) findTextRows(n int) int { return max(1, m.h-3-m.headRows()-m.findListRows(n)) }

// findingsView draws the findings over the whole view.
func (m *Model) findingsView() string {
	items := m.findings()
	var b strings.Builder
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text)).Render(" " + m.findingsTitle(len(items)))
	b.WriteString(ansi.Truncate(title, m.w-1, "…") + "\n")
	listH := m.findListRows(len(items))
	if len(items) == 0 {
		empty := "none match"
		if len(m.snap.Recent) == 0 {
			empty = "no findings yet"
		}
		b.WriteString("   " + fg(theme.Idle).Render(empty) + "\n")
	}
	sel := max(0, min(m.listSel, len(items)-1))
	top := m.findListTop(len(items))
	unitW := m.unitW(items)
	if m.results() {
		unitW = resultsUnitW(items)
	}
	if m.headRows() > 0 {
		b.WriteString(m.resultsHead(unitW) + "\n")
	}
	for i := top; i < min(len(items), top+listH); i++ {
		y := strings.Count(b.String(), "\n")
		m.zones = append(m.zones, zone{x0: 0, x1: m.w, y0: y, y1: y + 1, kind: zFinding, i: i})
		if m.results() {
			b.WriteString(m.resultLine(items[i], unitW, i == sel) + "\n")
			continue
		}
		b.WriteString(m.itemLine(" ", items[i], unitW, i == sel) + "\n")
	}
	for range listH - min(listH, max(1, len(items)-top)) {
		b.WriteString("\n")
	}
	b.WriteString(" " + fg(theme.Surface2).Render(strings.Repeat("─", max(0, m.w-2))) + "\n")
	rows := m.findTextRows(len(items))
	y0 := strings.Count(b.String(), "\n")
	m.zones = append(m.zones, zone{x0: 0, x1: m.w, y0: y0, y1: y0 + rows, kind: zFindText})
	var lines []string
	if it, ok := m.selected(); ok {
		if k := evidenceKey(it) + "\x00" + it.Text; k != m.findFor {
			m.findFor, m.findTop = k, 0
		}
		lines = m.findingLines(it, m.textW())
	}
	m.findTop = max(0, min(m.findTop, len(lines)-rows))
	for _, l := range lines[m.findTop:min(len(lines), m.findTop+rows)] {
		b.WriteString("  " + fg(theme.Text).Render(ansi.Truncate(l, m.w-3, "")) + "\n")
	}
	for range rows - min(rows, max(0, len(lines)-m.findTop)) {
		b.WriteString("\n")
	}
	return b.String() + m.help(strings.Count(b.String(), "\n"))
}

// findScroll scrolls the selected finding's text d lines.
func (m *Model) findScroll(d int) { m.findTop = max(0, m.findTop+d) }

// unitW is the width the unit names of items are padded to.
func (m *Model) unitW(items []Item) int {
	w := 8
	for _, it := range items {
		w = max(w, ansi.StringWidth(it.listLabel()))
	}
	return min(w, maxRowName)
}

// forgetRemoteEvidence drops the evidence found only on the volume, so a
// refresh reads it again: the results may have come home since.
func (m *Model) forgetRemoteEvidence() {
	for k, ev := range m.evidence {
		if ev.done && ev.err == nil && ev.text == "" {
			delete(m.evidence, k)
		}
	}
}

// evidenceDone stores a read evidence file.
func (m *Model) evidenceDone(msg evidenceMsg) {
	if m.evidence == nil {
		m.evidence = map[string]evidence{}
	}
	m.evidence[msg.key] = evidence{text: msg.text, err: msg.err, done: true}
}
