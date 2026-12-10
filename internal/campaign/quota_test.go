package campaign

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/pool"
)

// quotaOf is the reading agent a's status carries: its account's ("" for
// an agent with none), nil when the fake pool has none for it.
func (p *fakePool) quotaOf(a pool.Agent) *accounts.Reading {
	if r, ok := p.quota[a.Env["LATTICE_ACCOUNT"]]; ok {
		return &r
	}
	return nil
}

func weekReading(used float64, at time.Time) accounts.Reading {
	return accounts.Reading{At: at, Windows: []accounts.Window{{Name: accounts.Week, Used: used, Resets: at.Add(72 * time.Hour), At: at}}}
}

// The runner keeps the reading a unit's pod reports under the account the
// attempt ran under, so the accounts' quota is current while units run; an
// account whose units reported none has no record.
func TestRunnerKeepsQuotaUnderTheAttemptsAccount(t *testing.T) {
	fp := newFakePool()
	at := time.Now().UTC().Truncate(time.Second)
	fp.quota = map[string]accounts.Reading{"alpha": weekReading(0.71, at)}
	r := newRunner(t, goals, fp, 4, 10)
	r.Accounts = accounts.NewBalancer([]accounts.Account{{Name: "alpha", Kind: accounts.OAuth}, {Name: "beta", Kind: accounts.OAuth}})
	r.AccountsHome = t.TempDir()
	drive(t, r, 40)
	q, err := accounts.LoadQuota(r.AccountsHome)
	if err != nil {
		t.Fatal(err)
	}
	alpha, ok := q["alpha"]
	if !ok || len(alpha.Windows) != 1 || alpha.Windows[0].Used != 0.71 || !alpha.At.Equal(at) || alpha.From != "a unit of campaign c" {
		t.Errorf("alpha's record %+v (%v), want the week at 71%% from a unit of this campaign", alpha, ok)
	}
	if _, ok := q["beta"]; ok || len(q) != 1 {
		t.Errorf("records %+v: want alpha's only", q)
	}
}

// A unit with no account ran under its box's own login. That is this
// machine's login only on the local box: a worker pod's reading is no
// account of the user's, and is not kept.
func TestRunnerQuotaOfAUnitWithNoAccount(t *testing.T) {
	const two = "[campaign]\npool = \"p\"\nretries = \"0\"\n[unit.think]\ncount = \"2\"\ngoal = \"think {i}\"\n"
	at := time.Now().UTC().Truncate(time.Second)
	for _, tc := range []struct {
		name  string
		local bool
		want  bool
	}{
		{"on this machine: kept under this machine", true, true},
		{"in a worker pod: not kept", false, false},
	} {
		fp := newFakePool()
		fp.quota = map[string]accounts.Reading{"": weekReading(0.07, at)}
		if tc.local {
			fp.workers[LocalBox], fp.ready[LocalBox] = 4, time.Time{}
		}
		r := newRunner(t, two, fp, 4, 10)
		r.AccountsHome = t.TempDir()
		drive(t, r, 40)
		for unit, us := range r.State().Units {
			if (us.Box == LocalBox) != tc.local {
				t.Fatalf("%s: unit %s ran in %s", tc.name, unit, us.Box)
			}
		}
		q, err := accounts.LoadQuota(r.AccountsHome)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := q[accounts.ThisMachine]; ok != tc.want || len(q) > 1 || (ok && got.Windows[0].Used != 0.07) {
			t.Errorf("%s: records %+v", tc.name, q)
		}
	}
}

