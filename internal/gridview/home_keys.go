package gridview

// The home's own keys: e shows the campaigns from before this
// session as a second section, or this session's only again; / searches
// the campaigns by name, id and headline and narrows the map to them, Esc
// clearing it. Both are in the map's table, so the Keys page lists them
// and a press where they do nothing says why.

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// homeBinds are the map's binds the home adds or changes: e, and / on
// campaigns in place of findings.
func (m *Model) homeBinds(binds []bind) []bind {
	at := slices.IndexFunc(binds, func(b bind) bool { return slices.Contains(b.keys, "/") })
	binds[at] = key([]string{"/"}, "/", "search the campaigns by name, id or headline", act((*Model).homeSearch)).
		only(func(m *Model) bool { return len(m.snap.Cells) > 0 }, "no campaigns to search")
	earlier := key([]string{"e"}, "e", "show the campaigns from before this session too, or this session's only again", ask((*Model).toggleEarlier)).
		only((*Model).hasEarlier, "no earlier campaigns")
	return slices.Insert(binds, at+1, earlier)
}

// hasEarlier says e has campaigns to show or hide.
func (m *Model) hasEarlier() bool {
	h := m.snap.Home
	return h != nil && (h.Earlier > 0 || h.EarlierShown) && is[Earliers](m)
}

// toggleEarlier is e: the source adds or drops the earlier campaigns, and
// the view reads it again.
func (m *Model) toggleEarlier() tea.Cmd {
	e, ok := m.src.(Earliers)
	if !ok || m.snap.Home == nil {
		return nil
	}
	m.snap.Home.EarlierShown = !m.snap.Home.EarlierShown
	e.ShowEarlier(m.snap.Home.EarlierShown)
	return m.fetch()
}

// homeSearch is / on the home: what is typed next narrows the map.
func (m *Model) homeSearch() { m.siteTyping = true }

// siteKey takes a key typed into the home's search.
func (m *Model) siteKey(k string) {
	switch k {
	case "enter":
		m.siteTyping = false
	case "esc":
		m.siteTyping, m.siteQuery = false, ""
	case "backspace":
		if r := []rune(m.siteQuery); len(r) > 0 {
			m.siteQuery = string(r[:len(r)-1])
		}
	case "space":
		m.siteQuery += " "
	default:
		if r := []rune(k); len(r) == 1 {
			m.siteQuery += k
		}
	}
	m.cursor = 0
	m.clamp()
}

// matches says the home's search lets c through: its name, id or
// headline holds the query, in any case.
func (m *Model) matches(c Cell) bool {
	if m.siteQuery == "" {
		return true
	}
	q := strings.ToLower(m.siteQuery)
	text := c.ID + "\x00" + c.label()
	if c.Site != nil {
		text += "\x00" + c.Site.Headline
	}
	return strings.Contains(strings.ToLower(text), q)
}

// homeHelp is the home's bar: on an empty home the few keys that do
// something there; else move, open, n while a campaign calls for a look,
// the numbered list, e, / and the Keys page.
func (m *Model) homeHelp() []hk {
	if len(m.snap.Cells) == 0 {
		var keys []hk
		switch {
		case m.hasEarlier():
			keys = append(keys, hk{key: "e", text: "e earlier"})
		case len(m.snap.Accounts) > 0:
			keys = append(keys, hk{key: "A", text: "A accounts"}, hk{key: "g", text: "g what's new"})
		default:
			keys = append(keys, hk{key: "g", text: "g what's new"})
		}
		return append(keys, keysHelp(), m.quitHelp())
	}
	var keys []hk
	if esc := m.escHelp(); esc != "" {
		keys = append(keys, hk{key: "esc", text: esc, keep: true})
	}
	move := "←→↑↓ move"
	switch lay := m.layout(); {
	case lay.Cols == 1:
		move = "↑↓ move"
	case lay.Rows == 1:
		move = "←→ move"
	}
	// Narrow, the moves, e and / go first: Enter and n say the most.
	keys = append(keys, hk{text: move, soft: true}, hk{key: "enter", text: "Enter open"})
	if m.anyUrgent() {
		keys = append(keys, hk{key: "n", text: "n next ✖ ●"})
	}
	if n := m.numberedCount(); n > 0 {
		keys = append(keys, hk{key: "1", text: strings.TrimSuffix("1-"+digits[n-1], "-1")})
	}
	switch {
	case m.hasEarlier() && m.snap.Home.EarlierShown:
		keys = append(keys, hk{key: "e", text: "e this session only", soft: true})
	case m.hasEarlier():
		keys = append(keys, hk{key: "e", text: "e earlier", soft: true})
	}
	keys = append(keys, hk{key: "/", text: "/ search", soft: true})
	return append(keys, keysHelp(), m.quitHelp())
}
