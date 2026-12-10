package gridview

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/accounts"
)

// block is lines as the page draws them under one another.
func block(lines ...string) string { return strings.Join(lines, "\n") }

// The accounts page draws, under each account's head line, a bar per
// window, the share and the reset on the same row, and how old the
// reading is; an API key says what lattice spent; an account never read
// says what reads it. Every mix of account kinds, at 80, 120 and 200
// columns, as the design draws it.
func TestAccountsPageShowsQuota(t *testing.T) {
	meBlock := block(
		"● me · Claude subscription · 12 running, cap 20 · ok",
		"    5-hour  ████████░░░░░░░░░░░░  42% used, resets 16:06",
		"    week    ██████████████░░░░░░  71% used, resets Thu 09:00",
		"    read 3 min ago")
	keyBlock := block(
		"● key · Claude API key · 2 running, no cap · ok",
		"    pay as you go: $12.40 through lattice today, $133.27 in the last 7 days")
	plusBlock := block(
		"● plus · ChatGPT login · 1 running, cap 10 · ok",
		"    5-hour  █░░░░░░░░░░░░░░░░░░░  3% used, resets 16:06",
		"    week    ░░░░░░░░░░░░░░░░░░░░  0% used, resets Thu 09:00",
		"    read 1 min ago")
	okeyBlock := block("● okey · OpenAI key · 0 running, no cap · ok", "    pay as you go")
	for _, tc := range []struct {
		name  string
		es    []accounts.Entry
		title string
		want  []string
		not   []string
	}{
		{"no accounts: this machine stands in", []accounts.Entry{machine}, "Accounts · this machine only", []string{block(
			"● this machine · Claude login · ok",
			"    quota not read yet, r reads it",
			"    Claude in the grid's left pane and the agents you start on this machine")}, []string{"running", "cap"}},
		{"no accounts: this machine, read", []accounts.Entry{readAgo(machine, 3*time.Minute, week(0.07))}, "Accounts · this machine only", []string{block(
			"● this machine · Claude login · ok",
			"    week  █░░░░░░░░░░░░░░░░░░░  7% used, resets Thu 09:00",
			"    read 3 min ago",
			"    Claude in the grid's left pane")}, nil},
		{"one Claude subscription", []accounts.Entry{subMe}, "Accounts · 1 signed in", []string{meBlock}, nil},
		{"one Claude API key", []accounts.Entry{apiKey}, "Accounts · 1 signed in", []string{keyBlock}, []string{"not read", "█", "░"}},
		{"one ChatGPT login", []accounts.Entry{chatGPT}, "Accounts · 1 signed in", []string{plusBlock}, nil},
		{"one OpenAI key", []accounts.Entry{openAI}, "Accounts · 1 signed in", []string{okeyBlock}, []string{"$", "not read"}},
		{"three subscriptions: 5-hour and week, week only, none read yet", []accounts.Entry{subMe, subWeek, subNever}, "Accounts · 3 signed in", []string{
			meBlock,
			block("● sub2 · Claude subscription · 3 running, no cap · ok",
				"    week    ██████████████████░░  92% used, resets Thu 09:00",
				"    read 3 min ago"),
			block("● sub3 · Claude subscription · 0 running, no cap · ok",
				"    quota not read yet, r reads it")}, nil},
		{"a mix of all four kinds, in the registry's order", []accounts.Entry{apiKey, subMe, openAI, chatGPT}, "Accounts · 4 signed in",
			[]string{keyBlock + "\n\n" + meBlock + "\n\n" + okeyBlock + "\n\n" + plusBlock}, []string{"Anthropic", "OpenAI accounts"}},
		{"resting with a reading: its rows first, then the why and the fix",
			[]accounts.Entry{resting(readAgo(acct("me", accounts.OAuth, 0, 0), 3*time.Minute, accounts.Window{Name: accounts.FiveHour, Used: 1, Resets: at1805}, week(0.71)))},
			"Accounts · 1 signed in", []string{block(
				"○ me · Claude subscription · 0 running, no cap · resting until 18:05",
				"    5-hour  ████████████████████  used up, resets 18:05",
				"    week    ██████████████░░░░░░  71% used, resets Thu 09:00",
				"    read 3 min ago",
				"    it reached its usage limit",
				"    lattice accounts unpark me lets it run before then")}, nil},
		{"parked with a reading", []accounts.Entry{parked(readAgo(acct("me", accounts.OAuth, 0, 0), 3*time.Minute, week(0.92)))}, "Accounts · 1 signed in", []string{block(
			"✖ me · Claude subscription · 0 running, no cap · parked until Dec 8 15:00",
			"    week  ██████████████████░░  92% used, resets Thu 09:00",
			"    read 3 min ago",
			"    its sign-in failed",
			"    lattice accounts add me signs it in again")}, nil},
		{"a reading older than an hour", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), 2*time.Hour, week(0.71))}, "Accounts · 1 signed in", []string{block(
			"    week  ██████████████░░░░░░  71% used, resets Thu 09:00",
			"    read 2 h ago")}, nil},
		{"a reading older than a day: its 5-hour window has long reset", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), 50*time.Hour,
			accounts.Window{Name: accounts.FiveHour, Used: 0.42, Resets: quotaAt.Add(-46 * time.Hour)}, week(0.71))}, "Accounts · 1 signed in", []string{block(
			"    5-hour  reset at Dec 5 17:00, not read since",
			"    week    ██████████████░░░░░░  71% used, resets Thu 09:00",
			"    read 2 days ago")}, []string{"42%"}},
		{"a window whose reset time has passed: no bar, no share", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), 26*time.Hour,
			accounts.Window{Name: accounts.FiveHour, Used: 0.42, Resets: quotaAt.Add(-22*time.Hour - 54*time.Minute)})}, "Accounts · 1 signed in", []string{block(
			"    5-hour  reset at 16:06 yesterday, not read since",
			"    read 1 day ago")}, []string{"42%", "█", "░"}},
		{"a window read before the newest reading says its own age", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), 3*time.Minute,
			accounts.Window{Name: accounts.FiveHour, Used: 0.42, Resets: at1606, At: quotaAt.Add(-40 * time.Minute)}, week(0.71))}, "Accounts · 1 signed in", []string{block(
			"    5-hour  ████████░░░░░░░░░░░░  42% used, resets 16:06, read 40 min ago",
			"    week    ██████████████░░░░░░  71% used, resets Thu 09:00",
			"    read 3 min ago")}, nil},
		{"a share that rounds to 100% is used up", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), 3*time.Minute, week(0.996))}, "Accounts · 1 signed in", []string{block(
			"    week  ████████████████████  used up, resets Thu 09:00",
			"    read 3 min ago")}, []string{"100%"}},
		{"a tool that reported no quota", []accounts.Entry{readAgo(acct("me", accounts.OAuth, 1, 0), 3*time.Minute)}, "Accounts · 1 signed in", []string{block(
			"    its tool reported no quota",
			"    read 3 min ago")}, []string{"█", "not read yet"}},
	} {
		for _, w := range widths {
			m := quotaModel(t, w, tc.es...)
			m.key("A")
			page := pageOf(t, m)
			if !strings.Contains(page, tc.title) {
				t.Errorf("%s at %d: no title %q:\n%s", tc.name, w, tc.title, page)
			}
			for _, want := range tc.want {
				if !strings.Contains(page, want) {
					t.Errorf("%s at %d: page lacks\n%s\nin\n%s", tc.name, w, want, page)
				}
			}
			for _, bad := range tc.not {
				if strings.Contains(page, bad) {
					t.Errorf("%s at %d: page shows %q:\n%s", tc.name, w, bad, page)
				}
			}
			for l := range strings.SplitSeq(ansi.Strip(m.View()), "\n") {
				if lipgloss.Width(l) > w {
					t.Errorf("%s at %d: a line is %d wide: %q", tc.name, w, lipgloss.Width(l), l)
				}
			}
		}
	}
}

