package gridview

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// placed is a view in each place the Keys page opens from.
func placed(t *testing.T, w int) map[place]*Model {
	t.Helper()
	return placedOn(t, w, false)
}

// placedAll is placed over a source every key works on.
func placedAll(t *testing.T, w int) map[place]*Model {
	t.Helper()
	return placedOn(t, w, true)
}

func placedOn(t *testing.T, w int, every bool) map[place]*Model {
	t.Helper()
	open := map[place]func(m *Model){
		onMap:      func(*Model) {},
		onFindings: func(m *Model) { send(t, m, "tab") },
		onUnit: func(m *Model) {
			m.openCell("u-01")
			update(t, m, detailMsg{cell: "u-01", d: Detail{Lines: []string{"done, attempt 1"}, Live: true, Agent: "c-u-01-1"}})
		},
		onReport:   func(m *Model) { m.reader = &reader{title: "Report", text: "the report", key: "R"} },
		onAccounts: func(m *Model) { send(t, m, "A") },
	}
	out := map[place]*Model{}
	for p, f := range open {
		s := tidySnapshot()
		s.Rules = []string{"units overtime at 2h", "stopped at 3h", "pauses when reflect-* fails"}
		s.Report = "the report's headline"
		m := tidyModel(t, s, w)
		if every {
			m.src = &everySource{fakeSource{snap: s}}
		}
		f(m)
		if m.place() != p {
			t.Fatalf("the fixture for place %d is in place %d", p, m.place())
		}
		out[p] = m
	}
	return out
}

// everySource is a campaign's source as the keys see it: it can run units
// again, has a report, dismisses findings and tells their history.
type everySource struct{ fakeSource }

func (everySource) Retry(context.Context, []string, string) (string, error) { return "", nil }
func (everySource) Report(context.Context) (string, error)                  { return "the report", nil }
func (everySource) Dismiss(context.Context, string, string) (string, error) {
	return "", nil
}
func (everySource) History(context.Context, string) ([]string, error) { return nil, nil }

// shown is how the Keys page names a key Bubble Tea reports.
func shown(key string) string {
	if strings.Contains("123456", key) {
		return "1"
	}
	names := map[string]string{"left": "←", "right": "→", "up": "↑", "down": "↓", "enter": "Enter", "pgdown": "PgDn", "pgup": "PgUp",
		" ": "Space", "space": "Space", "tab": "Tab", "esc": "Esc", "ctrl+c": "Ctrl-C", "home": "Home", "end": "End"}
	if n, ok := names[key]; ok {
		return n
	}
	return key
}

// flat is text with every run of blanks one space, so a wrapped phrase
// reads whole.
func flat(s string) string { return strings.Join(strings.Fields(s), " ") }

// The dispatch tables are the keys: every bind of every place
// says which keys it takes, shows each of them, says what they do in
// plain words and runs something, and no key is bound twice in a place.
// The Keys page of a place lists every bind of its table, so a key added
// to a table cannot be left off the page.
func TestEveryKeyOfTheTablesIsOnTheKeysPage(t *testing.T) {
	// The keys each place took before the tables, which must stay bound.
	always := map[place]string{
		onMap:      "left right up down h j k l enter n 1 2 3 4 5 6 t tab f / A R r esc ? q ctrl+c",
		onFindings: "up down k j pgup pgdown home end g G space b enter f / x h A R r tab esc ? q ctrl+c",
		onUnit:     "up down k j pgup pgdown space b home end g G p a R r esc ? q ctrl+c",
		onReport:   "up down k j pgup pgdown space b home end g G esc q R ? ctrl+c",
		onAccounts: "up down k j pgup pgdown space b home end g G r esc q A ? ctrl+c",
		onKeys:     "up down k j pgup pgdown space b home end g G esc q ? ctrl+c",
	}
	for p, m := range placedAll(t, 120) {
		t.Run(fmt.Sprint(p), func(t *testing.T) {
			send(t, m, "?")
			if !m.keysOpen || m.place() != onKeys || m.under() != p {
				t.Fatalf("? did not open the Keys page over place %d", p)
			}
			page := flat(ansi.Strip(strings.Join(m.keysLines(), "\n")))
			for _, tbl := range []place{p, onKeys} {
				seen := map[string]string{}
				for _, b := range m.binds(tbl) {
					if len(b.keys) == 0 || b.show == "" || b.does == "" || b.run == nil {
						t.Fatalf("an unfinished bind in place %d: %+v", tbl, b)
					}
					for _, k := range b.keys {
						if other, dup := seen[k]; dup {
							t.Errorf("place %d binds %q twice: %q and %q", tbl, k, other, b.does)
						}
						seen[k] = b.does
						if !strings.Contains(b.show, shown(k)) {
							t.Errorf("place %d: %q does not show its key %q (as %q)", tbl, b.show, k, shown(k))
						}
					}
					if strings.Contains(b.does, "·") || strings.Contains(b.does, "ADR") {
						t.Errorf("%q is not plain words", b.does)
					}
					if tbl == p && b.works(m) && !strings.Contains(page, flat(b.show)+" "+flat(b.does)) {
						t.Errorf("the Keys page of place %d lacks %q %q:\n%s", p, b.show, b.does, page)
					}
				}
				for k := range strings.FieldsSeq(always[tbl]) {
					if _, ok := seen[k]; !ok {
						t.Errorf("place %d no longer takes %q", tbl, k)
					}
					if _, ok := seen[" "]; k == "space" && !ok { // the space bar, as some terminals report it
						t.Errorf("place %d no longer takes the space bar", tbl)
					}
				}
			}
		})
	}
}

