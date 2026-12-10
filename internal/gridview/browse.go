package gridview

// The lists under the grid: the alerts (keys 1–6 open its first six) and
// the findings. tab opens the findings over the whole view (findings.go),
// where the arrows move, f narrows to the flagged ones and / searches by
// unit or text; f and / open it too.

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// findings is the Recent list a line a unit, or as filtered by f and /:
// those match single findings.
func (m *Model) findings() []Item {
	if m.grouped() {
		return m.perUnit()
	}
	q := strings.ToLower(m.query)
	var out []Item
	for _, it := range m.snap.Recent {
		if m.flagged && (it.Status != "" || it.State != Found) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(it.Unit+" "+it.Text), q) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// listMark is whether the lists need a local-mark column.
func (m *Model) listMark() bool {
	return slices.ContainsFunc(slices.Concat(m.snap.Alerts, m.snap.Recent), func(it Item) bool { return it.Local })
}

// alertsTitle heads the alerts list.
func (m *Model) alertsTitle() string {
	if m.snap.AlertsTitle == "" {
		return "Alerts"
	}
	return m.snap.AlertsTitle
}

// anyFlagged is whether f has anything to narrow to.
func (m *Model) anyFlagged() bool {
	return slices.ContainsFunc(m.snap.Recent, func(it Item) bool { return it.Status == "" && it.State == Found })
}

// alertRows is the alerts the list shows before it takes spare rows, and
// how many of its lines have a key (1–6).
const alertRows = 6

// alertLines are the alerts the list draws with spare rows more than
// alertRows, as indexes of the snapshot's Alerts in the order drawn. The
// line for the units that ended without a result is always drawn, last:
// when the list is cut, the causes above it give way (five of them in
// six rows), since it is the only line that says those units exist.
func (m *Model) alertLines(spare int) []int {
	return m.alertsShown(min(len(m.snap.Alerts), alertRows+max(spare, 0)))
}

// alertsShown are show of the alerts in the order drawn, the no-result
// line kept as the last of them.
func (m *Model) alertsShown(show int) []int {
	n := len(m.snap.Alerts)
	last := -1
	for i, it := range m.snap.Alerts {
		if it.State == Hollow {
			last = i
		}
	}
	out := make([]int, 0, max(show, 0))
	if show <= 0 {
		return out
	}
	for i := 0; i < n && len(out) < show; i++ {
		if i != last && (last < 0 || len(out) < show-1) {
			out = append(out, i)
		}
	}
	if last >= 0 {
		out = append(out, last)
	}
	return out
}

// alertKeys are the drawn lines (at, from alertLines) that the keys 1–6
// open, in key order: the first six. The no-result line always has a key,
// so the keyboard can select its group: drawn seventh or later, it takes
// 6 and the causes keep 1–5.
func (m *Model) alertKeys(at []int) []int {
	if n := len(at); n > alertRows && m.snap.Alerts[at[n-1]].State == Hollow {
		return append(slices.Clone(at[:alertRows-1]), at[n-1])
	}
	return at[:min(len(at), alertRows)]
}

// numbered is the alerts line that key i+1 opens, by the lines the last
// frame drew, or would draw with no spare rows when none was drawn since
// the snapshot.
func (m *Model) numbered(i int) (Item, bool) {
	at := m.alertAt
	if at == nil {
		at = m.alertLines(0)
	}
	keys := m.alertKeys(at)
	if i >= len(keys) {
		return Item{}, false
	}
	return m.snap.Alerts[keys[i]], true
}

// tabRead follows the findings' title under the grid, dim: the key that
// opens them, which a click on it presses.
const tabRead = "Tab read"

// lists are the alerts and the findings, with spare rows more than
// listRows counts: a blank line above each list takes them first (the
// first list needs none when blankAbove: the row above it is empty), then
// the alerts, then the findings. A spare below 0 is the rows
// the map took from the lists (fitMap), or that a short pane lacks: the
// findings give them up first, then the alerts. y0 is the row they start
// at.
func (m *Model) lists(spare, y0 int, blankAbove bool) string {
	var b strings.Builder
	items := m.findings()
	unitW := m.unitW(slices.Concat(m.snap.Alerts, items))
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	row := func() int { return y0 + strings.Count(b.String(), "\n") }
	start := row()
	taken := min(spare, 0)
	spare = max(spare, 0)
	// The blank lines come out of the spare rows first, the upper list's
	// first; what is left grows the alerts, then the findings.
	gaps := [2]bool{}
	hasFindings := len(m.snap.Recent) > 0 || m.results()
	for i, has := range []bool{len(m.snap.Alerts) > 0, hasFindings} {
		if has {
			gaps[i] = !blankAbove && spare > 0
			blankAbove = false
		}
		if gaps[i] {
			spare--
		}
	}
	// On a pane too short for both lists the findings give way first
	// (below); what is still missing comes off the alerts, their title
	// last.
	short := -taken
	if hasFindings {
		short = max(-taken-m.findingsRows(), 0)
	}
	m.alertAt = m.alertLines(spare)
	if short > 0 {
		m.alertAt = m.alertsShown(min(len(m.snap.Alerts), alertRows) - short)
	}
	if n := len(m.snap.Alerts); n > 0 && short <= min(n, alertRows) {
		if gaps[0] {
			b.WriteString("\n")
		}
		spare -= max(len(m.alertAt)-min(n, alertRows), 0)
		b.WriteString(" " + bold.Render(fmt.Sprintf("%s (%d)", m.alertsTitle(), m.alertUnits())) + "\n")
		keys := m.alertKeys(m.alertAt)
		for _, i := range m.alertAt {
			it, key := m.snap.Alerts[i], " "
			if k := slices.Index(keys, i); k >= 0 {
				key = fmt.Sprintf("%d", k+1)
			}
			m.zones = append(m.zones, zone{x0: 0, x1: m.w, y0: row(), y1: row() + 1, kind: zAlert, i: i})
			b.WriteString(m.itemLine(key, it, unitW, m.alertSelected(it)) + "\n")
		}
	}
	if !hasFindings {
		return b.String()
	}
	if gaps[1] {
		b.WriteString("\n")
	}
	rows := 4 + spare
	if taken < 0 {
		rows = min(len(items), 4) + taken
	}
	if rows < 0 { // no room even for the title
		return b.String()
	}
	if m.results() {
		m.zones = append(m.zones, zone{x0: 0, x1: m.w, y0: start, y1: row() + rows + 2, kind: zLists})
		return b.String() + m.resultsTable(items, rows, row())
	}
	b.WriteString(m.listTitle(len(items), row()) + "\n")
	m.listTop = max(0, min(m.listTop, len(items)-rows))
	m.zones = append(m.zones, zone{x0: 0, x1: m.w, y0: start, y1: row() + rows, kind: zLists})
	for i := m.listTop; i < min(len(items), m.listTop+rows); i++ {
		m.zones = append(m.zones, zone{x0: 0, x1: m.w, y0: row(), y1: row() + 1, kind: zFinding, i: i})
		b.WriteString(m.itemLine(" ", items[i], unitW, m.picked == pickID("f", items[i])) + "\n")
	}
	if len(items) == 0 && rows > 0 {
		b.WriteString("   " + fg(theme.Idle).Render("none match") + "\n")
	}
	return b.String()
}

// listTitle is the findings' title under the grid at row y, with the key
// that opens them after it when there is room: "12 findings, 2 flagged ★
// tab read".
func (m *Model) listTitle(shown, y int) string {
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	title := m.findingsTitle(shown)
	line := " " + bold.Render(title)
	if x := lipgloss.Width(line) + 3; x+lipgloss.Width(tabRead) <= m.w-1 {
		m.zones = append(m.zones, zone{x0: x, x1: x + lipgloss.Width(tabRead), y0: y, y1: y + 1, kind: zKey, key: "tab"})
		return line + "   " + fg(theme.Idle).Render(tabRead)
	}
	return ansi.Truncate(line, m.w-1, "…")
}

// findingsTitle heads the findings: how many, and the filters on them.
// Findings with no filter are counted as every view counts them:
// "118 findings (6 withdrawn), 4 flagged ★".
func (m *Model) findingsTitle(shown int) string {
	title := m.snap.RecentTitle
	if title == "" {
		title = "Findings"
		if c := findingsHead(m.snap.Recent); c != "" && !m.flagged && m.query == "" && !m.typing {
			return c
		}
	}
	var filters []string
	if m.flagged {
		filters = append(filters, "★ flagged")
	}
	if m.query != "" || m.typing {
		q := "/" + m.query
		if m.typing {
			q += "▏"
		}
		filters = append(filters, q)
	}
	if len(filters) == 0 {
		return fmt.Sprintf("%s (%d)", title, len(m.snap.Recent))
	}
	return fmt.Sprintf("%s (%d of %d · %s)", title, shown, len(m.snap.Recent), strings.Join(filters, " · "))
}

// itemLine is one item of a list, its unit name padded to unitW.
func (m *Model) itemLine(key string, it Item, unitW int, sel bool) string {
	lk := looks[Done]
	if _, ok := looks[it.State]; ok {
		lk = lookOf(it.State)
	}
	at := ""
	if !it.At.IsZero() {
		at = it.At.Local().Format("15:04")
	}
	unit := clipLabel(it, unitW)
	unit += strings.Repeat(" ", max(0, unitW-ansi.StringWidth(unit)))
	unitSt := lipgloss.NewStyle()
	if sel {
		unitSt = unitSt.Bold(true).Foreground(lipgloss.Color(theme.Base)).Background(lipgloss.Color(theme.Select))
	}
	where := ""
	if m.listMark() {
		where = " "
		if it.Local {
			where = fg(theme.Text).Render(LocalMark)
		}
	}
	head := fmt.Sprintf(" %s %s %s%s %5s  ", fg(theme.Idle).Render(key), fg(lk.Color()).Render(lk.Glyph), where, unitSt.Render(unit), at)
	text, color := it.headline(withoutName(it.Text, it.Unit)), theme.Text
	switch {
	case len(it.Units) > 1 && it.State == Hollow: // the units that ended without a result
		text = Count(len(it.Units)) + " units " + it.Text
	case len(it.Units) > 1: // a group of the Failed list: how many, and why (a cause has commas of its own)
		text = Count(len(it.Units)) + " units: " + it.Text
	}
	if it.Status != "" { // no longer stands: dimmed, with why
		text, color = it.withdrawn(text), theme.Gone
		head = strings.Replace(head, fg(lk.Color()).Render(lk.Glyph), fg(theme.Gone).Render(lk.Glyph), 1)
	}
	// On a pane too narrow for the head and some text, the line is cut
	// with "…", never by the pane's edge.
	line := head + fg(color).Render(clip(text, max(2, m.w-lipgloss.Width(head)-1)))
	return ansi.Truncate(line, m.w-1, "…")
}

// toggleList is tab: the findings over the whole view, or back to the
// map.
func (m *Model) toggleList() { m.inList, m.picked, m.expanded = !m.inList, "", "" }

// flagOnly is f: it opens the findings flagged only; in them, it toggles.
func (m *Model) flagOnly() {
	m.flagged, m.listSel = !m.inList || !m.flagged, 0
	m.inList = true
}

// search is /: it opens the findings and takes the query.
func (m *Model) search() { m.typing, m.inList, m.listSel = true, true, 0 }

// listMove moves the findings' selection: a line, a page, the start, the
// end.
func (m *Model) listMove(k string) {
	items := m.findings()
	page := max(1, m.findListRows(len(items)))
	moves := map[string]int{"up": -1, "k": -1, "down": 1, "j": 1, "pgup": -page, "pgdown": page, "home": -1 << 20, "g": -1 << 20, "end": 1 << 20, "G": 1 << 20}
	m.listSel = max(0, min(m.listSel+moves[k], len(items)-1))
}

// listScroll scrolls the selected finding's text a page: space down, b up.
func (m *Model) listScroll(k string) {
	d := 1
	if k == "b" {
		d = -1
	}
	m.findScroll(d * m.findTextRows(len(m.findings())))
}

// listEnter is ⏎ on a finding: its unit's other findings, or its unit.
func (m *Model) listEnter() tea.Cmd {
	items := m.findings()
	if m.listSel < len(items) && !m.expandOrOpen(items[m.listSel]) {
		return m.openItem(items[m.listSel].Unit)
	}
	return nil
}

// listHistory is h: the selected finding's history, when it has one.
func (m *Model) listHistory() tea.Cmd {
	if !m.canHistory() {
		return nil
	}
	return m.openHistory()
}

// askDismiss is x: it asks why the selected finding is dismissed, or put
// back.
func (m *Model) askDismiss() {
	if m.canDismiss() || m.canRestore() {
		m.askReason(m.canRestore())
	}
}

// listEsc folds an open unit's findings, else goes back to the map.
func (m *Model) listEsc() {
	if !m.fold() {
		m.inList = false
	}
}

// typeKey takes a key while / is open: letters add to the query, ⏎ keeps
// it, esc drops it.
func (m *Model) typeKey(k string) {
	switch k {
	case "enter":
		m.typing = false
	case "esc":
		m.typing, m.query = false, ""
	case "backspace":
		if r := []rune(m.query); len(r) > 0 {
			m.query = string(r[:len(r)-1])
		}
	case "space":
		m.query += " "
	default:
		if r := []rune(k); len(r) == 1 {
			m.query += k
		}
	}
	m.listSel = 0
}

// openItem opens a list item's unit, and puts the grid's cursor on it.
func (m *Model) openItem(unit string) tea.Cmd {
	m.typing = false // a click can open one while a search is typed: the query stays
	if i := slices.IndexFunc(m.visible(), func(c Cell) bool { return c.ID == unit }); i >= 0 && m.layout().Per == 1 {
		m.cursor, m.moved = i, true
	}
	if _, ok := m.src.(Drill); ok { // the home view: an item is a campaign
		return m.drill(unit)
	}
	return m.openCell(unit)
}

// itemKey names a finding across refreshes: its id, else its unit and text.
func itemKey(it Item) string {
	if it.ID != "" {
		return "id\x00" + it.ID
	}
	return "t\x00" + it.Unit + "\x00" + it.Text
}

// itemRef is a finding's key and which of the items with that key it is,
// for items that share one (no id, same unit and text), and its unit: a
// unit's line stays selected when another finding comes to stand for it.
type itemRef struct {
	key  string
	n    int
	unit string
}

// listAnchor is what the lists point at before a refresh: the selected
// finding and the one at the top of the list under the grid.
type listAnchor struct{ sel, top *itemRef }

func refAt(items []Item, i int) *itemRef {
	if i < 0 || i >= len(items) {
		return nil
	}
	key := itemKey(items[i])
	n := 0
	for _, it := range items[:i] {
		if itemKey(it) == key {
			n++
		}
	}
	return &itemRef{key, n, items[i].Unit}
}

func (m *Model) listAnchor() listAnchor {
	items := m.findings()
	return listAnchor{sel: refAt(items, m.listSel), top: refAt(items, m.listTop)}
}

// keepList puts the selection and the scroll back on the findings they were
// on, after a refresh put newer ones above them. A finding that left
// (withdrawn, or filtered out) leaves the position, clamped.
func (m *Model) keepList(a listAnchor) {
	items := m.findings()
	find := func(r *itemRef) int {
		if r == nil {
			return -1
		}
		n := r.n
		for i, it := range items {
			if itemKey(it) == r.key {
				if n == 0 {
					return i
				}
				n--
			}
		}
		return slices.IndexFunc(items, func(it Item) bool { return it.Unit == r.unit && !it.member })
	}
	if i := find(a.sel); i >= 0 {
		m.listSel = i
	}
	m.listSel = max(0, min(m.listSel, len(items)-1))
	if i := find(a.top); i >= 0 {
		m.listTop = i
	}
}