// Every bar starts in one column, whichever account and window it is
// under, so they compare by eye.
func TestQuotaBarsShareAColumn(t *testing.T) {
	long := readAgo(acct("opus", accounts.OAuth, 0, 0), time.Minute, accounts.Window{Name: "Opus week", Used: 0.5, Resets: thu0900})
	m := quotaModel(t, 120, subMe, long, chatGPT)
	m.key("A")
	col, bars := -1, 0
	for l := range strings.SplitSeq(pageOf(t, m), "\n") {
		i := strings.IndexAny(l, "█░")
		if i < 0 {
			continue
		}
		bars++
		if at := lipgloss.Width(l[:i]); col >= 0 && at != col {
			t.Errorf("a bar starts in column %d, another in %d: %q", at, col, l)
		} else {
			col = at
		}
		if n := strings.Count(l, "█") + strings.Count(l, "░"); n != quotaBarW {
			t.Errorf("a bar of %d cells, want %d: %q", n, quotaBarW, l)
		}
	}
	if bars != 5 {
		t.Errorf("%d bars on the page, want 5", bars)
	}
}

// quotaSource is a source that reads quota: it records each read, and the
// reading (or failure) it stores shows in its next snapshot.
type quotaSource struct {
	fakeSource
	reads []string
	left  []time.Duration   // each read's time left before it is cut off
	fail  map[string]string // accounts whose read fails, with what the tool said
}