// ? opens the Keys page from every place, and esc, q or ? goes back to
// that place; ctrl+c still leaves. Its help bar and its heading are its
// own, and the wheel scrolls it.
func TestKeysPageOpensAndCloses(t *testing.T) {
	for _, closeKey := range []string{"esc", "q", "?"} {
		for p, m := range placed(t, 60) {
			send(t, m, "?")
			rows := strings.Split(ansi.Strip(m.View()), "\n")
			if rows[0] != " Keys" || len(rows) != 30 || !strings.HasPrefix(rows[29], " Esc back · ↑↓ scroll ") {
				t.Fatalf("place %d: the Keys page is\n%s", p, strings.Join(rows, "\n"))
			}
			for i, r := range rows {
				if lipgloss.Width(r) > 59 {
					t.Errorf("place %d: row %d of the Keys page is %d wide: %q", p, i, lipgloss.Width(r), r)
				}
			}
			calls := 0
			_, cmd := m.key(closeKey)
			if cmd != nil {
				calls++
			}
			if m.keysOpen || m.place() != p || calls != 0 {
				t.Errorf("place %d: %s left the page open (%v), or went to place %d, or ran a command", p, closeKey, m.keysOpen, m.place())
			}
		}
	}
	m := placed(t, 60)[onMap]
	send(t, m, "?")
	if _, cmd := m.key("ctrl+c"); cmd == nil {
		t.Error("ctrl+c on the Keys page does not leave")
	}
	m.h = 8 // a page longer than the screen
	update(t, m, tea.MouseMsg{X: 3, Y: 3, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	if m.keysTop != wheelStep {
		t.Errorf("the wheel scrolled the Keys page to %d, want %d", m.keysTop, wheelStep)
	}
	send(t, m, "g")
	if m.keysTop != 0 {
		t.Errorf("g left the Keys page at %d", m.keysTop)
	}
}

// The Keys page of the map, as drawn: every key that left the help bar is
// on it, and the campaign's rules follow under their heading. The rules
// are no longer in the title.
func TestKeysPageOfTheMap(t *testing.T) {
	m := placedAll(t, 120)[onMap]
	if strings.Contains(ansi.Strip(m.View()), "units overtime at 2h") {
		t.Fatal("the campaign's rules are on the campaign view")
	}
	send(t, m, "?")
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " ")
	}
	want := []string{
		" Keys",
		"",
		"  ←↑↓→ or hjkl  move the cursor",
		"  Enter         open the unit under the cursor, or zoom into a cell that stands for several",
		"  n             jump to the next failed ✖, flagged ★, waiting ● or stalled ⧗ unit",
		"  1             open that line of the numbered list under the map",
		"  t             run a failed unit again, or every unit of the selected line",
		"  Tab           read the list under the map in full",
		"  f             read only the flagged findings",
		"  /             search the findings by unit or text",
		"  A             see every account and how much of its quota is used",
		"  R             read the report",
		"  r             read everything again now",
		"  g             read what's new in lattice",
		"  ?             show this page",
		"  q or Ctrl-C   leave the grid: a menu asks how",
		"",
		"  This campaign's rules",
		"  units overtime at 2h",
		"  stopped at 3h",
		"  pauses when reflect-* fails",
	}
	if got := rows[:len(want)]; !slices.Equal(got, want) {
		t.Errorf("the Keys page\n got %s\nwant %s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// On its own q quits, and a campaign without rules has no heading.
	alone := sizedModel(t, tidySnapshot(), 120, 30)
	send(t, alone, "?")
	page := ansi.Strip(alone.View())
	if !strings.Contains(page, "  q or Ctrl-C   quit") || strings.Contains(page, rulesHead) {
		t.Errorf("on its own, without rules, the Keys page is\n%s", page)
	}
}

// At the dashboard's narrowest the page wraps what a key does beside its
// keys, and cuts nothing.
func TestKeysPageWrapsOnANarrowPane(t *testing.T) {
	m := placed(t, 54)[onMap]
	send(t, m, "?")
	page := ansi.Strip(m.View())
	for i, r := range strings.Split(page, "\n") {
		if lipgloss.Width(r) > 53 || strings.Contains(r, "…") {
			t.Errorf("row %d is %d wide or cut: %q", i, lipgloss.Width(r), r)
		}
	}
	if !strings.Contains(page, "  Enter         open the unit under the cursor, or\n                zoom into a cell that stands for\n                several\n") {
		t.Errorf("what Enter does is not wrapped beside its key:\n%s", page)
	}
}

// While a search, a reason or a retry's note is typed, ? is a typed
// character, not the Keys page.
func TestQuestionMarkIsTypedInAPrompt(t *testing.T) {
	m := placed(t, 120)[onMap]
	send(t, m, "/", "?")
	if m.keysOpen || m.query != "?" {
		t.Errorf("? while searching: page open %v, query %q", m.keysOpen, m.query)
	}
	for name, start := range map[string]func(m *Model){
		"a reason":       func(m *Model) { m.inList, m.dismissing, m.dismissID = true, true, "f0" },
		"a retry's note": func(m *Model) { m.askingRetry, m.retry = true, retryPick{units: []string{"u-46"}, state: Failed} },
	} {
		m := placed(t, 120)[onMap]
		start(m)
		send(t, m, "?")
		if m.keysOpen || m.reason != "?" {
			t.Errorf("? while typing %s: page open %v, typed %q", name, m.keysOpen, m.reason)
		}
	}
}

// barCase is a view showing one of gridview's help bars, the keys that bar
// must hold and, for a page, how far it says it is scrolled.
type barCase struct {
	m         *Model
	keys, pos string
}

// helpBars are the help bars gridview draws, each in a state that shows
// it.
func helpBars(t *testing.T) map[string]barCase {
	t.Helper()
	at := placed(t, 200)
	filtered := tidyModel(t, tidySnapshot(), 200)
	z, _ := filtered.find(t, "legend:"+Failed)
	clickZone(t, filtered, z)
	typing := tidyModel(t, tidySnapshot(), 200)
	send(t, typing, "/", "u")
	dismiss := tidyModel(t, tidySnapshot(), 200)
	dismiss.inList, dismiss.dismissing, dismiss.dismissID = true, true, "f0"
	restore := tidyModel(t, tidySnapshot(), 200)
	restore.inList, restore.dismissing, restore.restoring, restore.dismissID = true, true, true, "f0"
	retry := tidyModel(t, tidySnapshot(), 200)
	retry.askingRetry, retry.retry = true, retryPick{units: []string{"u-46"}, state: Failed}
	group := tidyModel(t, tidySnapshot(), 200)
	group.askingRetry, group.retry = true, retryPick{units: []string{"u-45", "u-46"}, state: Failed}
	keys := tidyModel(t, tidySnapshot(), 200)
	send(t, keys, "?")
	noted := tidyModel(t, tidySnapshot(), 200)
	noted.note = "u-46 queued again"
	return map[string]barCase{
		"the map":             {at[onMap], "Enter open · n next ✖ ★ ● · ? keys · q leave grid", ""},
		"the map, filtered":   {filtered, "Esc show all · Enter open · n next ✖ ★ ● · ? keys · q leave grid", ""},
		"the map with a note": {noted, "u-46 queued again · Enter open · n next ✖ ★ ● · ? keys · q leave grid", ""},
		"the findings":        {at[onFindings], "Esc or Tab back to the grid · Enter open its unit · ↑↓ move · Space/b scroll · f flagged only · / search · q leave grid · ? keys", "all of it"},
		"a unit":              {at[onUnit], "Esc back · p peek · a attach · ↑↓ scroll · g start · G end · q leave grid · ? keys", "all of it"},
		"the report":          {at[onReport], "Esc back · ↑↓ scroll · Space/b page · g start · G end · ? keys", "all of it"},
		"the accounts":        {at[onAccounts], "Esc back · ↑↓ scroll · ? keys", "all of it"},
		"the keys":            {keys, "Esc back · ↑↓ scroll", "all of it"},
		"a search":            {typing, "type to search the findings · Enter done · Esc clear", ""},
		"a dismiss":           {dismiss, "dismiss f0, reason: ▏ · Enter dismiss · Esc cancel", ""},
		"a restore":           {restore, "restore f0, reason (optional): ▏ · Enter restore · Esc cancel", ""},
		"a retry":             {retry, "retry u-46, note (optional): ▏ · Enter retry · Esc cancel", ""},
		"a group's retry":     {group, "retry 2 units that failed the same way, note (optional): ▏ · Enter retry all 2 · Esc cancel", ""},
	}
}

// Every help bar in gridview has a dot between its items, never a wider
// gap, keeping its own items; the bars of the places where ? works end
// with it, the prompts (where ? is typed) and the Keys page do not. How
// far a page is scrolled is not a key: it stands apart at the right end.
func TestHelpBarsPartItemsWithADot(t *testing.T) {
	for name, tc := range helpBars(t) {
		t.Run(name, func(t *testing.T) {
			if keys, _ := barOf(t, tc.m); strings.Contains(keys, "   ") || len(tc.keys) > 0 && strings.Count(keys, " · ") < strings.Count(tc.keys, " · ") {
				t.Errorf("the help bar %q does not part its items with a dot", keys)
			}
			if keys, pos := barOf(t, tc.m); keys != tc.keys || pos != tc.pos {
				t.Errorf("help bar\n got %q with %q at its end\nwant %q with %q", keys, pos, tc.keys, tc.pos)
			}
		})
	}
}

// The bars that keep their own items always end with ? keys, the way to
// every key they leave out: on a narrow pane their plain items go before
// it does, from the right, and only the way back and q outlast it. The
// way back is the first item of its bar and is never dropped: it says
// itself shorter ("esc back") when the bar is narrow, and is the last
// item left. How far the page is scrolled goes first of all.
func TestOtherBarsEndWithKeys(t *testing.T) {
	for _, tc := range []struct {
		p         place
		w         int
		keys, pos string
	}{
		{onFindings, 144, "Esc or Tab back to the grid · Enter open its unit · ↑↓ move · Space/b scroll · f flagged only · / search · q leave grid · ? keys", "all of it"},
		{onFindings, 130, "Esc or Tab back to the grid · Enter open its unit · ↑↓ move · Space/b scroll · f flagged only · / search · q leave grid · ? keys", ""},
		{onFindings, 110, "Esc back · Enter open its unit · ↑↓ move · Space/b scroll · f flagged only · q leave grid · ? keys", ""},
		{onFindings, 80, "Esc back · Enter open its unit · ↑↓ move · q leave grid · ? keys", "all of it"},
		{onFindings, 56, "Esc back · Enter open its unit · q leave grid · ? keys", ""},
		{onFindings, 44, "Esc back · q leave grid · ? keys", ""},
		{onFindings, 30, "Esc back · q leave grid", ""},
		{onFindings, 20, "Esc back · ? keys", ""}, // q does not fit even alone: ? keys outlasts it
		{onUnit, 120, "Esc back · p peek · a attach · ↑↓ scroll · g start · G end · q leave grid · ? keys", "all of it"},
		{onUnit, 92, "Esc back · p peek · a attach · ↑↓ scroll · g start · G end · q leave grid · ? keys", ""},
		{onUnit, 76, "Esc back · p peek · a attach · ↑↓ scroll · g start · q leave grid · ? keys", ""},
		{onUnit, 54, "Esc back · p peek · a attach · q leave grid · ? keys", ""},
		{onUnit, 32, "Esc back · a attach · ? keys", ""}, // the agent page at 80x24 keeps a attach
		{onReport, 90, "Esc back · ↑↓ scroll · Space/b page · g start · G end · ? keys", "all of it"},
		{onReport, 70, "Esc back · ↑↓ scroll · Space/b page · g start · G end · ? keys", ""},
		{onReport, 54, "Esc back · ↑↓ scroll · Space/b page · ? keys", ""},
		{onReport, 24, "Esc back · ? keys", ""},
		{onAccounts, 54, "Esc back · ↑↓ scroll · ? keys", "all of it"},
		{onAccounts, 40, "Esc back · ↑↓ scroll · ? keys", ""},
		{onAccounts, 24, "Esc back · ? keys", ""},
	} {
		if keys, pos := barOf(t, placed(t, tc.w)[tc.p]); keys != tc.keys || pos != tc.pos {
			t.Errorf("place %d at %d columns: help bar %q with %q at its end, want %q with %q", tc.p, tc.w, keys, pos, tc.keys, tc.pos)
		}
	}
	m := placed(t, 54)[onFindings]
	clickZone(t, m, zoneOf(t, m, zKey, 0, "?"))
	if !m.keysOpen || m.under() != onFindings {
		t.Errorf("a click on the findings' ? keys at 54 columns: page open %v over place %d", m.keysOpen, m.under())
	}
}

// The map's contextual items come and go as before, in the same style:
// esc leads while it would do something, t shows on what can run again,
// n only while a cell calls for a look; the keys that left the bar never
// come back.
func TestMapHelpContext(t *testing.T) {
	calm := tidySnapshot()
	calm.Alerts = nil
	for i := range calm.Cells {
		calm.Cells[i].State = Done
	}
	for _, tc := range []struct {
		name string
		make func() *Model
		want string
	}{
		{"nothing calls for a look", func() *Model { return tidyModel(t, calm, 120) }, "Enter open · ? keys · q leave grid"},
		{"an urgent cell", func() *Model { return tidyModel(t, tidySnapshot(), 120) }, "Enter open · n next ✖ ★ ● · ? keys · q leave grid"},
		{"a filter", func() *Model {
			m := tidyModel(t, tidySnapshot(), 120)
			z, _ := m.find(t, "legend:"+Found)
			clickZone(t, m, z)
			return m
		}, "Esc show all · Enter open · n next ✖ ★ ● · ? keys · q leave grid"},
		{"a zoom", func() *Model {
			m := tidyModel(t, tidySnapshot(), 120)
			m.lo, m.hi = 0, 10
			return m
		}, "Esc zoom out · Enter open · ? keys · q leave grid"},
		{"a filter on a pane of 30 columns: the way back stays", func() *Model {
			m := tidyModel(t, tidySnapshot(), 30)
			z, _ := m.find(t, "legend:"+Failed)
			clickZone(t, m, z)
			return m
		}, "Esc show all · q leave grid"},
		{"on a failed unit that can run again", func() *Model {
			s := tidySnapshot()
			m := New(t.Context(), &retrySource{fakeSource: fakeSource{snap: s}})
			update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: s})
			m.cursor = 45
			return m
		}, "Enter open · n next ✖ ★ ● · t retry · ? keys · q quit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bar := lastRow(tc.make().View())
			if bar != tc.want {
				t.Errorf("help bar %q, want %q", bar, tc.want)
			}
			for _, gone := range []string{"1-6", "tab", "f flagged", "/ search", "A accounts", "R report", "r refresh", "move"} {
				if strings.Contains(bar, gone) {
					t.Errorf("%q is back in the help bar %q", gone, bar)
				}
			}
		})
	}
}
