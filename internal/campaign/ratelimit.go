package campaign

// Rate limits. With accounts, each account backs off on
// its own: a usage limit parks it (for every campaign, through the shared
// parks; one with no reset time for a short probe), a rate limit halves how many cells it runs, a quiet round lets
// one more through. Without accounts every cell shares the box's login,
// and the campaign as a whole backs off the same way. MaxRunning is a
// ceiling either way.

import (
	"fmt"
	"slices"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
)

// accountsBusy is how many attempts each account runs now.
func (r *Runner) accountsBusy() map[string]int {
	busy := map[string]int{}
	for _, us := range r.st.Units {
		if us.State == Running && us.Account != "" {
			busy[us.Account]++
		}
	}
	return busy
}

// pickAccount is the account a unit's next attempt runs under. A re-run,
// after a failure or a refusal, avoids the account its last attempt ran
// under while another will take it: if the account was the cause (a limit
// lattice did not recognise, a rate limit, which parks nothing), it would
// only refuse again.
func (r *Runner) pickAccount(busy map[string]int, now time.Time, us UnitState, want func(accounts.Account) bool) (accounts.Account, bool) {
	if us.Attempts > 0 && us.Account != "" {
		if a, ok := r.Accounts.Pick(busy, now, func(a accounts.Account) bool {
			return a.Name != us.Account && want(a)
		}); ok {
			return a, true
		}
	}
	return r.Accounts.Pick(busy, now, want)
}

// throttle learns from this round's ended attempts, and rewrites
// runner.json when a brake changed, so the view says it this round, not
// the next.
func (r *Runner) throttle(evs []Event, now time.Time) {
	capped, braked := r.cap, r.braked()
	r.learnLimits(evs, now)
	if r.cap != capped || !slices.Equal(r.braked(), braked) {
		r.beat()
	}
}

// learnLimits backs off from refusals: each account's own, or the whole
// campaign's when its cells share one login.
func (r *Runner) learnLimits(evs []Event, now time.Time) {
	if r.Accounts == nil {
		r.throttleAll(evs)
		return
	}
	if parks, err := accounts.LoadParks(r.AccountsHome); err == nil {
		r.Accounts.Merge(parks) // other campaigns' too
	}
	busy, refused := r.accountsBusy(), map[string]int{}
	for _, e := range evs {
		acct := r.st.Units[e.Unit].Account
		if acct == "" {
			continue
		}
		if e.Ev == EvDone {
			r.Accounts.Served(acct)
			continue
		}
		if e.Ev != EvFailed {
			continue
		}
		switch kind, until := accounts.Refusal(e.Note, now); {
		case kind == "usage" && until.IsZero():
			// No reset time: often a burst turned away, not a spent quota.
			// Back off as from a rate limit, and probe again soon.
			refused[acct]++
			if at, ok := r.Accounts.Probe(acct, now); ok {
				r.keepPark(acct, at, e.Note, now)
				fmt.Fprintf(r.Out, "%s  campaign %s: account %s refused cells (usage limit, no reset time); trying it again at %s\n", now.Local().Format("15:04:05"), r.ID, acct, at.Local().Format("15:04"))
			}
		case kind == "usage":
			r.Accounts.Park(acct, until)
			r.keepPark(acct, until, e.Note, now)
			fmt.Fprintf(r.Out, "%s  campaign %s: account %s is at its usage limit; resting until %s\n", now.Local().Format("15:04:05"), r.ID, acct, until.Local().Format("15:04"))
		case kind == "auth":
			r.Accounts.Park(acct, until)
			r.keepPark(acct, until, e.Note, now)
			fmt.Fprintf(r.Out, "%s  campaign %s: account %s's sign-in failed; it rests until it is signed in again (lattice accounts add %s) or unparked\n", now.Local().Format("15:04:05"), r.ID, acct, acct)
		case kind == "rate":
			refused[acct]++
		}
	}
	for _, a := range r.Accounts.Accounts {
		switch n := refused[a.Name]; {
		case n > 0:
			r.Accounts.Refused(a.Name, busy[a.Name]+n)
		case busy[a.Name] > 0 && r.Accounts.Parked(a.Name, now).IsZero():
			r.Accounts.Quiet(a.Name, busy[a.Name])
			// A round with nothing running under the account (it rests, or
			// its park just ended) is quiet because nothing was tried: it
			// teaches nothing, and must not lift what refusals taught, or the
			// queue bursts again when the park ends.
		}
	}
}

// keepPark writes a park to the file every campaign reads.
func (r *Runner) keepPark(acct string, until time.Time, why string, now time.Time) {
	if err := accounts.SavePark(r.AccountsHome, acct, accounts.Park{Until: until, Why: why}, now); err != nil {
		fmt.Fprintln(r.Out, "lattice campaign: keep account park:", err)
	}
}

// throttleAll is the campaign-wide backoff, when cells share one login.
func (r *Runner) throttleAll(evs []Event) {
	limited := 0
	for _, e := range evs {
		if kind, _ := accounts.Refusal(e.Note, e.At); e.Ev == EvFailed && kind != "" {
			limited++
		}
	}
	running := Counts(r.st)[Running]
	switch {
	case limited > 0:
		r.cap = max(1, (running+limited)/2)
	case r.cap > 0:
		r.cap++
		if r.MaxRunning <= 0 && r.cap > running*2+8 {
			r.cap = 0 // well clear of where it was refused: no cap but the ceiling
		}
	}
}

// room is how many more attempts may start under the running cap and
// MaxRunning; -1 is no limit.
func (r *Runner) room() int {
	lim := r.cap
	if r.MaxRunning > 0 && (lim == 0 || r.MaxRunning < lim) {
		lim = r.MaxRunning
	}
	if lim == 0 {
		return -1
	}
	return max(0, lim-Counts(r.st)[Running])
}

// withAccounts keeps of start the units the accounts have room for now:
// every shell unit, and goal units up to the room of their provider's
// accounts; a provider with none has no limit.
func (r *Runner) withAccounts(start []Unit, now time.Time) []Unit {
	if r.Accounts == nil {
		return start
	}
	busy := r.accountsBusy()
	room := map[string]int{}
	for _, p := range []string{accounts.Anthropic, accounts.OpenAI} {
		room[p] = r.Accounts.Room(busy, now, p)
	}
	out := start[:0:0]
	for _, u := range start {
		p := accounts.ProviderOf(u.Tool)
		if u.Goal == "" || room[p] != 0 {
			out = append(out, u)
			if u.Goal != "" && room[p] > 0 {
				room[p]--
			}
		}
	}
	return out
}

// markRefused flags the failed attempts that an account turned away, so
// they run again without using a retry. Only with accounts: under the box's
// own login there is no other account to run them under.
func (r *Runner) markRefused(evs []Event, now time.Time) {
	if r.Accounts == nil {
		return
	}
	for i, e := range evs {
		us := r.st.Units[e.Unit]
		if e.Ev != EvFailed || us.Account == "" || us.Refused >= MaxRefused {
			continue
		}
		if kind, _ := accounts.Refusal(e.Note, now); kind != "" {
			evs[i].Refused = true
		}
	}
}
