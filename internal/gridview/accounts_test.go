package gridview

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/accounts"
)

// acctNowAt is the fixtures' clock: acct3's limit resets at 18:05 today.
var acctNowAt = time.Date(2026, 12, 6, 16, 0, 0, 0, time.Local)

// acctFixture is the accounts' states as lattice accounts ls computes
// them: me ok, acct2 slowed by a rate limit, acct3 resting on its usage
// limit, acct4 parked on a failed sign-in. The parks' notes quote secrets,
// which must never be drawn.
func acctFixture(t *testing.T, names ...string) []accounts.Entry {
	t.Helper()
	all := []accounts.Account{
		{Name: "me", Kind: accounts.OAuth, Max: 20},
		{Name: "acct2", Kind: accounts.OAuth},
		{Name: "acct3", Kind: accounts.ChatGPT, Max: 10},
		{Name: "acct4", Kind: accounts.APIKey},
	}
	parks := map[string]accounts.Park{
		"acct3": {Until: time.Date(2026, 12, 6, 18, 5, 0, 0, time.Local), Why: "failed: lattice: claude did not finish cleanly: You've hit your 5-hour limit · resets 6:05pm · token sk-ant-oat01-SECRETSECRETSECRET"},
		"acct4": {Until: acctNowAt.Add(accounts.AuthPark), Why: "failed: Invalid API key: Bearer SECRETbearer0123 (sk-ant-api03-SECRETkey)"},
	}
	use := accounts.Usage{Running: map[string]int{"me": 12, "acct2": 3}, Braked: map[string]bool{"acct2": true}}
	var as []accounts.Account
	for _, a := range all {
		if len(names) == 0 || strings.Contains(" "+strings.Join(names, " ")+" ", " "+a.Name+" ") {
			as = append(as, a)
		}
	}
	// acct3 is a ChatGPT login with none on disk: its park decides first.
	var es []accounts.Entry
	for _, s := range accounts.Statuses(t.TempDir(), as, parks, use, acctNowAt) {
		es = append(es, accounts.Entry{Status: s})
	}
	return es
}

func acctModel(t *testing.T, w int, ss []accounts.Entry) *Model {
	t.Helper()
	s := runningSnapshot()
	s.Taken, s.Accounts = acctNowAt, ss
	m := New(t.Context(), &fakeSource{snap: s})
	update(t, m, tea.WindowSizeMsg{Width: w, Height: 40}, snapMsg{s: s})
	return m
}

// acctLineOf is the accounts line of a frame, as text.
func acctLineOf(t *testing.T, m *Model) string {
	t.Helper()
	for l := range strings.SplitSeq(ansi.Strip(m.View()), "\n") {
		if strings.HasPrefix(l, " accounts  ") {
			return l
		}
	}
	return ""
}

// The line names one account with its state; several are named when they
// call for a look, the worst first, as many as the pane has room for, the
// others counted by state.
func TestAccountsLine(t *testing.T) {
	const mixed = " accounts  ✖ acct4 parked  ○ acct3 resting until 18:05  ◐ acct2 3 slowed  ● 1 ok   A details"
	for _, tc := range []struct {
		name  string
		accts []string
		w     int
		want  string
	}{
		{"ok", []string{"me"}, 80, " accounts  ● me 12/20   A details"},
		{"ok", []string{"me"}, 200, " accounts  ● me 12/20   A details"},
		{"resting", []string{"acct3"}, 80, " accounts  ○ acct3 resting until 18:05   A details"},
		{"resting", []string{"acct3"}, 120, " accounts  ○ acct3 resting until 18:05   A details"},
		{"parked", []string{"acct4"}, 80, " accounts  ✖ acct4 parked   A details"},
		{"parked", []string{"acct4"}, 200, " accounts  ✖ acct4 parked   A details"},
		{"mixed", nil, 200, mixed},
		{"mixed", nil, 120, mixed},
		{"mixed", nil, 80, " accounts  ✖ acct4 parked  ○ acct3 resting until 18:05  ◐ 1 slowed  ● 1 ok"},
		{"mixed", nil, 54, " accounts  ✖ acct4 parked  ○ 1 resting  ◐ 1 slowed  …"},
		{"mixed", nil, 52, " accounts  ✖ 1 parked  ○ 1 resting  ◐ 1 slowed  …"},
	} {
		m := acctModel(t, tc.w, acctFixture(t, tc.accts...))
		if got := acctLineOf(t, m); got != tc.want {
			t.Errorf("%s at %d: line %q, want %q", tc.name, tc.w, got, tc.want)
		}
	}
}

