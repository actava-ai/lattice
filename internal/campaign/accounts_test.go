package campaign

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
)

const goals = `
[campaign]
pool = "p"
retries = "0"
[unit.think]
count = "20"
goal = "think {i}"
`

// Goal units spread over the accounts, each cell told only which variable
// holds its account's secret; a usage limit parks that account (for every
// campaign) without using the unit's retry, and its work goes elsewhere.
func TestCellsSpreadOverAccounts(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, goals, fp, 4, 10)
	r.Accounts = accounts.NewBalancer([]accounts.Account{{Name: "alpha", Kind: accounts.OAuth}, {Name: "beta", Kind: accounts.APIKey}})
	r.AccountsHome = t.TempDir()
	reset := time.Now().Add(3 * time.Hour).Unix()
	fp.refuse = map[string]string{"think-001": fmt.Sprintf("Claude AI usage limit reached|%d", reset)}
	drive(t, r, 40)
	by := map[string]int{}
	for _, a := range fp.agents {
		by[a.Env["LATTICE_ACCOUNT"]]++
		if a.Env["LATTICE_ACCOUNT_VAR"] == "" || !strings.HasPrefix(a.Argv[2], accounts.Shell) {
			t.Fatalf("cell %s not set up for its account: %v %q", a.Name, a.Env, a.Argv)
		}
	}
	us := r.State().Units["think-001"]
	if us.State != Done || us.Fails != 0 || us.Refused != 1 {
		t.Errorf("think-001: %+v; want done, the refusal not a failure", us)
	}
	if us.Account != "beta" {
		t.Errorf("think-001 retried under %s, want beta while alpha rests", us.Account)
	}
	if by["alpha"] == 0 || by["beta"] <= by["alpha"] {
		t.Errorf("cells by account %v: want both used, beta more once alpha rests", by)
	}
	parks, _ := accounts.LoadParks(r.AccountsHome)
	if p, ok := parks["alpha"]; !ok || p.Until.Unix() != reset {
		t.Errorf("shared parks %+v: want alpha until the reset the API gave", parks)
	}
}

// A log written before refusals were recorded means what it meant: a 401
// that failed a unit then stays a failure on replay, and a finished
// campaign does not come back as running.
func TestOldFailuresStayFailures(t *testing.T) {
	spec := mustParse(t, goals)
	at := time.Now()
	evs := []Event{
		{At: at, Ev: EvStarted, Unit: "think-001", Attempt: 1, Account: "alpha"},
		{At: at, Ev: EvFailed, Unit: "think-001", Attempt: 1, Note: "failed: Failed to authenticate. API Error: 401"},
	}
	if us := Replay(spec, evs).Units["think-001"]; us.State != Failed || us.Refused != 0 {
		t.Errorf("replayed old 401: %+v; want failed, as recorded", us)
	}
	evs[1].Refused = true
	if us := Replay(spec, evs).Units["think-001"]; us.State != Pending || us.Refused != 1 || us.Fails != 0 {
		t.Errorf("replayed recorded refusal: %+v; want pending again, no retry used", us)
	}
}

