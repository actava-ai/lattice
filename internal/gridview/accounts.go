package gridview

// The accounts line: under the progress lines
// or the cards, one line says the accounts' state, so a unit that waits on
// a resting account says why where the user looks. One account is named,
// with its cells and its tightest allowance. Several are counted, and one
// is named only when it calls for a look: parked, resting, local only,
// slowed, or with an allowance at 80% or more; those come first, the
// worst first, then the count of the rest, which never includes a named
// one. As the pane narrows the line drops "most used" and "A details",
// then names one account fewer at a time, counting those it no longer
// names by state (those near their limit apart from the ok ones), then
// whole counts from the end, the ok ones first. A
// click on it, or A, opens the accounts page (accounts_page.go). Only
// names, kinds, counts, shares and lattice's words are drawn: what a tool
// said comes through accounts.Said, never a secret.

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/theme"
)

// acctLooks are the account states' glyphs and colours: ok is the
// header's running ●, a state that holds cells back is in the Waiting
// colour, one that waits on the user in the Error colour, and each has a
// glyph of its own. ◐: it runs at half its room.
var acctLooks = map[string]look{
	accounts.StateOK:      {"●", func() string { return theme.Working }, accounts.StateOK},
	accounts.StateSlowed:  {"◐", func() string { return theme.Waiting }, accounts.StateSlowed},
	accounts.StateLocal:   {LocalMark, func() string { return theme.Waiting }, accounts.StateLocal},
	accounts.StateResting: {"○", func() string { return theme.Waiting }, accounts.StateResting},
	accounts.StateParked:  {"✖", func() string { return theme.Error }, accounts.StateParked},
}

// acctLook is an account state's look; an unknown state looks ok.
func acctLook(state string) look {
	if lk, ok := acctLooks[state]; ok {
		return lk
	}
	return acctLooks[accounts.StateOK]
}

// acctRows is the rows the accounts line takes: 1 when the snapshot has
// accounts.
func (m *Model) acctRows() int {
	if m.banded() && m.w < 80 { // a narrow campaign map: A still opens them
		return 0
	}
	if len(m.snap.Accounts) > 0 {
		return 1
	}
	return 0
}

// acctNow is when the snapshot was taken, which the clocks are read
// against.
func (m *Model) acctNow() time.Time {
	if m.snap.Taken.IsZero() {
		return m.clock()
	}
	return m.snap.Taken
}

// busy is an account's cells now, of its cap: "12/20", "12" with none.
func busy(s accounts.Status) string {
	if s.Max > 0 {
		return fmt.Sprintf("%d/%d", s.Running, s.Max)
	}
	return fmt.Sprint(s.Running)
}

// quotaWarn is the percentage used from which a quota is a warning.
const quotaWarn = 80

// tight says window w is a warning: 80% used or more, or used up.
func tight(w accounts.Window) bool { return w.UsedUp() || w.Percent() >= quotaWarn }

// quotaColor is the colour of a quota's words: the secondary text colour
// (not the account's green, which means working), the Waiting colour for
// a warning. Error stays for a parked account, which needs the user.
func quotaColor(w accounts.Window) string {
	if tight(w) {
		return theme.Waiting
	}
	return theme.Subtext0
}

// lineQuota is the window the line shows after account e: its tightest,
// while it can run cells and was read. A resting or parked account and an
// API key show none: their state, or nothing, already says it.
func lineQuota(e accounts.Entry, now time.Time) (accounts.Window, bool) {
	if e.State == accounts.StateResting || e.State == accounts.StateParked || !accounts.Metered(e.Kind) || !e.Quota.Read() {
		return accounts.Window{}, false
	}
	return e.Quota.Tightest(now)
}

// quotaTail is ", week 71% used" after an item, in its quota's colour.
func quotaTail(w accounts.Window) string {
	return fg(quotaColor(w)).Render(", " + w.Name + " " + w.Share())
}

