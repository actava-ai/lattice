package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
)

// quotaHome is a temporary lattice home with the named accounts signed
// in ("sub…" a subscription, "key" an Anthropic key, "okey" an OpenAI
// one), each with a secret no output may show.
func quotaHome(t *testing.T, names ...string) string {
	t.Helper()
	home := codexImportEnv(t)
	for _, n := range names {
		kind := accounts.OAuth
		switch n {
		case "key":
			kind = accounts.APIKey
		case "okey":
			kind = accounts.OpenAIKey
		}
		if err := accounts.Add(home, accounts.Account{Name: n, Kind: kind, Added: time.Now()}, "sk-ant-SECRETSECRETSECRET-"+n); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// weekAt is a reading of the week at used, as a call would return it.
func weekAt(used float64) *accounts.Reading {
	now := time.Now().UTC()
	return &accounts.Reading{At: now, Windows: []accounts.Window{{Name: accounts.Week, Used: used, Resets: now.Add(72 * time.Hour), At: now}}}
}

// lattice accounts test keeps what its one call said of the quota: a
// reading, that the tool named none, or, when the call failed, the old
// reading and what the tool said (never a secret, and no park). An API
// key has no quota to keep. The call is given: no test calls claude.
func TestAccountsTestKeepsTheReading(t *testing.T) {
	home := quotaHome(t, "sub", "key")
	var called []string
	calls := map[string]accountCall{
		"a reading": func(_ context.Context, a accounts.Account) (string, *accounts.Reading, error) {
			called = append(called, a.Name)
			return "OK", weekAt(0.71), nil
		},
		"no quota on the stream": func(context.Context, accounts.Account) (string, *accounts.Reading, error) { return "OK", nil, nil },
		"a failure": func(context.Context, accounts.Account) (string, *accounts.Reading, error) {
			return "API Error: 401 for sk-ant-oat01-SECRETSECRETSECRET", nil, errors.New("exit status 1")
		},
	}
	sub, key := accounts.Account{Name: "sub", Kind: accounts.OAuth}, accounts.Account{Name: "key", Kind: accounts.APIKey}
	record := func() accounts.Quota {
		t.Helper()
		q, err := accounts.LoadQuota(home)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := q["key"]; ok {
			t.Errorf("an API key has a quota record: %+v", q["key"])
		}
		return q["sub"]
	}
	if said, err := checkAccount(t.Context(), home, key, calls["a reading"]); err != nil || said != "OK" {
		t.Fatalf("key: %q, %v", said, err)
	}
	if said, err := checkAccount(t.Context(), home, sub, calls["a reading"]); err != nil || said != "OK" {
		t.Fatalf("sub: %q, %v", said, err)
	}
	if q := record(); len(q.Windows) != 1 || q.Windows[0].Used != 0.71 || q.From != "a check" || strings.Join(called, " ") != "key sub" {
		t.Fatalf("after a reading: %+v (called %v)", q, called)
	}
	if said, err := checkAccount(t.Context(), home, sub, calls["a failure"]); err == nil || !strings.Contains(said, "401") {
		t.Fatalf("a failed call: %q, %v", said, err)
	}
	q := record()
	if len(q.Windows) != 1 || q.Windows[0].Used != 0.71 || q.Failed != "API Error: 401 for …" || q.FailedAt.IsZero() {
		t.Errorf("after a failed call: %+v, want the old reading and what the tool said without its token", q)
	}
	if parks, _ := accounts.LoadParks(home); len(parks) != 0 {
		t.Errorf("a failed read parked the account: %+v", parks)
	}
	if _, err := checkAccount(t.Context(), home, sub, calls["no quota on the stream"]); err != nil {
		t.Fatal(err)
	}
	// The week it read before is still ahead of its reset, so it stays;
	// the failure before this reading is forgotten.
	if q := record(); q.Failed != "" || len(q.Windows) != 1 || q.From != "a check" {
		t.Errorf("after a call that named no quota: %+v", q)
	}
	lines := strings.Join(quotaLinesOf(home, sub, time.Now()), "\n")
	if !strings.Contains(lines, "week: 71% used, resets ") || !strings.Contains(lines, "read under a minute ago") {
		t.Errorf("test prints %q under the account", lines)
	}
	// A call cut off for taking too long says so, not how it was killed.
	late, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := checkAccount(late, home, sub, func(context.Context, accounts.Account) (string, *accounts.Reading, error) {
		return "", nil, errors.New("signal: killed")
	}); err == nil {
		t.Fatal("a call cut off is no error")
	}
	if q := record(); q.Failed != "its tool gave no answer in time" || len(q.Windows) != 1 {
		t.Errorf("after a call cut off: %+v", q)
	}
}

// With no account signed in, lattice accounts test asks this machine's
// own login and keeps its reading under "this machine"; a name that is
// not signed in is an error, not a call.
func TestAccountsTestTargets(t *testing.T) {
	home := quotaHome(t)
	as, err := testTargets(home, nil)
	if err != nil || len(as) != 1 || as[0] != machineAccount {
		t.Fatalf("no accounts: %+v, %v", as, err)
	}
	if _, err := testTargets(home, []string{"ghost"}); err == nil {
		t.Error("an unknown name is no error")
	}
	if _, err := checkAccount(t.Context(), home, as[0], func(context.Context, accounts.Account) (string, *accounts.Reading, error) {
		return "OK", weekAt(0.07), nil
	}); err != nil {
		t.Fatal(err)
	}
	out := captureOut(t, func() error { return accountsLs(t.Context(), nil) })
	for _, want := range []string{"this machine     no account signed in: the Claude login of this machine", "    week: 7% used, resets ", "    read under a minute ago",
		"campaign's units never do"} {
		if !strings.Contains(out, want) {
			t.Errorf("ls with no account lacks %q:\n%s", want, out)
		}
	}
	home = quotaHome(t, "sub", "key")
	if as, _ := testTargets(home, nil); len(as) != 2 {
		t.Errorf("every account: %+v", as)
	}
	if as, _ := testTargets(home, []string{"sub"}); len(as) != 1 || as[0].Name != "sub" {
		t.Errorf("one account: %+v", as)
	}
}

// lattice accounts ls prints each account's quota under its line, an API
// key's spend from the campaigns' logs, and --json the same data; no
// secret in either.
func TestAccountsLsTextAndJSON(t *testing.T) {
	home := quotaHome(t, "sub", "sub2", "key", "okey")
	now := time.Now()
	if err := accounts.SaveReading(home, "sub", accounts.Reading{At: now.Add(-3 * time.Minute), From: "a unit of campaign c1", Plan: "max", Windows: []accounts.Window{
		{Name: accounts.FiveHour, Used: 0.42, Resets: now.Add(2 * time.Hour)}, {Name: accounts.Week, Used: 0.71, Resets: now.Add(72 * time.Hour)}}}); err != nil {
		t.Fatal(err)
	}
	log := campaign.Log{Path: filepath.Join(campaign.Dir(home, "c1"), "state.jsonl")}
	if err := log.Append(
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Account: "key"},
		campaign.Event{At: now, Ev: campaign.EvDone, Unit: "a", Attempt: 1, SpendUSD: 12.40},
	); err != nil {
		t.Fatal(err)
	}
	text := captureOut(t, func() error { return accountsLs(t.Context(), nil) })
	rest := text
	for _, want := range []string{
		"key ", "    pay as you go: $12.40 through lattice today, $12.40 in the last 7 days",
		"okey ", "    pay as you go\n",
		"sub ", "    5-hour: 42% used, resets ", "    week: 71% used, resets ", "    read 3 min ago",
		"sub2 ", "    quota not read yet: lattice accounts test sub2 reads it",
	} {
		i := strings.Index(rest, want)
		if i < 0 {
			t.Fatalf("ls lacks %q (in this order):\n%s", want, text)
		}
		rest = rest[i+len(want):]
	}
	js := captureOut(t, func() error { return accountsLs(t.Context(), []string{"--json"}) })
	var es []accounts.Entry
	if err := json.Unmarshal([]byte(js), &es); err != nil || len(es) != 4 {
		t.Fatalf("--json: %v\n%s", err, js)
	}
	by := map[string]accounts.Entry{}
	for _, e := range es {
		by[e.Name] = e
	}
	if s := by["key"].Spend; s == nil || s.Today != 12.40 || by["key"].Quota != nil {
		t.Errorf("--json key: %+v", by["key"])
	}
	if q := by["sub"].Quota; q == nil || len(q.Windows) != 2 || q.Windows[0].Name != accounts.FiveHour || q.Windows[0].Used != 0.42 || q.From != "a unit of campaign c1" || q.Plan != "max" {
		t.Errorf("--json sub: %+v", by["sub"].Quota)
	}
	if by["sub2"].Quota != nil || by["okey"].Spend != nil || by["sub2"].State != accounts.StateOK {
		t.Errorf("--json sub2 %+v, okey %+v", by["sub2"], by["okey"])
	}
	if strings.Contains(text+js, "SECRET") {
		t.Errorf("a secret in the output:\n%s\n%s", text, js)
	}
	if err := accountsLs(t.Context(), []string{"extra"}); !errors.Is(err, errUsage) {
		t.Errorf("ls extra: %v, want a usage error", err)
	}
}

// What a `claude -p --output-format stream-json` call printed: what
// Claude said, the quota on its stream, whether it failed; a CLI that
// printed no result failed with its last plain line.
func TestClaudeSaidFromAccountCallOutput(t *testing.T) {
	const limits = `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1796716800,"rateLimitType":"seven_day","unifiedWindows":{"seven_day":{"utilization":0.07,"resetsAt":1796716800,"status":"allowed"}}}}`
	for _, tc := range []struct {
		name, out, said string
		failed          bool
		used            float64 // the week's share; -1 for no reading
	}{
		{"a reply with its quota", `{"type":"system","subtype":"init"}` + "\n" + limits + "\n" + `{"type":"assistant","message":{"content":[{"type":"text","text":"OK"}]}}` + "\n" +
			`{"type":"result","subtype":"success","is_error":false,"result":"OK","num_turns":1}` + "\n", "OK", false, 0.07},
		{"a reply with none (an API key)", `{"type":"result","subtype":"success","is_error":false,"result":"OK"}`, "OK", false, -1},
		{"a refused sign-in", `{"type":"result","subtype":"success","is_error":true,"result":"Failed to authenticate. API Error: 401"}`, "Failed to authenticate. API Error: 401", true, -1},
		{"the CLI itself failed", "some warning\nerror: unknown option '--output-format'\n", "error: unknown option '--output-format'", true, -1},
		{"nothing at all", "", "", true, -1},
	} {
		said, quota, failed := claudeSaid([]byte(tc.out))
		if said != tc.said || failed != tc.failed {
			t.Errorf("%s: said %q failed %v, want %q %v", tc.name, said, failed, tc.said, tc.failed)
		}
		switch {
		case tc.used < 0 && quota != nil:
			t.Errorf("%s: a reading %+v from a stream with none", tc.name, quota)
		case tc.used >= 0 && (quota == nil || len(quota.Windows) != 1 || quota.Windows[0].Name != accounts.Week || quota.Windows[0].Used != tc.used):
			t.Errorf("%s: reading %+v, want the week at %v", tc.name, quota, tc.used)
		}
	}
}

// A ChatGPT login's quota is in the rollout file its saved call wrote:
// the newest one written since the call started is read, then deleted;
// an older session's file is neither read nor touched.
func TestTakeRolloutOfAnAccountCall(t *testing.T) {
	const count = `{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":3.0,"window_minutes":300,"resets_at":1796644343},"secondary":{"used_percent":0.0,"window_minutes":10080,"resets_at":1797231143},"plan_type":"plus"}}}`
	write := func(t *testing.T, home, name, body string, at time.Time) string {
		t.Helper()
		p := filepath.Join(home, "sessions", "2026", "12", "07", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	started := time.Now().Add(-10 * time.Second)
	home := t.TempDir()
	old := write(t, home, "rollout-old.jsonl", strings.ReplaceAll(count, "3.0", "99.0"), started.Add(-time.Hour))
	mine := write(t, home, "rollout-new.jsonl", `{"type":"session_meta"}`+"\n"+count+"\n", started.Add(5*time.Second))
	r := takeRollout(home, started, time.Now())
	if r == nil || r.Plan != "plus" || len(r.Windows) != 2 || r.Windows[0].Name != accounts.FiveHour || r.Windows[0].Used != 0.03 || r.Windows[1].Name != accounts.Week {
		t.Fatalf("reading %+v, want the 5-hour window at 3%% and the week, plan plus", r)
	}
	if _, err := os.Stat(mine); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the call's rollout is still there: %v", err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("an older session's rollout was touched: %v", err)
	}
	if r := takeRollout(home, started, time.Now()); r != nil {
		t.Errorf("a second take read %+v from an older session", r)
	}
	if r := takeRollout(t.TempDir(), started, time.Now()); r != nil {
		t.Errorf("no sessions folder: %+v", r)
	}
	// Codex's own index of sessions is not lattice's to touch, and the date
	// folders go only when the call's rollout was all they held.
	index := filepath.Join(home, "session_index.jsonl")
	if err := os.WriteFile(index, []byte(`{"id":"x"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "sessions", "2026", "12", "07")); err != nil {
		t.Errorf("a date folder that still holds a session is gone: %v", err)
	}
	fresh := t.TempDir()
	if err := os.WriteFile(filepath.Join(fresh, "session_index.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, fresh, "rollout-only.jsonl", count+"\n", started.Add(time.Second))
	if r := takeRollout(fresh, started, time.Now()); r == nil {
		t.Fatal("no reading from a fresh login's rollout")
	}
	if left, _ := filepath.Glob(filepath.Join(fresh, "sessions", "*")); len(left) != 0 {
		t.Errorf("empty date folders are left behind: %v", left)
	}
	for _, keep := range []string{filepath.Join(fresh, "sessions"), filepath.Join(fresh, "session_index.jsonl"), index} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("the cleanup removed %s: %v", keep, err)
		}
	}
	silent := write(t, home, "rollout-silent.jsonl", `{"type":"event_msg","payload":{"type":"token_count"}}`+"\n", started.Add(time.Second))
	if r := takeRollout(home, started, time.Now()); r != nil {
		t.Errorf("a rollout with no rate limits: %+v", r)
	}
	if _, err := os.Stat(silent); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a rollout with no rate limits is still there: %v", err)
	}
}

// The home view has the accounts with no campaign running, and with no
// account signed in this machine's own login stands in.
func TestHomeShowsAccountsWithNoCampaign(t *testing.T) {
	home := quotaHome(t)
	snap, err := (&homeSource{home: home}).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "idle" || len(snap.Accounts) != 1 || snap.Accounts[0].Name != accounts.ThisMachine || snap.Accounts[0].Kind != accounts.Machine {
		t.Fatalf("idle home with no account: state %s, accounts %+v", snap.State, snap.Accounts)
	}
	home = quotaHome(t, "sub", "key")
	if err := accounts.SaveReading(home, "sub", *weekAt(0.71)); err != nil {
		t.Fatal(err)
	}
	snap, err = (&homeSource{home: home}).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "idle" || len(snap.Accounts) != 2 || snap.Accounts[1].Name != "sub" || !snap.Accounts[1].Quota.Read() || snap.Accounts[0].Spend == nil {
		t.Fatalf("idle home with accounts: state %s, accounts %+v", snap.State, snap.Accounts)
	}
}

// r on the accounts page makes the call lattice accounts test makes, and
// the next snapshot shows what it kept: the reading, or after a failed
// call the old reading and the failure.
func TestHomeReadsAccountQuota(t *testing.T) {
	home := quotaHome(t, "sub")
	fail := false
	src := &homeSource{home: home, quota: quotaReader{call: func(_ context.Context, a accounts.Account) (string, *accounts.Reading, error) {
		if fail {
			return "API Error: 529 overloaded", nil, errors.New("exit status 1")
		}
		return "OK", weekAt(0.71), nil
	}}}
	if err := src.ReadQuota(t.Context(), "sub"); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := src.ReadQuota(t.Context(), "sub"); err == nil {
		t.Error("a failed call is no error")
	}
	if err := src.ReadQuota(t.Context(), "ghost"); err == nil {
		t.Error("an unknown account is no error")
	}
	snap, err := src.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	e := snap.Accounts[0]
	if !e.Quota.Read() || e.Quota.Windows[0].Used != 0.71 || e.State != accounts.StateOK || e.FailedLine(time.Now()) != "the last read failed under a minute ago: API Error: 529 overloaded" {
		t.Errorf("after a read and a failed read: %+v, quota %+v", e.Status, e.Quota)
	}
}