// A unit gets an account of its tool's provider: Claude units an
// Anthropic one, Codex units an OpenAI one; a ChatGPT login too old to copy
// into a worker pod keeps its units off the pods.
func TestAccountsByProvider(t *testing.T) {
	const mixed = "[campaign]\npool = \"p\"\nretries = \"0\"\n[unit.u]\ncount = \"8\"\ngoal = \"g {i}\"\ntools = [\"claude\", \"codex\"]\n"
	as := []accounts.Account{{Name: "alpha", Kind: accounts.OAuth}, {Name: "plus", Kind: accounts.ChatGPT}}
	fp := newFakePool()
	r := newRunner(t, mixed, fp, 4, 10)
	r.Accounts, r.AccountsHome = accounts.NewBalancer(as), t.TempDir()
	drive(t, r, 40)
	for _, a := range fp.agents {
		codex := strings.Contains(a.Argv[2], "codex exec")
		if want := map[bool]string{true: "plus", false: "alpha"}[codex]; a.Env["LATTICE_ACCOUNT"] != want {
			t.Errorf("%s (codex %v) ran under %q, want %s", a.Name, codex, a.Env["LATTICE_ACCOUNT"], want)
		}
	}

	fp = newFakePool()
	r = newRunner(t, mixed, fp, 4, 10)
	r.Accounts, r.AccountsHome = accounts.NewBalancer(as), t.TempDir()
	r.Ships = func(a accounts.Account) bool { return a.Kind != accounts.ChatGPT }
	for range 20 {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range fp.agents {
		if strings.Contains(a.Argv[2], "codex exec") {
			t.Errorf("%s went to a worker pod under a login too old to copy", a.Name)
		}
	}
	if sum := Summarize(r.Spec, r.State()); sum.Done != 4 || sum.Pending != 4 {
		t.Errorf("summary %+v: want the 4 Claude units done, the 4 Codex units waiting", sum)
	}
}

// A burst of "You've hit your usage limit" with no reset time (seen live
// 2026-12-01: ~100 of 200 cells started in one second) parks each account
// once, for a short probe, not an hour: the campaign goes on minutes later.
func TestBurstRefusalProbesSoon(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, goals, fp, 4, 10)
	r.Accounts = accounts.NewBalancer([]accounts.Account{{Name: "alpha", Kind: accounts.OAuth}, {Name: "beta", Kind: accounts.OAuth}})
	r.AccountsHome = t.TempDir()
	fp.refuse = map[string]string{}
	for i := 1; i <= 8; i++ {
		fp.refuse[fmt.Sprintf("think-%03d", i)] = "failed: You've hit your usage limit"
	}
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	clock := start
	r.Now = func() time.Time { return clock }
	for range 200 {
		done, err := r.Step(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
		clock = clock.Add(15 * time.Second)
	}
	if sum := Summarize(r.Spec, r.State()); sum.Done != 20 {
		t.Fatalf("summary %+v: want all 20 done", sum)
	}
	if took := clock.Sub(start); took > 15*time.Minute {
		t.Errorf("took %v: a burst refusal parked an account for longer than a probe", took)
	}
	out := r.Out.(*strings.Builder).String()
	if n := strings.Count(out, "no reset time"); n == 0 || n > 2 {
		t.Errorf("parks printed %d times, want once per account:\n%s", n, out)
	}
}

// What load-driven refusals taught an account survives its park: the
// quiet rounds while it rests run nothing under it and lift nothing, so
// the queue does not burst again when the park ends.
func TestTaughtLimitSurvivesAPark(t *testing.T) {
	fp := newFakePool()
	fp.refuseOver, fp.refuseLine = 20, "failed: You've hit your usage limit"
	r := newRunner(t, "[campaign]\npool = \"p\"\nretries = \"0\"\n[unit.u]\ncount = \"200\"\ngoal = \"g {i}\"\n", fp, 50, 10)
	r.Accounts = accounts.NewBalancer([]accounts.Account{{Name: "alpha", Kind: accounts.OAuth}})
	r.AccountsHome = t.TempDir()
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r.Now = func() time.Time { return clock }
	alpha := r.Accounts.Accounts[0]
	step := func() {
		t.Helper()
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(5 * time.Second)
	}
	for r.Accounts.Limit(alpha) == 0 {
		if step(); clock.Sub(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)) > time.Minute {
			t.Fatal("no refusal taught a limit")
		}
	}
	taught := r.Accounts.Limit(alpha)
	for !r.Accounts.Parked("alpha", clock).IsZero() {
		step()
	}
	if got := r.Accounts.Limit(alpha); got == 0 || got > taught {
		t.Fatalf("limit after the park %d, want what refusals taught (%d)", got, taught)
	}
	before := fp.starts
	step()
	if n := fp.starts - before; n == 0 || n > taught {
		t.Errorf("%d cells started when the park ended, want at most the taught %d", n, taught)
	}
}

// A worker pod started before an account was added or signed in again
// (a resumed campaign's) takes no new cells, since one there would fail
// its sign-in and rest a working account for a day; it stops, and fresh
// pods run the campaign.
func TestStalePodTakesNoCells(t *testing.T) {
	fp := newFakePool()
	fp.workers["c-w001"] = 4 // from before the resume
	r := newRunner(t, goals, fp, 4, 10)
	r.Accounts = accounts.NewBalancer([]accounts.Account{{Name: "alpha", Kind: accounts.OAuth}, {Name: "beta", Kind: accounts.OAuth}})
	r.AccountsHome = t.TempDir()
	r.Stale = func(box string) bool { return box == "c-w001" }
	drive(t, r, 40)
	for name, box := range fp.boxOf {
		if box == "c-w001" {
			t.Errorf("%s ran in the stale pod", name)
		}
	}
	if _, ok := fp.workers["c-w001"]; ok {
		t.Error("the stale pod is still up")
	}
	if sum := Summarize(r.Spec, r.State()); sum.Done != 20 {
		t.Errorf("summary %+v: want all 20 done in fresh pods", sum)
	}
}

// A retry runs under another account than the attempt that failed, while
// one will take it: when the failure was the account's own (a limit lattice
// did not recognise), the same account would only refuse again.
func TestRetryAvoidsTheAccountThatFailed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		accts []accounts.Account
		want  func(first, retry string) bool
	}{
		{"another account takes it", []accounts.Account{{Name: "alpha", Kind: accounts.OAuth}, {Name: "beta", Kind: accounts.OAuth}},
			func(first, retry string) bool { return retry != first }},
		{"the only account runs it again", []accounts.Account{{Name: "alpha", Kind: accounts.OAuth}},
			func(first, retry string) bool { return retry == first }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fp := newFakePool()
			r := newRunner(t, strings.Replace(goals, `retries = "0"`, `retries = "1"`, 1), fp, 4, 10)
			r.Accounts = accounts.NewBalancer(tc.accts)
			r.AccountsHome = t.TempDir()
			fp.refuse = map[string]string{"think-001": "failed: python3: not found"} // not a refusal: it counts
			drive(t, r, 40)
			var tried []string
			for _, a := range fp.agents {
				if strings.HasSuffix(a.Name, "-think-001-1") || strings.HasSuffix(a.Name, "-think-001-2") {
					tried = append(tried, a.Env["LATTICE_ACCOUNT"])
				}
			}
			if len(tried) != 2 || !tc.want(tried[0], tried[1]) {
				t.Errorf("think-001 ran under %v", tried)
			}
		})
	}
}