// Without accounts there is no line, no help item, and A does nothing.
func TestAccountsLineNeedsAccounts(t *testing.T) {
	m := acctModel(t, 120, nil)
	if l := acctLineOf(t, m); l != "" {
		t.Errorf("line without accounts: %q", l)
	}
	if strings.Contains(ansi.Strip(m.View()), "A details") {
		t.Error("the view offers A without accounts")
	}
	m.key("A")
	if m.acctOpen {
		t.Error("A opened the accounts page without accounts")
	}
}

// A note that quoted a token or key never reaches the screen: not on the
// line, not on the page.
func TestAccountsShowNoSecret(t *testing.T) {
	for _, w := range []int{80, 120, 200} {
		m := acctModel(t, w, acctFixture(t))
		grid := ansi.Strip(m.View())
		m.acctOpen = true
		page := ansi.Strip(m.View())
		for _, leak := range []string{"SECRET", "sk-ant", "Bearer"} {
			if strings.Contains(grid, leak) || strings.Contains(page, leak) {
				t.Errorf("at %d the view shows %q:\n%s\n%s", w, leak, grid, page)
			}
		}
		if !strings.Contains(page, "it said: You've hit your 5-hour limit") {
			t.Errorf("at %d the page does not say what the tool said:\n%s", w, page)
		}
	}
}

// A, or a click on the line, opens the accounts page: each account with
// why it is not ok and the command that fixes it; A, esc or q goes back.
func TestAccountsPageOpensAndCloses(t *testing.T) {
	opens := map[string]func(t *testing.T, m *Model){
		"key A": func(t *testing.T, m *Model) {
			t.Helper()
			m.key("A")
		},
		"click": func(t *testing.T, m *Model) {
			t.Helper()
			for _, z := range m.zones {
				if z.kind == zAccounts {
					click(t, m, z.x0+3, z.y0)
					return
				}
			}
			t.Fatal("no zone for the accounts line")
		},
	}
	for how, open := range opens {
		for _, closeKey := range []string{"A", "esc", "q"} {
			m := acctModel(t, 120, acctFixture(t))
			if !strings.HasSuffix(acctLineOf(t, m), "   A details") {
				t.Fatalf("the line does not offer A:\n%s", ansi.Strip(m.View()))
			}
			open(t, m)
			page := ansi.Strip(m.View())
			for _, want := range []string{
				"Accounts · 4 signed in",
				"● me · Claude subscription · 12 running, cap 20 · ok",
				"◐ acct2 · Claude subscription · 3 running, no cap · slowed",
				"○ acct3 · ChatGPT login · 0 running, cap 10 · resting until 18:05",
				"lattice accounts unpark acct3 lets it run before then",
				"✖ acct4 · Claude API key · 0 running, no cap · parked until Dec 7 16:00",
				"its sign-in failed",
				"lattice accounts add acct4 --api-key signs it in again",
			} {
				if !strings.Contains(page, want) {
					t.Errorf("%s: page lacks %q:\n%s", how, want, page)
				}
			}
			_, cmd := m.key(closeKey)
			if m.acctOpen || cmd != nil {
				t.Errorf("%s then %s: page still open (or a command: %v)", how, closeKey, cmd != nil)
			}
			if acctLineOf(t, m) == "" {
				t.Errorf("%s then %s: not back on the grid", how, closeKey)
			}
		}
	}
}

// The line takes a row above the map: the map and lists below keep their
// place in the frame's height.
func TestAccountsLineKeepsTheFrameHeight(t *testing.T) {
	for _, w := range []int{80, 120, 200} {
		m := acctModel(t, w, acctFixture(t))
		if n := strings.Count(m.View(), "\n") + 1; n > m.h {
			t.Errorf("at %d the frame is %d rows, the screen %d", w, n, m.h)
		}
	}
}
