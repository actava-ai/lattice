package gridview

// The keys: each place of the view (the map, the findings, a
// unit, the report, the accounts, the Keys page) has one table of what
// its keys do. A key press runs from the table of the place the user is
// in, and ? opens a page that lists that same table in plain words, so a
// key cannot work without being listed there. The help bars name only the
// few keys that matter most (help.go); the rest is this page, with the
// campaign's rules under it.

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// place is where the keys go.
type place int

const (
	onMap place = iota
	onFindings
	onUnit
	onReport
	onAccounts
	onKeys
)

// place is where the keys go now, and under is the same with the Keys
// page closed: the place it was opened from.
func (m *Model) place() place {
	if m.keysOpen {
		return onKeys
	}
	return m.under()
}

func (m *Model) under() place {
	switch {
	case m.reader != nil:
		return onReport
	case m.acctOpen:
		return onAccounts
	case m.detail != nil:
		return onUnit
	case m.inList:
		return onFindings
	}
	return onMap
}

// bind is one thing keys do in a place: the keys as Bubble Tea names
// them, how the Keys page shows them and says what they do, and what
// runs. can, when set, says whether they work in the view as it is: while
// they do not, the Keys page leaves them out and a press says none, why
// not, on the help bar until the next tick, before its "? keys" ("R: no
// report here · ? keys"); a bind with no none says nothing.
type bind struct {
	keys []string
	show string
	does string
	run  func(m *Model, k string) (tea.Model, tea.Cmd)
	can  func(m *Model) bool
	none string
}

// key is a bind that always works.
func key(keys []string, show, does string, run func(m *Model, k string) (tea.Model, tea.Cmd)) bind {
	return bind{keys: keys, show: show, does: does, run: run}
}

// only is b working only while can says so, and saying none when pressed
// while it does not.
func (b bind) only(can func(m *Model) bool, none string) bind {
	b.can, b.none = can, none
	return b
}

// works says b works in the view as it is.
func (b bind) works(m *Model) bool { return b.can == nil || b.can(m) }

// act and ask make a bind's run of a method that changes the view, and of
// one that also returns a command.
func act(f func(m *Model)) func(*Model, string) (tea.Model, tea.Cmd) {
	return func(m *Model, _ string) (tea.Model, tea.Cmd) { f(m); return m, nil }
}

func ask(f func(m *Model) tea.Cmd) func(*Model, string) (tea.Model, tea.Cmd) {
	return func(m *Model, _ string) (tea.Model, tea.Cmd) { return m, f(m) }
}

// moveKeys move the map's cursor.
var moveKeys = []string{"left", "right", "up", "down", "h", "j", "k", "l"}

// scrollBinds are a page's three kinds of move, each run by scroll: a
// line, a page, the start or the end.
func scrollBinds(scroll func(m *Model, k string)) []bind {
	return []bind{
		key([]string{"up", "down", "k", "j"}, "↑↓ or kj", "scroll a line", act2(scroll)),
		key([]string{" ", "space", "pgdown", "b", "pgup"}, "Space b or PgDn PgUp", "scroll a page down or up", act2(scroll)),
		key([]string{"g", "G", "home", "end"}, "g G or Home End", "go to the start or the end", act2(scroll)),
	}
}

// is says the source is an S: a key that needs one works.
func is[S any](m *Model) bool { _, ok := m.src.(S); return ok }