// What lattice spent under an account comes from the campaigns' logs: an
// attempt's start names its account, its end its spend; today is since
// this machine's midnight, the week the last seven days, over every
// campaign; an attempt with no account is no account's spend.
func TestAccountSpendFromCampaignLogs(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.Local)
	today, yesterday, old := now.Add(-2*time.Hour), now.Add(-20*time.Hour), now.Add(-8*24*time.Hour)
	logs := map[string][]Event{
		"c1": {
			{At: today, Ev: EvStarted, Unit: "a", Attempt: 1, Account: "key"},
			{At: today, Ev: EvFailed, Unit: "a", Attempt: 1, SpendUSD: 0.40}, // a failed attempt's spend counts
			{At: today, Ev: EvStarted, Unit: "a", Attempt: 2, Account: "sub"},
			{At: today, Ev: EvDone, Unit: "a", Attempt: 2, SpendUSD: 1.00},
			{At: yesterday, Ev: EvStarted, Unit: "b", Attempt: 1, Account: "key"},
			{At: yesterday, Ev: EvDone, Unit: "b", Attempt: 1, SpendUSD: 2.00},
			{At: today, Ev: EvStarted, Unit: "c", Attempt: 1}, // a shell unit, or one under no account
			{At: today, Ev: EvDone, Unit: "c", Attempt: 1, SpendUSD: 9.00},
		},
		"c2": {
			{At: old, Ev: EvStarted, Unit: "a", Attempt: 1, Account: "key"},
			{At: old, Ev: EvDone, Unit: "a", Attempt: 1, SpendUSD: 50.00}, // before the week
			{At: yesterday, Ev: EvStarted, Unit: "b", Attempt: 1, Account: "key"},
			{At: today, Ev: EvDone, Unit: "b", Attempt: 1, SpendUSD: 12.00}, // counted when it ended
		},
	}
	for id, evs := range logs {
		if err := (Log{Path: filepath.Join(Dir(home, id), "state.jsonl")}).Append(evs...); err != nil {
			t.Fatal(err)
		}
	}
	got := AccountSpend(home, now)
	want := map[string]accounts.Spend{"key": {Today: 12.40, Week: 14.40}, "sub": {Today: 1, Week: 1}}
	if len(got) != len(want) {
		t.Fatalf("spend %+v, want %+v", got, want)
	}
	for name, w := range want {
		if g := got[name]; g.Today < w.Today-1e-9 || g.Today > w.Today+1e-9 || g.Week < w.Week-1e-9 || g.Week > w.Week+1e-9 {
			t.Errorf("account %s: %+v, want %+v", name, g, w)
		}
	}
	if len(AccountSpend(t.TempDir(), now)) != 0 {
		t.Error("no campaigns: some spend")
	}
}

// While a unit runs, its account's reading is kept at most once a
// quotaEvery; the reading its attempt ends with is always kept, since it
// may be the one that says the account is used up.
func TestRunnerQuotaKeepsTheLastReadingOfAnAttempt(t *testing.T) {
	const one = "[campaign]\npool = \"p\"\nretries = \"0\"\n[unit.think]\ncount = \"1\"\ngoal = \"think\"\n"
	fp := newFakePool()
	fp.hold = map[string]bool{"think": true}
	at := time.Now().UTC().Truncate(time.Second)
	r := newRunner(t, one, fp, 4, 10)
	r.Accounts = accounts.NewBalancer([]accounts.Account{{Name: "alpha", Kind: accounts.OAuth}})
	r.AccountsHome = t.TempDir()
	kept := func() float64 {
		t.Helper()
		q, err := accounts.LoadQuota(r.AccountsHome)
		if err != nil {
			t.Fatal(err)
		}
		if len(q["alpha"].Windows) == 0 {
			return -1
		}
		return q["alpha"].Windows[0].Used
	}
	step := func(used float64, after time.Duration) {
		t.Helper()
		fp.mu.Lock()
		fp.quota = map[string]accounts.Reading{"alpha": weekReading(used, at.Add(after))}
		fp.mu.Unlock()
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for range 10 { // a pod starts, then takes the unit
		if r.State().Units["think"].State == Running {
			break
		}
		step(0.10, 0)
	}
	if us := r.State().Units["think"]; us.State != Running || us.Account != "alpha" {
		t.Fatalf("the unit did not start under alpha: %+v", us)
	}
	for _, tc := range []struct {
		name  string
		used  float64
		after time.Duration
		ends  bool
		want  float64
	}{
		{"the first reading of a running unit", 0.10, 0, false, 0.10},
		{"one a few seconds newer waits", 0.11, 5 * time.Second, false, 0.10},
		{"one quotaEvery newer is kept", 0.12, quotaEvery, false, 0.12},
		{"the attempt's last reading is kept at once", 1.00, quotaEvery + 2*time.Second, true, 1.00},
	} {
		if tc.ends {
			fp.mu.Lock()
			fp.hold = nil
			fp.mu.Unlock()
		}
		step(tc.used, tc.after)
		if got := kept(); got != tc.want {
			t.Errorf("%s: kept %v, want %v", tc.name, got, tc.want)
		}
	}
}
