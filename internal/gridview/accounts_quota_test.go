package gridview

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/theme"
)

// quotaAt is the quota fixtures' clock: Monday 7 December 2026, 15:00.
var quotaAt = time.Date(2026, 12, 7, 15, 0, 0, 0, time.Local)

var (
	at1606  = quotaAt.Add(66 * time.Minute)
	at1805  = quotaAt.Add(3*time.Hour + 5*time.Minute)
	thu0900 = time.Date(2026, 12, 10, 9, 0, 0, 0, time.Local)
)

// acct is an ok account of kind running n cells (cap limit, 0 for none).
func acct(name, kind string, n, limit int) accounts.Entry {
	e := accounts.Entry{Status: accounts.Status{Name: name, Kind: kind, Running: n, Max: limit, State: accounts.StateOK}}
	if kind == accounts.APIKey {
		e.Spend = &accounts.Spend{Today: 12.40, Week: 133.27}
	}
	return e
}

// readAgo is e with a reading taken age ago holding ws.
func readAgo(e accounts.Entry, age time.Duration, ws ...accounts.Window) accounts.Entry {
	at := quotaAt.Add(-age)
	for i := range ws {
		if ws[i].At.IsZero() {
			ws[i].At = at
		}
	}
	e.Quota = &accounts.Quota{Reading: accounts.Reading{At: at, Windows: ws}}
	return e
}

func hour5(used float64) accounts.Window {
	return accounts.Window{Name: accounts.FiveHour, Used: used, Resets: at1606}
}

func week(used float64) accounts.Window {
	return accounts.Window{Name: accounts.Week, Used: used, Resets: thu0900}
}

// resting is e resting on its usage limit until 18:05.
func resting(e accounts.Entry) accounts.Entry {
	e.State, e.Until = accounts.StateResting, at1805
	e.Reason, e.Fix = "it reached its usage limit", "lattice accounts unpark "+e.Name+" lets it run before then"
	return e
}

// parked is e parked on a failed sign-in.
func parked(e accounts.Entry) accounts.Entry {
	e.State, e.Until = accounts.StateParked, quotaAt.Add(accounts.AuthPark)
	e.Reason, e.Fix = "its sign-in failed", "lattice accounts add "+e.Name+" signs it in again"
	return e
}

// The fixtures: one account of each kind, read or not.
var (
	subMe    = readAgo(acct("me", accounts.OAuth, 12, 20), 3*time.Minute, hour5(0.42), week(0.71))
	subWeek  = readAgo(acct("sub2", accounts.OAuth, 3, 0), 3*time.Minute, week(0.92))
	subNever = acct("sub3", accounts.OAuth, 0, 0)
	apiKey   = acct("key", accounts.APIKey, 2, 0)
	chatGPT  = readAgo(acct("plus", accounts.ChatGPT, 1, 10), 90*time.Second, hour5(0.03), week(0))
	openAI   = acct("okey", accounts.OpenAIKey, 0, 0)
	machine  = accounts.Entry{Status: accounts.Status{Name: accounts.ThisMachine, Kind: accounts.Machine, State: accounts.StateOK}}
)

func quotaModelOn(t *testing.T, src Source, w int, s Snapshot) *Model {
	t.Helper()
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: w, Height: 40}, snapMsg{s: s})
	return m
}

func quotaSnapshot(es ...accounts.Entry) Snapshot {
	s := runningSnapshot()
	s.Taken, s.Accounts = quotaAt, es
	return s
}

func quotaModel(t *testing.T, w int, es ...accounts.Entry) *Model {
	t.Helper()
	s := quotaSnapshot(es...)
	return quotaModelOn(t, &fakeSource{snap: s}, w, s)
}

// pageOf is the open accounts page as text, without the page's two
// columns of gutter, so a block reads as the design draws it.
func pageOf(t *testing.T, m *Model) string {
	t.Helper()
	if !m.acctOpen {
		t.Fatal("the accounts page is not open")
	}
	var out []string
	for l := range strings.SplitSeq(ansi.Strip(m.View()), "\n") {
		out = append(out, strings.TrimRight(strings.TrimPrefix(l, "  "), " "))
	}
	return strings.Join(out, "\n")
}