// binds is the table of place p.
func (m *Model) binds(p place) []bind {
	quit := "quit"
	if m.root().onQuit != nil {
		quit = "leave the grid: a menu asks how"
	}
	noReport := "no report here"
	if is[Reporter](m) {
		noReport = "no report yet"
	}
	var (
		help     = key([]string{"?"}, "?", "show this page", act(func(m *Model) { m.keysOpen, m.keysTop = true, 0 }))
		refresh  = key([]string{"r"}, "r", "read everything again now", ask((*Model).refresh))
		report   = key([]string{"R"}, "R", "read the report", ask((*Model).openReport)).only(func(m *Model) bool { return is[Reporter](m) && m.snap.Report != "" }, noReport)
		accounts = key([]string{"A"}, "A", "see every account and how much of its quota is used", act((*Model).openAccounts)).only(func(m *Model) bool { return len(m.snap.Accounts) > 0 }, "no accounts here")
		leave    = key([]string{"q", "ctrl+c"}, "q or Ctrl-C", quit, ask((*Model).quit))
		leaveNow = key([]string{"ctrl+c"}, "Ctrl-C", quit, ask((*Model).quit)) // on a page q goes back
	)
	back := func(keys, show string, f func(m *Model)) bind {
		return key(strings.Fields(keys), show, "go back", act(f))
	}
	switch p {
	case onFindings:
		return []bind{
			key([]string{"up", "down", "k", "j"}, "↑↓ or kj", "move to the finding above or below", act2((*Model).listMove)),
			key([]string{"pgdown", "pgup"}, "PgDn PgUp", "move a page down or up", act2((*Model).listMove)),
			key([]string{"g", "G", "home", "end"}, "g G or Home End", "move to the first or the last finding", act2((*Model).listMove)),
			key([]string{" ", "space", "b"}, "Space or b", "scroll the selected finding's text down or up", act2((*Model).listScroll)),
			key([]string{"enter"}, "Enter", "show a unit's other findings, or open the unit", ask((*Model).listEnter)),
			key([]string{"f"}, "f", "show only the flagged findings, or all of them again", act((*Model).flagOnly)),
			key([]string{"/"}, "/", "search the findings by unit or text", act((*Model).search)),
			key([]string{"x"}, "x", "dismiss the selected finding with a reason, or put a dismissed one back", act((*Model).askDismiss)).only(is[Dismisser], "nothing to dismiss here"),
			key([]string{"h"}, "h", "read the selected finding's history", ask((*Model).listHistory)).only(is[Historian], "no history here"),
			accounts, report, refresh,
			key([]string{"tab"}, "Tab", "go back to the map", act((*Model).toggleList)),
			key([]string{"esc"}, "Esc", "close a unit's other findings, or go back to the map", act((*Model).listEsc)),
			help, leave,
		}
	case onUnit:
		live := func(m *Model) bool { return m.detail != nil && m.detail.Live }
		return append(scrollBinds((*Model).unitKey),
			key([]string{"p"}, "p", "peek at its agent's screen", ask((*Model).peek)).only(live, "its agent has ended"),
			key([]string{"a"}, "a", "attach to its agent's session", ask((*Model).attach)).only(live, "its agent has ended"),
			report, refresh, back("esc", "Esc", (*Model).back), help, leave)
	case onReport:
		keys, show := "esc q", "Esc or q"
		if k := m.reader.key; k != "" {
			keys, show = keys+" "+k, "Esc, q or "+k
		}
		return append(scrollBinds((*Model).readerKey), back(keys, show, func(m *Model) { m.reader = nil }), help, leaveNow)
	case onAccounts:
		return append(scrollBinds((*Model).acctKey),
			key([]string{"r"}, "r", "read every account's quota again: one short call per account", ask((*Model).readQuota)),
			back("esc q A", "Esc, q or A", func(m *Model) { m.acctOpen = false }), help, leaveNow)
	case onKeys:
		return append(scrollBinds((*Model).keysKey), back("esc q ?", "Esc, q or ?", func(m *Model) { m.keysOpen = false }), leaveNow)
	}
	return m.mapBinds(help, refresh, report, accounts, leave)
}

// digits are the keys of the numbered list under the map.
var digits = []string{"1", "2", "3", "4", "5", "6"}