func (q *quotaSource) ReadQuota(ctx context.Context, name string) error {
	q.reads = append(q.reads, name)
	if dl, ok := ctx.Deadline(); ok {
		q.left = append(q.left, time.Until(dl))
	}
	now := q.snap.Taken.Add(5 * time.Second)
	for i, e := range q.snap.Accounts {
		if e.Name != name {
			continue
		}
		next := accounts.Quota{}
		if e.Quota != nil {
			next = *e.Quota
		}
		if said, bad := q.fail[name]; bad {
			next.FailedAt, next.Failed = now, said
		} else {
			next = accounts.Quota{Reading: accounts.Reading{At: now, Windows: []accounts.Window{{Name: accounts.Week, Used: 0.80, Resets: thu0900, At: now}}}}
		}
		q.snap.Accounts[i].Quota = &next
	}
	q.snap.Taken = q.snap.Taken.Add(10 * time.Second)
	return nil
}

// runAll runs cmd and every command its messages lead to, as the program
// would, without the clock's ticks.
func runAll(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tickMsg, nil:
	case tea.BatchMsg:
		for _, c := range msg {
			runAll(t, m, c)
		}
	default:
		_, next := m.Update(msg)
		runAll(t, m, next)
	}
}

func quotaReads(t *testing.T, w int, es ...accounts.Entry) (*Model, *quotaSource) {
	t.Helper()
	src := &quotaSource{fakeSource: fakeSource{snap: quotaSnapshot(es...)}}
	return quotaModelOn(t, src, w, src.snap), src
}

// Opening the page reads nothing, by A or by a click: a call spends the
// allowance it measures. r reads every subscription and ChatGPT login
// with one call each, skips the API keys, shows a static "reading…" under
// each account until its call returns, then its new age; it is ignored
// while a read runs and while every reading is under a minute old.
func TestRReadsQuotaAgain(t *testing.T) {
	old := readAgo(acct("me", accounts.OAuth, 12, 20), 10*time.Minute, week(0.71))
	for _, w := range widths {
		m, src := quotaReads(t, w, old, apiKey, subNever, openAI, readAgo(chatGPT, 10*time.Minute, hour5(0.03)))
		m.key("A")
		if len(src.reads) != 0 || len(m.acctReading) != 0 {
			t.Fatalf("at %d opening the page read %v", w, src.reads)
		}
		if page := pageOf(t, m); !strings.Contains(page, "r read quota again") {
			t.Errorf("at %d the help does not offer r:\n%s", w, page)
		}
		_, cmd := m.key("r")
		if cmd == nil {
			t.Fatalf("at %d r started no read", w)
		}
		page := pageOf(t, m)
		if n := strings.Count(page, "    reading…"); n != 3 {
			t.Errorf("at %d %d accounts say reading…, want 3 (not the keys):\n%s", w, n, page)
		}
		for _, gone := range []string{"read 10 min ago", "quota not read yet"} {
			if strings.Contains(page, gone) {
				t.Errorf("at %d a row still says %q while its read runs:\n%s", w, gone, page)
			}
		}
		if _, again := m.key("r"); again != nil || len(src.reads) != 0 {
			t.Errorf("at %d r while a read runs started another", w)
		}
		runAll(t, m, cmd)
		if got := strings.Join(src.reads, " "); got != "me sub3 plus" {
			t.Errorf("at %d read %q, want every subscription and ChatGPT login and no API key", w, got)
		}
		for _, left := range src.left {
			if left <= 0 || left > quotaReadTimeout {
				t.Errorf("at %d a call is cut off after %s, want within %s", w, left, quotaReadTimeout)
			}
		}
		page = pageOf(t, m)
		if strings.Contains(page, "reading…") || strings.Count(page, "read under a minute ago") != 3 || strings.Contains(page, "10 min ago") {
			t.Errorf("at %d after the read the page does not show the new age:\n%s", w, page)
		}
		if _, again := m.key("r"); again != nil {
			t.Errorf("at %d r within a minute of the reading started a read", w)
		}
		src.snap.Taken = src.snap.Taken.Add(2 * time.Minute)
		update(t, m, snapMsg{s: src.snap})
		if _, later := m.key("r"); later == nil {
			t.Errorf("at %d r two minutes later started no read", w)
		}
	}
}

// A click on the line opens the page and reads nothing either.
func TestClickOnTheLineReadsNothing(t *testing.T) {
	m, src := quotaReads(t, 120, subMe, subNever)
	m.View() // a frame, so the line has its place to click
	for _, z := range m.zones {
		if z.kind == zAccounts {
			click(t, m, z.x0+3, z.y0)
			break
		}
	}
	if !m.acctOpen || len(src.reads) != 0 || len(m.acctReading) != 0 {
		t.Errorf("after a click: open %v, reads %v", m.acctOpen, src.reads)
	}
}

