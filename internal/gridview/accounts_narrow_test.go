package gridview

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/accounts"
)

// The dashboard is 45% of the terminal: 54 columns of a 120-column one,
// 72 of 160. There the accounts page shortens its bars to 10 cells when
// that keeps a row on one line, puts words that have no room beside
// either bar under theirs from the bar's column (such a row shortens no
// other), splits a head line after the kind, and cuts nothing: no row
// ends in the middle of a word, and a reset time is never broken.
func TestAccountsPageOnANarrowPane(t *testing.T) {
	want := map[string]map[int]string{
		"four kinds": {
			40: block(
				"● me · Claude subscription",
				"    12 running, cap 20 · ok",
				"    5-hour  ████████░░░░░░░░░░░░",
				"            42% used, resets 16:06",
				"    week    ██████████████░░░░░░",
				"            71% used,",
				"            resets Thu 09:00",
				"    read 3 min ago",
				"",
				"● okey · OpenAI key",
				"    0 running, no cap · ok",
				"    pay as you go",
				"",
				"○ plus · ChatGPT login",
				"    1 running, cap 10",
				"    resting until 18:05",
				"    5-hour  █░░░░░░░░░░░░░░░░░░░",
				"            3% used, resets 16:06",
				"    week    ░░░░░░░░░░░░░░░░░░░░",
				"            0% used,",
				"            resets Thu 09:00",
				"    read 1 min ago"),
			54: block(
				"● key · Claude API key · 2 running, no cap · ok",
				"    pay as you go: $12.40 through lattice today,",
				"    $133.27 in the last 7 days",
				"",
				"● me · Claude subscription",
				"    12 running, cap 20 · ok",
				"    5-hour  ████░░░░░░  42% used, resets 16:06",
				"    week    ███████░░░  71% used, resets Thu 09:00",
				"    read 3 min ago",
				"",
				"● okey · OpenAI key · 0 running, no cap · ok",
				"    pay as you go",
				"",
				"○ plus · ChatGPT login",
				"    1 running, cap 10 · resting until 18:05",
				"    5-hour  █░░░░░░░░░  3% used, resets 16:06",
				"    week    ░░░░░░░░░░  0% used, resets Thu 09:00",
				"    read 1 min ago",
				"    it reached its usage limit",
				"    lattice accounts unpark plus lets it run",
				"    before then"),
			64: block(
				"● me · Claude subscription · 12 running, cap 20 · ok",
				"    5-hour  ████████░░░░░░░░░░░░  42% used, resets 16:06",
				"    week    ██████████████░░░░░░  71% used, resets Thu 09:00",
				"    read 3 min ago",
				"",
				"● okey · OpenAI key · 0 running, no cap · ok",
				"    pay as you go",
				"",
				"○ plus · ChatGPT login",
				"    1 running, cap 10 · resting until 18:05",
				"    5-hour  █░░░░░░░░░░░░░░░░░░░  3% used, resets 16:06"),
			72: block(
				"● key · Claude API key · 2 running, no cap · ok",
				"    pay as you go: $12.40 through lattice today, $133.27 in the last",
				"    7 days",
				"",
				"● me · Claude subscription · 12 running, cap 20 · ok",
				"    5-hour  ████████░░░░░░░░░░░░  42% used, resets 16:06",
				"    week    ██████████████░░░░░░  71% used, resets Thu 09:00",
				"    read 3 min ago",
				"",
				"● okey · OpenAI key · 0 running, no cap · ok",
				"    pay as you go",
				"",
				"○ plus · ChatGPT login · 1 running, cap 10 · resting until 18:05",
				"    5-hour  █░░░░░░░░░░░░░░░░░░░  3% used, resets 16:06",
				"    week    ░░░░░░░░░░░░░░░░░░░░  0% used, resets Thu 09:00",
				"    read 1 min ago",
				"    it reached its usage limit",
				"    lattice accounts unpark plus lets it run before then"),
		},
		"three subscriptions": {
			40: block(
				"● sub2 · Claude subscription",
				"    3 running, no cap · ok",
				"    5-hour  ███████░░░░░░░░░░░░░",
				"            33% used, resets 16:06,",
				"            read 40 min ago",
				"    week    ██████████████████░░",
				"            92% used,",
				"            resets Thu 09:00",
				"    read 3 min ago"),
			54: block(
				"● me · Claude subscription",
				"    12 running, cap 20 · ok",
				"    5-hour  ████░░░░░░  42% used, resets 16:06",
				"    week    ███████░░░  71% used, resets Thu 09:00",
				"    read 3 min ago",
				"",
				"● sub2 · Claude subscription",
				"    3 running, no cap · ok",
				"    5-hour  ███░░░░░░░",
				"            33% used, resets 16:06,",
				"            read 40 min ago",
				"    week    █████████░  92% used, resets Thu 09:00",
				"    read 3 min ago",
				"",
				"● sub3 · Claude subscription",
				"    0 running, no cap · ok",
				"    quota not read yet, r reads it"),
			// One window with an age of its own fits beside neither bar at
			// 64: it goes under its bar, and the others keep 20 cells.
			64: block(
				"● me · Claude subscription · 12 running, cap 20 · ok",
				"    5-hour  ████████░░░░░░░░░░░░  42% used, resets 16:06",
				"    week    ██████████████░░░░░░  71% used, resets Thu 09:00",
				"    read 3 min ago",
				"",
				"● sub2 · Claude subscription · 3 running, no cap · ok",
				"    5-hour  ███████░░░░░░░░░░░░░",
				"            33% used, resets 16:06, read 40 min ago",
				"    week    ██████████████████░░  92% used, resets Thu 09:00",
				"    read 3 min ago"),
			72: block(
				"● me · Claude subscription · 12 running, cap 20 · ok",
				"    5-hour  ████░░░░░░  42% used, resets 16:06",
				"    week    ███████░░░  71% used, resets Thu 09:00",
				"    read 3 min ago",
				"",
				"● sub2 · Claude subscription · 3 running, no cap · ok",
				"    5-hour  ███░░░░░░░  33% used, resets 16:06, read 40 min ago",
				"    week    █████████░  92% used, resets Thu 09:00",
				"    read 3 min ago",
				"",
				"● sub3 · Claude subscription · 0 running, no cap · ok",
				"    quota not read yet, r reads it"),
		},
		// The name column stops at 11: a longer name is clipped, the bars
		// keep their column.
		"long window names": {
			// At 40 the 20-cell bar itself would pass the pane: 10 cells.
			40: block(
				"● odd · Claude subscription",
				"    2 running, cap 5 · ok",
				"    Sonnet week  █████████░",
				"                 85% used,",
				"                 resets Thu 09:00",
				"    seven day …  ██░░░░░░░░",
				"                 20% used,",
				"                 resets Thu 09:00",
				"    read 3 min ago"),
			54: block(
				"● odd · Claude subscription",
				"    2 running, cap 5 · ok",
				"    Sonnet week  █████████████████░░░",
				"                 85% used, resets Thu 09:00",
				"    seven day …  ████░░░░░░░░░░░░░░░░",
				"                 20% used, resets Thu 09:00",
				"    read 3 min ago"),
			64: block(
				"● odd · Claude subscription · 2 running, cap 5 · ok",
				"    Sonnet week  █████████░  85% used, resets Thu 09:00",
				"    seven day …  ██░░░░░░░░  20% used, resets Thu 09:00",
				"    read 3 min ago"),
			72: block(
				"● odd · Claude subscription · 2 running, cap 5 · ok",
				"    Sonnet week  █████████████████░░░  85% used, resets Thu 09:00",
				"    seven day …  ████░░░░░░░░░░░░░░░░  20% used, resets Thu 09:00",
				"    read 3 min ago"),
		},
	}
	for name, es := range narrowFixtures() {
		for _, w := range []int{40, 54, 64, 72} {
			m, _ := quotaReads(t, w, es...)
			m.key("A")
			page := pageOf(t, m)
			if !strings.Contains(page, want[name][w]) {
				t.Errorf("%s at %d: page lacks\n%s\nin\n%s", name, w, want[name][w], strings.TrimRight(page, "\n "))
			}
			for l := range strings.SplitSeq(stripView(m), "\n") {
				if lipgloss.Width(l) > w {
					t.Errorf("%s at %d: a line is %d wide, so the pane would cut it: %q", name, w, lipgloss.Width(l), l)
				}
			}
			for _, cut := range []string{"resets\n", "resets 16\n", "resets Thu\n", "resets Thu 0\n", "use\n", "% u\n", "%\n", "read\n", "min\n"} {
				if strings.Contains(page, cut) {
					t.Errorf("%s at %d: a row is cut at %q:\n%s", name, w, cut, page)
				}
			}
		}
	}
}

