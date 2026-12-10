package accounts

// The words for an account's quota, one place for `lattice
// accounts ls`, the grid and the MCP tool: a line of facts is a sentence
// with commas, and a share always says "used".

import (
	"fmt"
	"math"
	"time"
)

// StaleAfter is how old a reading may be before the grid draws it dim.
const StaleAfter = time.Hour

// Percent is the window's share as a whole percentage, never above 100.
func (w Window) Percent() int { return int(math.Round(w.Level() * 100)) }

// Share is the window's share in words: "42% used", or "used up" when
// nothing is left.
func (w Window) Share() string {
	if w.UsedUp() {
		return "used up"
	}
	return fmt.Sprintf("%d%% used", w.Percent())
}

// Words is the window after its name: "42% used, resets 16:06", "used up,
// resets 18:05", and for one whose reset time has passed "reset at 16:06
// yesterday, not read since", since its old share says nothing now.
func (w Window) Words(now time.Time) string {
	switch {
	case w.Passed(now):
		return "reset at " + Clock(w.Resets, now) + ", not read since"
	case w.Resets.IsZero():
		return w.Share()
	}
	return w.Share() + ", resets " + Clock(w.Resets, now)
}

// Clock is t on this machine's clock, as short as now allows: "16:06"
// today, "Thu 09:00" within the coming week, "16:06 yesterday", else the
// date ("Dec 20 09:00").
func Clock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	day := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, x.Location()) }
	switch days := int(math.Round(day(t).Sub(day(now)).Hours() / 24)); {
	case days == 0:
		return t.Format("15:04")
	case days == -1:
		return t.Format("15:04") + " yesterday"
	case days > 0 && days < 7:
		return t.Format("Mon 15:04")
	}
	return t.Format("Jan 2 15:04")
}

// Ago is how long ago d was: "under a minute ago", "3 min ago", "2 h
// ago", and from 24 hours on in days: "1 day ago", "3 days ago".
func Ago(d time.Duration) string {
	switch days := int(d.Hours() / 24); {
	case d < time.Minute:
		return "under a minute ago"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case days < 1:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	case days == 1:
		return "1 day ago"
	default:
		return fmt.Sprintf("%d days ago", days)
	}
}

// NoQuota is what an account says whose tool answered without naming a
// quota (an old Claude Code, a login that is an API key).
const NoQuota = "its tool reported no quota"

// Spend is what lattice's campaigns spent under an account, in dollars:
// since midnight and over the last seven days.
type Spend struct {
	Today float64 `json:"today_usd"`
	Week  float64 `json:"week_usd"`
}

// PayAsYouGo is an API key's line: it has no allowance, so it says what
// lattice spent under it. An OpenAI key says no amount: Codex reports
// tokens, not dollars.
func PayAsYouGo(kind string, s Spend) string {
	if kind != APIKey {
		return "pay as you go"
	}
	return fmt.Sprintf("pay as you go: $%.2f through lattice today, $%.2f in the last 7 days", s.Today, s.Week)
}

// Metered says accounts of kind have an allowance a call can read: a
// subscription, a ChatGPT login and this machine's own login. An API key
// has none.
func Metered(kind string) bool { return kind != APIKey && kind != OpenAIKey }