// mapBinds is the table of the map: the grid with the lists under it.
func (m *Model) mapBinds(help, refresh, report, accounts, leave bind) []bind {
	numbered := key(digits, "1-6", "open that line of the numbered list under the map", ask2((*Model).openNumbered)).
		only(func(m *Model) bool { return m.numberedCount() > 0 }, "no numbered list here")
	if n := m.numberedCount(); n == 1 {
		numbered.show = "1"
	} else if n > 1 {
		numbered.show = "1-" + digits[n-1] // the lines there are; a digit past them does nothing
	}
	// A campaign's or a pool's view has findings, none yet at first; the
	// home's list is of campaigns, and the local agents have none.
	hasFindings := func(m *Model) bool { return m.noun() == "unit" || m.snap.Findings }
	hasList := func(m *Model) bool { return hasFindings(m) || len(m.snap.Recent) > 0 }
	binds := []bind{
		key(moveKeys, "←↑↓→ or hjkl", "move the cursor", act2((*Model).move)),
		key([]string{"enter"}, "Enter", "open the "+m.noun()+" under the cursor, or zoom into a cell that stands for several", ask((*Model).enter)),
		key([]string{"n"}, "n", "jump to the next failed ✖, flagged ★, waiting ● or stalled ⧗ "+m.noun(), act(func(m *Model) { m.nextAlert(); m.unpickNow(); m.moved = true })).
			only((*Model).anyUrgent, "nothing here calls for a look"),
		numbered,
		key([]string{"t"}, "t", "run a failed unit again, or every unit of the selected line", act((*Model).askRetry)).only(is[Retrier], "nothing here runs again"),
		key([]string{"tab"}, "Tab", "read the list under the map in full", act((*Model).toggleList)).only(hasList, "no list to read here"),
		key([]string{"f"}, "f", "read only the flagged findings", act((*Model).flagOnly)).only(hasFindings, "no findings here"),
		key([]string{"/"}, "/", "search the findings by unit or text", act((*Model).search)).only(hasFindings, "no findings here"),
		accounts, report, refresh,
		key([]string{"g"}, "g", "read what's new in lattice", ask((*Model).openChanges)),
		key([]string{"esc"}, "Esc", m.escDoes(), (*Model).esc).only(func(m *Model) bool { return m.escHelp() != "" }, ""),
		help, leave,
	}
	if m.snap.Home != nil {
		return m.homeBinds(binds)
	}
	if m.banded() {
		return slices.Insert(binds, 1, hopBind())
	}
	return binds
}

// escDoes is what esc on the map does now, in words for the Keys page.
func (m *Model) escDoes() string {
	switch strings.TrimPrefix(m.escHelp(), "Esc ") {
	case "show all":
		return "show every " + m.noun() + " again"
	case "zoom out":
		return "zoom out"
	}
	return "go back to all campaigns"
}

// act2 and ask2 are act and ask for a method that needs the key.
func act2(f func(m *Model, k string)) func(*Model, string) (tea.Model, tea.Cmd) {
	return func(m *Model, k string) (tea.Model, tea.Cmd) { f(m, k); return m, nil }
}

func ask2(f func(m *Model, k string) tea.Cmd) func(*Model, string) (tea.Model, tea.Cmd) {
	return func(m *Model, k string) (tea.Model, tea.Cmd) { return m, f(m, k) }
}

// key runs what k does where the user is. While a note, a reason or a
// search is typed, every key is a typed character.
func (m *Model) key(k string) (tea.Model, tea.Cmd) {
	switch {
	case m.askingRetry:
		return m, m.retryKey(k)
	case m.dismissing:
		return m, m.dismissKey(k)
	case m.typing:
		m.typeKey(k)
		return m, nil
	case m.siteTyping:
		m.siteKey(k)
		return m, nil
	}
	for _, b := range m.binds(m.place()) {
		if !slices.Contains(b.keys, k) {
			continue
		}
		if !b.works(m) {
			if b.none != "" {
				m.flash(shownKey(k) + ": " + b.none) // the bar's ? keys follows it
			}
			return m, nil
		}
		return b.run(m, k)
	}
	return m, nil
}

// shownKey is k as the help names it.
func shownKey(k string) string {
	if n, ok := map[string]string{"tab": "Tab", "esc": "Esc", "enter": "Enter"}[k]; ok {
		return n
	}
	return k
}

// liveBinds are the binds of place p that work in the view as it is: what
// the Keys page lists.
func (m *Model) liveBinds(p place) []bind {
	return slices.DeleteFunc(m.binds(p), func(b bind) bool { return !b.works(m) })
}

// numberedCount is how many lines of the list under the map have a digit
// before them.
func (m *Model) numberedCount() int {
	at := m.alertAt
	if at == nil {
		at = m.alertLines(0)
	}
	return min(len(m.alertKeys(at)), len(digits))
}

// move moves the map's cursor.
func (m *Model) move(k string) {
	if m.snap.Home != nil {
		m.homeMove(k)
		m.moved = true
		return
	}
	if m.banded() {
		m.bandMove(k)
		m.moved = true
		m.unpickNow()
		return
	}
	lay := m.layout()
	moves := map[string]int{"left": -1, "h": -1, "right": 1, "l": 1, "up": -lay.Cols, "k": -lay.Cols, "down": lay.Cols, "j": lay.Cols}
	if lay.Mode == ModeRow {
		moves = rowMoves(lay)
	}
	m.cursor = max(0, min(m.cursor+moves[k], lay.Cells-1))
	m.moved = true
	m.unpickNow()
}