// A passed window's sentence wraps under its name's column too.
func TestPassedWindowWrapsOnANarrowPane(t *testing.T) {
	m := quotaModel(t, 54, readAgo(acct("me", accounts.OAuth, 1, 0), 26*time.Hour,
		accounts.Window{Name: accounts.FiveHour, Used: 0.42, Resets: quotaAt.Add(-22*time.Hour - 54*time.Minute)}))
	m.key("A")
	if page, want := pageOf(t, m), block(
		"    5-hour  reset at 16:06 yesterday, not read",
		"            since",
		"    read 1 day ago"); !strings.Contains(page, want) {
		t.Errorf("page lacks\n%s\nin\n%s", want, strings.TrimRight(page, "\n "))
	}
}

// The page's help bar keeps esc back first and the way to every key
// last; the hint to r shortens before anything goes, then goes before how
// to scroll does. How far the page is scrolled is not a key: it stands at
// the right end of the bar and is the first thing to go.
func TestAccountsPageHelpOnANarrowPane(t *testing.T) {
	const long, short = "Esc back · ↑↓ scroll · r read quota again (one short call per account) · ? keys", "Esc back · ↑↓ scroll · r read quota again · ? keys"
	for _, tc := range []struct {
		w         int
		keys, pos string
	}{
		{30, "Esc back · ? keys", ""},
		{54, short, ""},
		{63, short, ""},
		{64, short, "all of it"},
		{80, short, "all of it"},
		{81, long, ""},
		{92, long, ""},
		{93, long, "all of it"},
		{120, long, "all of it"},
	} {
		m, _ := quotaReads(t, tc.w, subMe, apiKey)
		m.key("A")
		if keys, pos := barOf(t, m); keys != tc.keys || pos != tc.pos {
			t.Errorf("at %d the help is %q with %q at its end, want %q with %q", tc.w, keys, pos, tc.keys, tc.pos)
		}
	}
}

