package gridview

// The help bars: one line at the foot of every view with the
// few keys that matter where the user is, a faint dot between its items.
// The map's bar is "Enter open · n next ✖ ★ ● · ? keys · q leave grid", with
// what applies now around it (esc while a filter is on, t on a unit that
// can run again); every other key is one key away, on the Keys page
// (keys.go), which every other bar where ? works names last. The item
// that names the way back is the first of its bar and is never dropped.
// A click on an item presses its key.

import (
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// helpSep parts the items of a help bar, in the faint colour; an item's
// key is drawn in Subtext0 and what it does dim (helpItem).
const helpSep = " · "

// sepW is the columns helpSep takes.
const sepW = 3

// hk is one item of the help bar: its text, and the key a click on it
// presses ("" when a click does nothing). A soft item is the first to go
// when the bar is too narrow, a keep item the last; a hold
// item goes only after every plain one: the way to everything the bar
// leaves out (? keys). short, when set, is the text a bar too narrow for
// all its items says instead ("Esc back" for "Esc or Tab back to the
// grid"): the way back shortens, it never goes.
type hk struct {
	key, text        string
	soft, keep, hold bool
	short            string
}

// keysHelp is the bar's way to the Keys page.
func keysHelp() hk { return hk{key: "?", text: "? keys", hold: true} }

// withKeys is items with "? keys" after them: the bars that keep their
// own items (a unit, the report, the accounts, the findings) end with the
// way to every key, which outlasts their plain items on a narrow pane as
// it does on the map.
func withKeys(items []hk) []hk { return append(items, keysHelp()) }

// help is the keys that work now, for the grid, the findings, or a search
// being typed, as a bar at row y whose items a click presses.
func (m *Model) help(y int) string {
	var keys []hk
	pos := ""
	switch {
	case m.askingRetry:
		keys = m.retryPrompt()
	case m.dismissing && m.restoring:
		keys = []hk{{key: "", text: m.reasonPrompt("restore " + m.dismissID + ", reason (optional): ")}, {key: "enter", text: "Enter restore"}, {key: "esc", text: "Esc cancel"}}
	case m.dismissing:
		keys = []hk{{key: "", text: m.reasonPrompt("dismiss " + m.dismissID + ", reason: ")}, {key: "enter", text: "Enter dismiss"}, {key: "esc", text: "Esc cancel"}}
	case m.typing:
		keys = []hk{{key: "", text: "type to search the findings"}, {key: "enter", text: "Enter done"}, {key: "esc", text: "Esc clear"}}
	case m.siteTyping:
		keys = []hk{{key: "", text: "type to search: " + m.siteQuery + "▏"}, {key: "enter", text: "Enter done"}, {key: "esc", text: "Esc clear"}}
	case m.inList:
		keys, pos = m.findingsHelp(), m.findWhere()
	default:
		keys = m.mapHelp()
	}
	return m.helpBar(keys, pos, y)
}

// mapHelp is the map's bar: open, n while a cell calls for a look, t on
// what can run again, the Keys page and q; esc leads while it would do
// something (a filter, a zoom, a campaign opened from the home view).
func (m *Model) mapHelp() []hk {
	if m.snap.Home != nil {
		return m.homeHelp()
	}
	var keys []hk
	if esc := m.escHelp(); esc != "" {
		keys = append(keys, hk{key: "esc", text: esc, keep: true})
	}
	keys = append(keys, hk{key: "enter", text: "Enter open", soft: true})
	if m.anyUrgent() {
		keys = append(keys, hk{key: "n", text: m.nextHelp()})
	}
	keys = append(keys, m.retryHelp()...)
	if m.banded() {
		keys = append(keys, m.bandHelp()...)
	}
	return append(keys, keysHelp(), m.quitHelp())
}

// findingsHelp is the findings view's bar.
func (m *Model) findingsHelp() []hk {
	keys := []hk{{key: "tab", text: "Esc or Tab back to the grid", short: "Esc back", keep: true}, m.enterHelp(), {key: "", text: "↑↓ move"}, {key: "", text: "Space/b scroll"}, {key: "f", text: "f flagged only"}, {key: "/", text: "/ search"}, m.quitHelp()}
	if m.expanded != "" && m.grouped() {
		keys[0] = hk{key: "esc", text: "Esc fold", keep: true}
		keys = slices.Insert(keys, 1, hk{key: "tab", text: "Tab back to the grid"})
	}
	// Before f, wherever an open group put its extra items.
	at := slices.IndexFunc(keys, func(k hk) bool { return k.key == "f" })
	if m.canHistory() {
		keys = slices.Insert(keys, at, hk{key: "h", text: "h history"})
	}
	if m.canDismiss() {
		keys = slices.Insert(keys, at, hk{key: "x", text: "x dismiss"})
	}
	if m.canRestore() {
		keys = slices.Insert(keys, at, hk{key: "x", text: "x restore"})
	}
	return withKeys(keys)
}

// helpBar draws items after the note, if any. When the screen is too
// narrow for them all, the soft items go first, from the right (open; a
// unit's scroll keys), then whole items
// from the right, the hold items after the plain ones, keeping the keep
// item (q) the longest; it keeps where each item a click presses is. pos,
// when set, is how far a page is scrolled: it is not a key, so it stands
// at the right end of the bar. "all of it" is the first thing to go; a
// position that says more is out of sight stays while only plain items
// give way to it.
func (m *Model) helpBar(items []hk, pos string, y int) string {
	room := max(m.w-2, 1)
	var b strings.Builder
	b.WriteString(" ")
	x := 1
	if m.note != "" && !m.dismissing && !m.askingRetry { // the prompt needs the line
		n := clip(m.note, room)
		b.WriteString(fg(theme.Idle).Render(n))
		x += lipgloss.Width(n)
	}
	left := room - (x - 1)
	fitted := fitHelp(items, left, x > 1)
	if pos != "" && len(fitted) > 0 {
		// Beside every item when there is room. Else "all of it" goes
		// first, nothing being out of sight; a position that says more is
		// stays, and plain items give way to it, never a kept or held one.
		with := fitHelp(items, left-sepW-lipgloss.Width(pos), x > 1)
		firm := func(its []hk) int {
			n := 0
			for _, it := range its {
				if it.keep || it.hold {
					n++
				}
			}
			return n
		}
		switch {
		case slices.Equal(with, fitted):
		case pos == allOfIt || firm(with) < firm(fitted):
			pos = ""
		default:
			fitted = with
		}
	}
	for _, it := range fitted {
		if x > 1 {
			b.WriteString(fg(theme.Overlay0).Render(helpSep))
			x += lipgloss.Width(helpSep)
		}
		if it.key != "" {
			m.zones = append(m.zones, zone{x0: x, x1: x + lipgloss.Width(it.text), y0: y, y1: y + 1, kind: zKey, key: it.key})
		}
		b.WriteString(helpItem(it.text))
		x += lipgloss.Width(it.text)
	}
	if pos != "" {
		b.WriteString(strings.Repeat(" ", max(m.w-1-lipgloss.Width(pos)-x, sepW)) + fg(theme.Idle).Render(pos))
	}
	return b.String()
}

// lastIndex is the index of the last item f says yes to, -1 for none.
func lastIndex(items []hk, f func(hk) bool) int {
	for i, it := range slices.Backward(items) {
		if f(it) {
			return i
		}
	}
	return -1
}

// helpItem draws an item of the help bar: its key in Subtext0 and what
// it does dim, or all of it dim when it is words, not a key ("its agent
// has ended", a prompt).
func helpItem(text string) string {
	k := helpKey(text)
	return fg(theme.Subtext0).Render(k) + fg(theme.Overlay1).Render(text[len(k):])
}

// helpKey is the key that starts an item's text: its first word, with
// "or" and the word after it ("Esc or Tab"); "" when the first word is a
// plain lower-case word, not a key.
func helpKey(text string) string {
	words := strings.Fields(text)
	if len(words) == 0 || len([]rune(words[0])) > 1 && strings.ToLower(words[0]) == words[0] && isWord(words[0]) {
		return ""
	}
	k, i := words[0], 1
	for i+1 < len(words) && words[i] == "or" {
		k += " or " + words[i+1]
		i += 2
	}
	return k
}

// isWord says w is letters only.
func isWord(w string) bool {
	for _, r := range w {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

// helpWidth is the columns items take on the help bar.
func helpWidth(items []hk) int {
	w := 0
	for i, it := range items {
		if i > 0 {
			w += sepW
		}
		w += lipgloss.Width(it.text)
	}
	return w
}

// fitHelp is the items that fit in room columns, after a note when
// afterNote; see helpBar for what goes first. Before any item goes, those
// with a short text say that.
func fitHelp(items []hk, room int, afterNote bool) []hk {
	items = slices.Clone(items)
	widthOf := func(its []hk) int {
		w := helpWidth(its)
		if afterNote && len(its) > 0 {
			w += sepW
		}
		return w
	}
	width := func() int { return widthOf(items) }
	if width() > room {
		for i, it := range items {
			if it.short != "" {
				items[i].text = it.short
			}
		}
	}
	for len(items) > 0 && width() > room {
		i := lastIndex(items, func(it hk) bool { return it.soft }) // the soft items from the right
		for _, held := range []bool{false, true} {                 // the plain items, then the held ones
			for j := len(items) - 1; i < 0 && j >= 0; j-- {
				if !items[j].keep && items[j].hold == held {
					i = j
				}
			}
		}
		if i < 0 {
			i = len(items) - 1 // only the keep item is left, and it does not fit
		}
		// A keep item that does not fit even without the held ones gives
		// way to them, the way back (the first item) apart: "? keys" after a
		// flash outlasts "q leave grid".
		if items[i].hold && widthOf(slices.Delete(slices.Clone(items), i, i+1)) > room {
			if rest := slices.DeleteFunc(slices.Clone(items), func(it hk) bool { return it.keep && it != items[0] }); widthOf(rest) <= room {
				return rest
			}
		}
		items = slices.Delete(items, i, i+1)
	}
	return items
}