var widths = []int{80, 120, 200}

// One account is named, with its cells and, when it can run cells and was
// read, its tightest window; nothing for one never read, an API key, or an
// account whose state already says why it runs nothing. The key that
// opens the page closes the line, at 80, 120 and 200 columns.
func TestAccountsLineShowsQuota(t *testing.T) {
	passed := accounts.Window{Name: accounts.FiveHour, Used: 0.95, Resets: quotaAt.Add(-time.Hour)}
	for _, tc := range []struct {
		name string
		es   []accounts.Entry
		want string
	}{
		{"no accounts: this machine, never read", []accounts.Entry{machine}, " accounts  ● this machine"},
		{"no accounts: this machine, read", []accounts.Entry{readAgo(machine, time.Minute, week(0.07))}, " accounts  ● this machine, week 7% used"},
		{"one Claude subscription", []accounts.Entry{subMe}, " accounts  ● me 12/20, week 71% used"},
		{"one Claude API key", []accounts.Entry{apiKey}, " accounts  ● key 2"},
		{"one ChatGPT login", []accounts.Entry{chatGPT}, " accounts  ● plus 1/10, 5-hour 3% used"},
		{"one OpenAI key", []accounts.Entry{openAI}, " accounts  ● okey 0"},
		{"used up while it may still run", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), time.Minute, hour5(1), week(0.5))}, " accounts  ● me 1, 5-hour used up"},
		{"99.6% is used up, never 100% used", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), time.Minute, week(0.996))}, " accounts  ● me 1, week used up"},
		{"refused by its tool", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), time.Minute, accounts.Window{Name: accounts.Week, Used: 0.4, Status: accounts.Rejected, Resets: thu0900})}, " accounts  ● me 1, week used up"},
		{"resting with a reading: its state says it", []accounts.Entry{resting(readAgo(acct("me", accounts.OAuth, 0, 0), time.Minute, hour5(1)))}, " accounts  ○ me resting until 18:05"},
		{"parked with a reading", []accounts.Entry{parked(readAgo(acct("me", accounts.OAuth, 0, 0), time.Minute, week(0.92)))}, " accounts  ✖ me parked"},
		{"a window whose reset has passed is not its stale share", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), 2*time.Hour, passed, week(0.30))}, " accounts  ● me 1, week 30% used"},
		{"only a passed window: nothing to say", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), 2*time.Hour, passed)}, " accounts  ● me 1"},
		{"a reading older than a day still counts while its reset is ahead", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), 50*time.Hour, week(0.88))}, " accounts  ● me 1, week 88% used"},
		{"a tool that reported no quota", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), time.Minute)}, " accounts  ● me 1"},
	} {
		for _, w := range widths {
			if got := acctLineOf(t, quotaModel(t, w, tc.es...)); got != tc.want+"   A details" {
				t.Errorf("%s at %d: line %q, want %q", tc.name, w, got, tc.want+"   A details")
			}
		}
	}
}