// The way to every key the bar leaves out, ? keys, stays in the help bar
// down to the dashboard's 54 columns, in a campaign's view and on home,
// and the accounts line still says the key that opens its page: it goes
// after every plain item, and only q outlasts it.
func TestKeysStaysInTheHelpBar(t *testing.T) {
	home := Snapshot{Title: "This session · since 14:00", State: "idle", Noun: "campaign", Taken: quotaAt, Accounts: []accounts.Entry{subMe},
		Note: "No campaigns yet: ask Claude on the left to start one."}
	campaign := quotaSnapshot(subMe, apiKey)
	for name, s := range map[string]Snapshot{"home": home, "campaign": campaign} {
		for _, w := range []int{54, 64, 80, 200} {
			m := quotaModelOn(t, &fakeSource{snap: s}, w, s)
			lines := strings.Split(strings.TrimRight(stripView(m), "\n"), "\n")
			help := lines[len(lines)-1]
			if !strings.Contains(help, "? keys") || lipgloss.Width(help) > w {
				t.Errorf("%s at %d: the help bar is %q", name, w, help)
			}
			if !strings.HasSuffix(acctLineOf(t, m), "   A details") {
				t.Errorf("%s at %d: the accounts line does not say A: %q", name, w, acctLineOf(t, m))
			}
		}
	}
	// The order of going: soft, plain from the right, held, then keep.
	items := []hk{{text: "Enter open", soft: true}, {text: "Esc show all"}, {text: "n next ✖ ★ ●"}, {text: "t retry"}, keysHelp(), {text: "q quit", keep: true}}
	for room, want := range map[int]string{
		200: "Enter open|Esc show all|n next ✖ ★ ●|t retry|? keys|q quit",
		55:  "Esc show all|n next ✖ ★ ●|t retry|? keys|q quit",
		45:  "Esc show all|n next ✖ ★ ●|? keys|q quit",
		30:  "Esc show all|? keys|q quit",
		20:  "? keys|q quit",
		8:   "q quit",
	} {
		var got []string
		for _, it := range fitHelp(items, room, false) {
			got = append(got, it.text)
		}
		if s := strings.Join(got, "|"); s != want {
			t.Errorf("fitHelp in %d columns: %q, want %q", room, s, want)
		}
	}
}