// acctItem is one account on the line: its glyph and name, its cells
// while it can run any, its state when that is not ok, and its tightest
// window: every account's when all, else only a warning.
func acctItem(e accounts.Entry, now time.Time, all bool) string {
	lk := acctLook(e.State)
	out := fg(lk.Color()).Render(lk.Glyph) + " " + fg(theme.Text).Render(e.Name)
	if e.Kind != accounts.Machine && (e.Until.IsZero() || e.Running > 0) {
		out += " " + fg(theme.Subtext0).Render(busy(e.Status))
	}
	switch e.State {
	case accounts.StateOK:
	case accounts.StateResting:
		out += " " + fg(lk.Color()).Render(e.Word(now))
	default:
		out += " " + fg(lk.Color()).Render(e.State)
	}
	if w, ok := lineQuota(e, now); ok && (all || tight(w)) {
		out += quotaTail(w)
	}
	return out
}

// calls says account e is named among several: it is not ok, or an
// allowance of its is a warning.
func calls(e accounts.Entry, now time.Time) bool {
	if e.State != accounts.StateOK {
		return true
	}
	w, ok := lineQuota(e, now)
	return ok && tight(w)
}

// level is how much of account e's tightest allowance is used, 0 to 1; -1
// with no reading the line shows.
func level(e accounts.Entry, now time.Time) float64 {
	if w, ok := lineQuota(e, now); ok {
		return w.Level()
	}
	return -1
}

// stateCount is n accounts in state as the line counts them: "● 8 ok",
// "○ 1 resting".
func stateCount(state string, n int) string {
	lk := acctLook(state)
	return fg(lk.Color()).Render(lk.Glyph) + " " + fg(theme.Subtext0).Render(fmt.Sprintf("%d %s", n, state))
}

// mostUsed is ", most used: me, week 71% used" after the count of rest,
// the one of them whose tightest allowance is used the most; "" when none
// has a reading.
func mostUsed(rest []accounts.Entry, now time.Time) string {
	at := -1
	for i, e := range rest {
		if l := level(e, now); l >= 0 && (at < 0 || l > level(rest[at], now)) {
			at = i
		}
	}
	if at < 0 {
		return ""
	}
	w, _ := lineQuota(rest[at], now)
	return fg(theme.Subtext0).Render(", most used: ") + fg(theme.Text).Render(rest[at].Name) + quotaTail(w)
}

// lookFor splits several accounts into those that call for a look, the
// worst first (parked, resting, local only, slowed, then the fullest
// allowance), and the rest, which are ok.
func lookFor(es []accounts.Entry, now time.Time) (named, rest []accounts.Entry) {
	for _, e := range es {
		if calls(e, now) {
			named = append(named, e)
		} else {
			rest = append(rest, e)
		}
	}
	slices.SortStableFunc(named, func(a, b accounts.Entry) int {
		if d := slices.Index(accounts.States, b.State) - slices.Index(accounts.States, a.State); d != 0 {
			return d
		}
		return cmp.Compare(level(b, now), level(a, now))
	})
	return named, rest
}

// nearLimit is how the narrow form counts the ok accounts with an
// allowance at 80% or more, or used up.
const nearLimit = "near its limit"

// acctCounted are the items of the line's narrow form: the accounts
// counted by state, the worst first (parked, resting, local only,
// slowed), then the ok ones near their limit, in the Waiting colour, then
// the rest of the ok ones. A warning is so never inside "N ok", and it
// stays on the line after the ok count has gone.
func acctCounted(es []accounts.Entry, now time.Time) []string {
	n, near := map[string]int{}, 0
	for _, e := range es {
		if e.State == accounts.StateOK && calls(e, now) {
			near++
			continue
		}
		n[e.State]++
	}
	var items []string
	for _, state := range slices.Backward(accounts.States) {
		if state == accounts.StateOK && near > 0 {
			lk := acctLook(state)
			items = append(items, fg(lk.Color()).Render(lk.Glyph)+" "+fg(theme.Waiting).Render(fmt.Sprintf("%d %s", near, nearLimit)))
		}
		if n[state] > 0 {
			items = append(items, stateCount(state, n[state]))
		}
	}
	return items
}