// enter opens the alerts line a click picked, else the cursor's cell.
func (m *Model) enter() tea.Cmd {
	if it, ok := m.pickedAlert(); ok {
		return m.openAlert(it)
	}
	return m.open()
}

// openNumbered opens the alerts line that digit k stands before.
func (m *Model) openNumbered(k string) tea.Cmd {
	if it, ok := m.numbered(int(k[0] - '1')); ok {
		return m.openAlert(it)
	}
	return nil
}

// esc on the map: a filter goes before anything else does, then a zoom,
// then a campaign opened from the home view.
func (m *Model) esc(string) (tea.Model, tea.Cmd) {
	if m.siteQuery != "" {
		m.siteQuery, m.cursor = "", 0
		m.clamp()
		return m, nil
	}
	if len(m.filter) > 0 {
		m.clearFilter()
		return m, nil
	}
	if m.hi <= m.lo && m.parent != nil {
		return m.up()
	}
	m.back()
	return m, nil
}

// openAccounts opens the accounts page when there are accounts. Opening
// it never reads the quota: a call spends the very allowance it measures,
// so reading again is r there, the user's choice.
func (m *Model) openAccounts() {
	if len(m.snap.Accounts) > 0 {
		m.acctOpen, m.acctTop = true, 0
	}
}

// pageMoves are a page's moves, in lines: one, a page, the start, the end.
func pageMoves(rows int) map[string]int {
	return map[string]int{"up": -1, "k": -1, "down": 1, "j": 1, "pgup": -rows, "b": -rows, "pgdown": rows, " ": rows, "space": rows, "home": -1 << 20, "g": -1 << 20, "end": 1 << 20, "G": 1 << 20}
}

func (m *Model) unitKey(k string)   { m.unitScroll(pageMoves(m.unitRows())[k]) }
func (m *Model) readerKey(k string) { m.readerScroll(pageMoves(m.pageRows())[k]) }
func (m *Model) acctKey(k string)   { m.acctScroll(pageMoves(m.pageRows())[k]) }
func (m *Model) keysKey(k string)   { m.keysScroll(pageMoves(m.pageRows())[k]) }

func (m *Model) keysScroll(d int) {
	last := max(0, len(m.keysLines())-m.pageRows())
	m.keysTop = max(0, min(m.keysTop+d, last))
}

// keysLines is the Keys page: a row per bind of the place it was opened
// from, the keys in one column and what they do wrapped beside them, then
// the campaign's rules, one a line.
func (m *Model) keysLines() []string {
	binds := m.liveBinds(m.under())
	keyW := 0
	for _, b := range binds {
		keyW = max(keyW, lipgloss.Width(b.show))
	}
	keyW = min(keyW, max(m.textW()/3, 6))
	var out []string
	for _, b := range binds {
		keys := wrapText(b.show, keyW)
		does := wrapText(b.does, max(m.textW()-keyW-2, 10))
		for i := range max(len(keys), len(does)) {
			k, d := "", ""
			if i < len(keys) {
				k = keys[i]
			}
			if i < len(does) {
				d = does[i]
			}
			out = append(out, fg(theme.Text).Render(k)+strings.Repeat(" ", keyW-lipgloss.Width(k)+2)+d)
		}
	}
	if len(m.snap.Rules) > 0 {
		bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
		out = append(out, "", bold.Render(rulesHead))
		for _, r := range m.snap.Rules {
			out = append(out, wrapText(r, m.textW())...)
		}
	}
	return out
}

// rulesHead heads the campaign's time limits and pause rules on the Keys
// page.
const rulesHead = "This campaign's rules"

// keysView draws the Keys page.
func (m *Model) keysView() string {
	lines := m.keysLines()
	top := min(m.keysTop, max(0, len(lines)-m.pageRows()))
	return m.page("Keys", nil, lines, top, []hk{{key: "esc", text: "Esc back", keep: true}, {text: "↑↓ scroll"}}, m.where(top, len(lines)))
}