// r reads one account while another's reading is fresh: a unit that just
// reported one account's quota does not keep the others unread.
func TestRSkipsOnlyTheFreshReadings(t *testing.T) {
	fresh := readAgo(acct("me", accounts.OAuth, 12, 20), 20*time.Second, week(0.71))
	m, src := quotaReads(t, 120, fresh, subNever)
	m.key("A")
	_, cmd := m.key("r")
	runAll(t, m, cmd)
	if got := strings.Join(src.reads, " "); got != "sub3" {
		t.Errorf("read %q, want sub3 only", got)
	}
}

// A read that fails changes no state: the account keeps its old reading
// and its state, and the page adds one row with what the tool said.
func TestAFailedReadKeepsTheOldReading(t *testing.T) {
	for _, w := range widths {
		m, src := quotaReads(t, w, readAgo(acct("me", accounts.OAuth, 12, 20), 10*time.Minute, hour5(0.42), week(0.71)))
		src.fail = map[string]string{"me": "API Error: 529 overloaded"}
		m.key("A")
		_, cmd := m.key("r")
		runAll(t, m, cmd)
		page := pageOf(t, m)
		if want := block(
			"● me · Claude subscription · 12 running, cap 20 · ok",
			"    5-hour  ████████░░░░░░░░░░░░  42% used, resets 16:06",
			"    week    ██████████████░░░░░░  71% used, resets Thu 09:00",
			"    read 10 min ago",
			"    the last read failed under a minute ago: API Error: 529 overloaded"); !strings.Contains(page, want) {
			t.Errorf("at %d after a failed read the page lacks\n%s\nin\n%s", w, want, page)
		}
		if got := acctLineOf(t, quotaModelOn(t, src, w, src.snap)); got != " accounts  ● me 12/20, week 71% used   A details" {
			t.Errorf("at %d after a failed read the line is %q", w, got)
		}
	}
}

// A source that cannot read quota offers no r, and r does nothing.
func TestNoRWithoutAReader(t *testing.T) {
	m := quotaModel(t, 120, subMe)
	m.key("A")
	if _, cmd := m.key("r"); cmd != nil || strings.Contains(pageOf(t, m), "r read quota") {
		t.Error("r is offered, or reads, on a source that cannot read quota")
	}
	keys, src := quotaReads(t, 120, apiKey, openAI)
	keys.key("A")
	if _, cmd := keys.key("r"); cmd != nil || len(src.reads) != 0 || strings.Contains(pageOf(t, keys), "r read quota") {
		t.Error("r is offered, or reads, with only API keys signed in")
	}
}

// The home view has the same accounts line, and A, with no campaign
// running: before starting one is when the user asks how much is left.
func TestHomeShowsAccountsWithNoCampaign(t *testing.T) {
	for _, tc := range []struct {
		name string
		es   []accounts.Entry
		want string
	}{
		{"one signed in", []accounts.Entry{subMe}, " accounts  ● me 12/20, week 71% used   A details"},
		{"two signed in", []accounts.Entry{subMe, apiKey}, " accounts  ● 2 ok, most used: me, week 71% used   A details"},
		{"none signed in", []accounts.Entry{machine}, " accounts  ● this machine   A details"},
	} {
		for _, w := range widths {
			s := Snapshot{Title: "This session · since 14:00", State: "idle", Noun: "campaign", Taken: quotaAt, Accounts: tc.es,
				Note: "No campaigns yet: ask Claude on the left to start one."}
			m := quotaModelOn(t, &fakeSource{snap: s}, w, s)
			if got := acctLineOf(t, m); got != tc.want {
				t.Errorf("%s at %d: home line %q, want %q", tc.name, w, got, tc.want)
			}
			m.key("A")
			if !m.acctOpen {
				t.Errorf("%s at %d: A did not open the page on home", tc.name, w)
			}
		}
	}
}

// narrowFixtures are the pages a narrow dashboard pane must draw whole:
// all four kinds (one resting), three subscriptions of which one has a
// window with an age of its own, and windows with long names.
func narrowFixtures() map[string][]accounts.Entry {
	aged := readAgo(acct("sub2", accounts.OAuth, 3, 0), 3*time.Minute,
		accounts.Window{Name: accounts.FiveHour, Used: 0.33, Resets: at1606, At: quotaAt.Add(-40 * time.Minute)}, week(0.92))
	long := readAgo(acct("odd", accounts.OAuth, 2, 5), 3*time.Minute,
		accounts.Window{Name: "Sonnet week", Used: 0.85, Resets: thu0900},
		accounts.Window{Name: "seven day promo window", Used: 0.2, Resets: thu0900})
	return map[string][]accounts.Entry{
		"four kinds":          {apiKey, subMe, openAI, resting(chatGPT)},
		"three subscriptions": {subMe, aged, subNever},
		"long window names":   {long},
	}
}

// stripView is the frame as text.
func stripView(m *Model) string { return ansi.Strip(m.View()) }
