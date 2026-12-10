package campaign

// Quota readings: a Claude unit's pod reports the newest reading
// of its account's allowance on the agent's status, and the runner keeps
// it under the attempt's account, so the accounts' quota stays current
// while units run, at no extra call. A Codex unit reports none.

import (
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/pool"
)

// quotaEvery spaces out the readings kept for one account while its units
// run: Claude Code reports one with every reply, and a reading a few
// seconds newer says nothing new. An attempt's last reading is always
// kept, since it may be the one that says the account is used up.
const quotaEvery = 30 * time.Second

// keepQuota stores each running attempt's reading under its account when
// it is newer than the one kept (by quotaEvery, or at all once the
// attempt has ended). An attempt with no account ran under its box's own
// login: that is this machine's only when the box is the local one.
func (r *Runner) keepQuota(by map[string]pool.Status) {
	if r.AccountsHome == "" {
		return
	}
	for _, us := range r.st.Units {
		s, ok := by[us.Agent]
		if us.State != Running || !ok || s.Quota == nil {
			continue
		}
		name := us.Account
		if name == "" {
			if us.Box != LocalBox {
				continue
			}
			name = accounts.ThisMachine
		}
		if last := r.quotaAt[name]; !s.Quota.At.After(last) || !s.Finished() && s.Quota.At.Sub(last) < quotaEvery {
			continue
		}
		rd := *s.Quota
		rd.From = "a unit of campaign " + r.ID
		if err := accounts.SaveReading(r.AccountsHome, name, rd); err != nil {
			fmt.Fprintln(r.Out, "lattice campaign: keep a quota reading:", err)
			continue
		}
		if r.quotaAt == nil {
			r.quotaAt = map[string]time.Time{}
		}
		r.quotaAt[name] = s.Quota.At
	}
}

// spendWindow is how far back AccountSpend counts.
const spendWindow = 7 * 24 * time.Hour

// AccountSpend is what the campaigns in home spent under each account:
// since this machine's midnight, and over the last seven days. An
// attempt's start names its account and its end its spend; an attempt
// with no account is left out.
func AccountSpend(home string, now time.Time) map[string]accounts.Spend {
	out := map[string]accounts.Spend{}
	ids, _ := List(home) // none readable: nothing spent
	local := now.Local()
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
	since := now.Add(-spendWindow)
	for _, id := range ids {
		if Updated(home, id).Before(since) {
			continue // its log ended before the window began
		}
		evs, err := (Log{Path: filepath.Join(Dir(home, id), "state.jsonl")}).Read()
		if err != nil {
			continue // unreadable: lattice campaign status says so
		}
		addSpend(out, evs, midnight, since)
	}
	return out
}

// addSpend adds one campaign's events to out.
func addSpend(out map[string]accounts.Spend, evs []Event, midnight, since time.Time) {
	type attempt struct {
		unit string
		n    int
	}
	under := map[attempt]string{}
	for _, e := range evs {
		key := attempt{e.Unit, e.Attempt}
		switch e.Ev {
		case EvStarted:
			under[key] = e.Account
		case EvDone, EvFailed:
			acct := under[key]
			if acct == "" || e.SpendUSD == 0 || e.At.Before(since) {
				continue
			}
			s := out[acct]
			s.Week += e.SpendUSD
			if !e.At.Before(midnight) {
				s.Today += e.SpendUSD
			}
			out[acct] = s
		}
	}
}

// AccountUsage is how the campaigns in home use the accounts now.
func AccountUsage(home string) accounts.Usage {
	use := accounts.Usage{Running: map[string]int{}, Braked: map[string]bool{}}
	ids, _ := List(home) // none readable: nothing runs
	for _, id := range ids {
		if _, st, err := Current(home, id); err == nil && st != nil {
			AddUsage(use, home, id, st)
		}
	}
	return use
}

// AddUsage adds campaign id's running cells to use, by account, and while
// it runs any, the accounts its rate-limit brake halved (runner.json).
func AddUsage(use accounts.Usage, home, id string, st *State) {
	n := 0
	for _, us := range st.Units {
		if us.State == Running && us.Account != "" {
			use.Running[us.Account]++
			n++
		}
	}
	if n == 0 {
		return
	}
	b, _ := ReadBeat(Dir(home, id)) // none: no brake
	for _, name := range b.Braked {
		use.Braked[name] = true
	}
}

// Accounts is every account as the user reads it (accounts.Entries), given
// how the campaigns use them: state, quota and, for an API key, what the
// campaigns spent under it. The logs are read for spend only when an API
// key is signed in to show it.
func Accounts(home string, use accounts.Usage, now time.Time) ([]accounts.Entry, error) {
	as, err := accounts.Load(home)
	if err != nil {
		return nil, err
	}
	var spend map[string]accounts.Spend
	if slices.ContainsFunc(as, func(a accounts.Account) bool { return a.Kind == accounts.APIKey }) {
		spend = AccountSpend(home, now)
	}
	return accounts.Entries(home, use, spend, now)
}