// acctForm is one way to say the line: its items, and whether "A
// details" closes it.
type acctForm struct {
	items   []string
	details bool
}

// acctForms are the ways to say the line, the one that says the most
// first. One account: by name with its allowance, then with it only when
// a warning, each without "A details" before the next. Several: when all
// are fine, their count with which is used the most, then without it;
// else as many of those that call for a look by name as fit, the worst
// first, the others counted (acctCounted), each without "A details"
// before one name fewer, and the last name without the ok count too; last
// the counts alone. A name is so worth more than "A details", the worst
// account's name more than the ok count, and a warning is in every form.
func acctForms(es []accounts.Entry, now time.Time) []acctForm {
	var forms []acctForm
	add := func(items []string, details ...bool) {
		for _, d := range details {
			forms = append(forms, acctForm{items, d})
		}
	}
	if len(es) == 1 {
		add([]string{acctItem(es[0], now, true)}, true, false)
		add([]string{acctItem(es[0], now, false)}, true, false)
	}
	named, rest := lookFor(es, now)
	if len(es) > 1 && len(named) == 0 {
		if most := mostUsed(rest, now); most != "" {
			add([]string{stateCount(accounts.StateOK, len(rest)) + most}, true)
		}
	}
	for k := len(named); len(es) > 1 && k > 0; k-- {
		items := make([]string, 0, len(es))
		for _, e := range named[:k] {
			items = append(items, acctItem(e, now, false))
		}
		counts := acctCounted(slices.Concat(named[k:], rest), now)
		add(slices.Concat(items, counts), true, false)
		if k == 1 && len(rest) > 0 { // the last name outlasts the ok count, the last of the counts
			add(append(slices.Concat(items, counts[:len(counts)-1]), fg(theme.Idle).Render("…")), false)
		}
	}
	add(acctCounted(es, now), true, false)
	return forms
}

// fitItems is head and as many of items as room columns hold, whole: the
// ones with no room go from the end, and one … stands for them. No item
// is cut through.
func fitItems(head string, items []string, room int) string {
	for n := len(items); ; n-- {
		line := head + strings.Join(items[:n], "  ")
		if n < len(items) {
			if n > 0 {
				line += "  "
			}
			line += fg(theme.Idle).Render("…")
		}
		if n == 0 || lipgloss.Width(line) <= room {
			return line
		}
	}
}

// acctDetails closes the line, dim: the key that opens the page.
const acctDetails = "A details"

// acctLine is the accounts line at row y, with its newline; "" without
// accounts. It takes the first of its forms that fits (acctForms); on a
// pane too narrow for the last, the counts drop whole from the end (the
// ok ones first, a warning never before them). It never wraps and cuts no
// word. A click anywhere on it opens the accounts page.
func (m *Model) acctLine(y int) string {
	if m.acctRows() == 0 {
		return ""
	}
	now := m.acctNow()
	head := " " + fg(theme.Idle).Render("accounts") + "  "
	line := ""
	for _, f := range acctForms(m.snap.Accounts, now) {
		line = head + strings.Join(f.items, "  ")
		if f.details {
			line += "   " + fg(theme.Idle).Render(acctDetails)
		}
		if lipgloss.Width(line) <= m.w-1 {
			break
		}
		line = ""
	}
	if line == "" {
		line = fitItems(head, acctCounted(m.snap.Accounts, now), m.w-1)
	}
	m.zones = append(m.zones, zone{x0: 0, x1: max(m.w-1, 1), y0: y, y1: y + 1, kind: zAccounts})
	return ansi.Truncate(line, m.w-1, "…") + "\n" // a pane narrower than the head itself
}