// Several accounts are counted, and one is named only when it calls for a
// look: parked, resting, local only, slowed, or with a window at 80% or
// more. The named ones come first, the worst first, then the count of the
// rest, which never includes a named one. When all are fine the count
// says which is used the most, if any was read.
func TestAccountsLineNamesOnlyWhatCallsForALook(t *testing.T) {
	never := func(e accounts.Entry) accounts.Entry { e.Quota = nil; return e }
	ten := func(change func(i int, e accounts.Entry) accounts.Entry) []accounts.Entry {
		var es []accounts.Entry
		for i := 1; i <= 10; i++ {
			es = append(es, change(i, readAgo(acct(fmt.Sprintf("acct%d", i), accounts.OAuth, 3, 0), time.Minute, week(0.20))))
		}
		return es
	}
	slowed := acct("slow", accounts.OAuth, 3, 0)
	slowed.State = accounts.StateSlowed
	local := acct("old", accounts.ChatGPT, 0, 0)
	local.State = accounts.StateLocal
	for _, tc := range []struct {
		name string
		es   []accounts.Entry
		want string
	}{
		{"all four kinds, all fine", []accounts.Entry{apiKey, subMe, openAI, chatGPT},
			" accounts  ● 4 ok, most used: me, week 71% used   A details"},
		{"all fine, none read yet", []accounts.Entry{apiKey, never(subMe), openAI, never(chatGPT)},
			" accounts  ● 4 ok   A details"},
		{"three subscriptions, one at 92%", []accounts.Entry{subMe, subWeek, subNever},
			" accounts  ● sub2 3, week 92% used  ● 2 ok   A details"},
		{"ten: one resting, one at 92%", ten(func(i int, e accounts.Entry) accounts.Entry {
			switch i {
			case 4:
				return readAgo(acct("acct4", accounts.OAuth, 3, 0), time.Minute, week(0.92))
			case 7:
				return resting(acct("acct7", accounts.OAuth, 0, 0))
			}
			return e
		}), " accounts  ○ acct7 resting until 18:05  ● acct4 3, week 92% used  ● 8 ok   A details"},
		{"the worst first: parked, resting, local only, slowed, then the fullest window",
			[]accounts.Entry{subMe, readAgo(acct("a80", accounts.OAuth, 1, 0), time.Minute, week(0.80)), subWeek, slowed, local, resting(acct("rest", accounts.OAuth, 0, 0)), parked(acct("park", accounts.OAuth, 0, 0))},
			" accounts  ✖ park parked  ○ rest resting until 18:05  ⌂ old 0 local only  ◐ slow 3 slowed  ● sub2 3, week 92% used  ● a80 1, week 80% used  ● 1 ok   A details"},
		{"every account named: no count", []accounts.Entry{subWeek, resting(acct("rest", accounts.OAuth, 0, 0))},
			" accounts  ○ rest resting until 18:05  ● sub2 3, week 92% used   A details"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := acctLineOf(t, quotaModel(t, 200, tc.es...)); got != tc.want {
				t.Errorf("line\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}

// When the line does not fit it drops "most used", then "A details", then
// names one account fewer at a time, the worst kept, the others counted
// by state (those near their limit apart from the ok ones); the last name
// outlasts the ok count; then the counts alone, which go whole from the
// end with one … for them, the ok ones first. One account keeps its
// reading and its name longer than "A details". The line never wraps,
// never passes the pane's width and never cuts through a word.
func TestAccountsLineNarrows(t *testing.T) {
	mixed := []accounts.Entry{
		subMe,
		readAgo(acct("acct2", accounts.OAuth, 3, 0), time.Minute, hour5(0.85), week(0.92)),
		readAgo(acct("acct3", accounts.OAuth, 0, 0), time.Minute, hour5(0.10)),
		resting(acct("acct4", accounts.OAuth, 0, 0)),
		parked(acct("acct5", accounts.OAuth, 0, 0)),
	}
	fine := []accounts.Entry{apiKey, subMe, openAI, chatGPT}
	one := []accounts.Entry{readAgo(acct("research", accounts.OAuth, 12, 20), time.Minute, week(0.71))}
	wide := func(s string) int { return lipgloss.Width(s) + 1 } // the narrowest pane s fits
	for _, tc := range []struct {
		name  string
		es    []accounts.Entry
		forms []string // from the widest to the narrowest
	}{
		{"named accounts", mixed, []string{
			" accounts  ✖ acct5 parked  ○ acct4 resting until 18:05  ● acct2 3, week 92% used  ● 2 ok   A details",
			" accounts  ✖ acct5 parked  ○ acct4 resting until 18:05  ● acct2 3, week 92% used  ● 2 ok",
			" accounts  ✖ acct5 parked  ○ acct4 resting until 18:05  ● 1 near its limit  ● 2 ok",
			" accounts  ✖ acct5 parked  ○ 1 resting  ● 1 near its limit  ● 2 ok   A details",
			" accounts  ✖ acct5 parked  ○ 1 resting  ● 1 near its limit  ● 2 ok",
			" accounts  ✖ acct5 parked  ○ 1 resting  ● 1 near its limit  …",
			" accounts  ✖ 1 parked  ○ 1 resting  ● 1 near its limit  …",
			" accounts  ✖ 1 parked  ○ 1 resting  …",
			" accounts  ✖ 1 parked  …",
			" accounts  …",
		}},
		{"all fine", fine, []string{
			" accounts  ● 4 ok, most used: me, week 71% used   A details",
			" accounts  ● 4 ok   A details",
			" accounts  ● 4 ok",
			" accounts  …",
		}},
		{"one account", one, []string{
			" accounts  ● research 12/20, week 71% used   A details",
			" accounts  ● research 12/20, week 71% used",
			" accounts  ● research 12/20   A details",
			" accounts  ● research 12/20",
			" accounts  ● 1 ok",
			" accounts  …",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, form := range tc.forms {
				for _, w := range []int{wide(form), wide(form) + 1} {
					if got := acctLineOf(t, quotaModel(t, w, tc.es...)); got != form && w < wide(tc.forms[max(i-1, 0)]) {
						t.Errorf("form %d at %d columns: line %q, want %q", i, w, got, form)
					}
				}
				if i+1 < len(tc.forms) {
					if got := acctLineOf(t, quotaModel(t, wide(form)-1, tc.es...)); got != tc.forms[i+1] {
						t.Errorf("a column under form %d (%d columns): line %q, want %q", i, wide(form)-1, got, tc.forms[i+1])
					}
				}
			}
			for w := 13; w <= 200; w++ {
				m := quotaModel(t, w, tc.es...)
				line := acctLineOf(t, m)
				if lipgloss.Width(line) > w-1 || strings.Count(ansi.Strip(m.View()), " accounts  ") != 1 {
					t.Fatalf("at %d the line is %d wide or wraps: %q", w, lipgloss.Width(line), line)
				}
				if !slices.Contains(tc.forms, line) {
					t.Fatalf("at %d the line cuts through an item: %q", w, line)
				}
			}
		})
	}
}

// Ten accounts on a 100-column pane: the resting one and the one at 92%
// by name, the rest counted; the page lists all ten.
func TestTenAccountsOnAHundredColumns(t *testing.T) {
	var es, calm []accounts.Entry
	for i := 1; i <= 10; i++ {
		e := readAgo(acct(fmt.Sprintf("acct%d", i), accounts.OAuth, 3, 0), time.Minute, week(0.20))
		if i == 10 {
			e = resting(e)
		}
		calm = append(calm, e)
		if i == 4 {
			e = readAgo(acct("acct4", accounts.OAuth, 3, 0), time.Minute, week(0.92))
		}
		es = append(es, e)
	}
	if got := acctLineOf(t, quotaModel(t, 100, es...)); got != " accounts  ○ acct10 3 resting until 18:05  ● acct4 3, week 92% used  ● 8 ok   A details" {
		t.Errorf("ten accounts at 100: %q", got)
	}
	if got := acctLineOf(t, quotaModel(t, 100, calm...)); got != " accounts  ○ acct10 3 resting until 18:05  ● 9 ok   A details" {
		t.Errorf("ten calm accounts at 100: %q", got)
	}
	m := quotaModel(t, 100, es...)
	m.key("A")
	page := pageOf(t, m)
	m.acctScroll(1 << 20)
	page += pageOf(t, m)
	for i := 1; i <= 10; i++ {
		if want := fmt.Sprintf(" acct%d · Claude subscription · ", i); !strings.Contains(page, want) {
			t.Errorf("the page of ten lacks %q:\n%s", want, page)
		}
	}
	if !strings.Contains(page, "    week  ██████████████████░░  92% used, resets Thu 09:00") {
		t.Errorf("the page of ten lacks acct4's bar:\n%s", page)
	}
}

// The quota's colours: the secondary text colour under 80% (never the
// account's green), Waiting from 80% and for "used up"; on the page a
// reading over an hour old is dim.
func TestQuotaColours(t *testing.T) {
	fresh := quotaAt.Add(-3 * time.Minute)
	for _, tc := range []struct {
		name string
		w    accounts.Window
		line string
		page string
	}{
		{"under 80%", accounts.Window{Used: 0.71, At: fresh}, theme.Subtext0, theme.Subtext0},
		{"79.4% reads as 79%", accounts.Window{Used: 0.794, At: fresh}, theme.Subtext0, theme.Subtext0},
		{"from 80%", accounts.Window{Used: 0.80, At: fresh}, theme.Waiting, theme.Waiting},
		{"used up", accounts.Window{Used: 1, At: fresh}, theme.Waiting, theme.Waiting},
		{"refused", accounts.Window{Used: 0.2, Status: accounts.Rejected, At: fresh}, theme.Waiting, theme.Waiting},
		{"an hour old, still not dim", accounts.Window{Used: 0.92, At: quotaAt.Add(-time.Hour)}, theme.Waiting, theme.Waiting},
		{"over an hour old: dim on the page", accounts.Window{Used: 0.92, At: quotaAt.Add(-61 * time.Minute)}, theme.Waiting, theme.Idle},
		{"over a day old", accounts.Window{Used: 0.30, At: quotaAt.Add(-50 * time.Hour)}, theme.Subtext0, theme.Idle},
	} {
		if got := quotaColor(tc.w); got != tc.line {
			t.Errorf("%s: on the line %s, want %s", tc.name, got, tc.line)
		}
		if got := rowColor(tc.w, quotaAt); got != tc.page {
			t.Errorf("%s: on the page %s, want %s", tc.name, got, tc.page)
		}
	}
	if theme.Subtext0 == theme.Working || theme.Waiting == theme.Error {
		t.Error("the quota's colours must not be the account's green or the parked red")
	}
}

func TestBarCells(t *testing.T) {
	for level, want := range map[float64][2]int{0: {0, 0}, 0.004: {1, 1}, 0.03: {1, 1}, 0.42: {8, 4}, 0.71: {14, 7}, 0.92: {18, 9}, 0.99: {20, 10}, 1: {20, 10}} {
		if got := [2]int{barCells(level, quotaBarW), barCells(level, quotaBarShort)}; got != want {
			t.Errorf("barCells(%v) = %v of 20 and of 10, want %v", level, got, want)
		}
	}
}

// The dashboard's own widths (it is 45% of the terminal: 54 to 110
// columns), with ten accounts of which one is at 92%, one resting and one
// parked, and with the four kinds all fine: whole items only, the worst
// first, no account counted twice.
func TestAccountsLineOnTheDashboardsWidths(t *testing.T) {
	var ten []accounts.Entry
	for i := 1; i <= 10; i++ {
		e := readAgo(acct(fmt.Sprintf("acct%d", i), accounts.OAuth, 3, 0), time.Minute, week(0.20))
		switch i {
		case 4:
			e = readAgo(acct("acct4", accounts.OAuth, 3, 0), time.Minute, week(0.92))
		case 7:
			e = parked(acct("acct7", accounts.OAuth, 0, 0))
		case 10:
			e = resting(acct("acct10", accounts.OAuth, 0, 0))
		}
		ten = append(ten, e)
	}
	fine := []accounts.Entry{apiKey, subMe, openAI, chatGPT}
	const (
		named = " accounts  ✖ acct7 parked  ○ acct10 resting until 18:05  ● acct4 3, week 92% used  ● 7 ok"
		most  = " accounts  ● 4 ok, most used: me, week 71% used   A details"
	)
	for _, tc := range []struct {
		w    int
		es   []accounts.Entry
		want string
	}{
		{200, ten, named + "   A details"},
		{160, ten, named + "   A details"},
		{120, ten, named + "   A details"},
		{90, ten, named},
		{76, ten, " accounts  ✖ acct7 parked  ○ 1 resting  ● 1 near its limit  ● 7 ok"},
		{64, ten, " accounts  ✖ acct7 parked  ○ 1 resting  ● 1 near its limit  …"},
		{60, ten, " accounts  ✖ 1 parked  ○ 1 resting  ● 1 near its limit  …"},
		{54, ten, " accounts  ✖ 1 parked  ○ 1 resting  …"},
		{30, ten, " accounts  ✖ 1 parked  …"},
		{200, fine, most},
		{90, fine, most},
		{76, fine, most},
		{60, fine, most},
		{54, fine, " accounts  ● 4 ok   A details"},
	} {
		if got := acctLineOf(t, quotaModel(t, tc.w, tc.es...)); got != tc.want {
			t.Errorf("at %d: line %q, want %q", tc.w, got, tc.want)
		}
	}
}

// nearCount matches the count of accounts near their limit.
var nearCount = regexp.MustCompile(`\d+ near its limit`)

// An account the line no longer names is never hidden inside "N ok" when
// it is at 80% or more: it is counted apart, "near its limit", in the
// Waiting colour, a used-up one too. Before the line falls back to counts
// alone it names as many of the accounts that call for a look as fit, the
// worst first, and "A details" goes before a name or a count does. Ten
// accounts and three, of which one rests and one is at 92%, at the
// dashboard's widths.
func TestAccountsLineKeepsTheWarningWhenCounted(t *testing.T) {
	var ten []accounts.Entry
	for i := 1; i <= 10; i++ {
		e := readAgo(acct(fmt.Sprintf("acct%d", i), accounts.OAuth, 3, 0), time.Minute, week(0.20))
		switch i {
		case 4:
			e = readAgo(acct("acct4", accounts.OAuth, 3, 0), time.Minute, week(0.92))
		case 7:
			e = resting(acct("acct7", accounts.OAuth, 0, 0))
		}
		ten = append(ten, e)
	}
	three := []accounts.Entry{subMe, resting(acct("acct7", accounts.OAuth, 0, 0)), readAgo(acct("acct4", accounts.OAuth, 3, 0), time.Minute, week(0.92))}
	usedUp := []accounts.Entry{subMe, subWeek, readAgo(acct("full", accounts.OAuth, 1, 0), time.Minute, hour5(1)), resting(acct("acct7", accounts.OAuth, 0, 0))}
	for _, tc := range []struct {
		name string
		es   []accounts.Entry
		w    int
		want string
	}{
		{"ten", ten, 54, " accounts  ○ 1 resting  ● 1 near its limit  ● 8 ok"},
		{"ten", ten, 60, " accounts  ○ 1 resting  ● 1 near its limit  ● 8 ok"},
		{"ten", ten, 64, " accounts  ○ acct7 resting until 18:05  ● 1 near its limit  …"},
		{"ten", ten, 70, " accounts  ○ acct7 resting until 18:05  ● 1 near its limit  ● 8 ok"},
		{"ten", ten, 76, " accounts  ○ acct7 resting until 18:05  ● acct4 3, week 92% used  ● 8 ok"},
		{"ten", ten, 90, " accounts  ○ acct7 resting until 18:05  ● acct4 3, week 92% used  ● 8 ok   A details"},
		{"three", three, 54, " accounts  ○ 1 resting  ● 1 near its limit  ● 1 ok"},
		{"three", three, 60, " accounts  ○ 1 resting  ● 1 near its limit  ● 1 ok"},
		{"three", three, 64, " accounts  ○ acct7 resting until 18:05  ● 1 near its limit  …"},
		{"three", three, 70, " accounts  ○ acct7 resting until 18:05  ● 1 near its limit  ● 1 ok"},
		{"three", three, 90, " accounts  ○ acct7 resting until 18:05  ● acct4 3, week 92% used  ● 1 ok   A details"},
		{"a used-up one counts as near its limit", usedUp, 60, " accounts  ○ 1 resting  ● 2 near its limit  ● 1 ok"},
		{"the ok count goes before the warning", ten, 50, " accounts  ○ 1 resting  ● 1 near its limit  …"},
		{"the warning before what needs the user", ten, 44, " accounts  ○ 1 resting  …"},
	} {
		m := quotaModel(t, tc.w, tc.es...)
		if got := acctLineOf(t, m); got != tc.want {
			t.Errorf("%s at %d: line %q, want %q", tc.name, tc.w, got, tc.want)
		}
		if near := nearCount.FindString(tc.want); near != "" && !strings.Contains(m.View(), fg(theme.Waiting).Render(near)) {
			t.Errorf("%s at %d: %q is not in the Waiting colour", tc.name, tc.w, near)
		}
	}
}
