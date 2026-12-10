package accounts

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Accounts are registered with their secret in an owner-only file; a cell
// is told only which variable holds its secret.
func TestAddLoadRemove(t *testing.T) {
	home := t.TempDir()
	if err := Add(home, Account{Name: "work-max", Kind: OAuth}, " sk-ant-oat01-abc \n"); err != nil {
		t.Fatal(err)
	}
	if err := Add(home, Account{Name: "api", Kind: APIKey, Max: 40}, "sk-ant-api03-xyz"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Account{{Name: "Bad", Kind: OAuth}, {Name: "x", Kind: "cookie"}} {
		if Add(home, bad, "s") == nil {
			t.Errorf("added %+v", bad)
		}
	}
	as, err := Load(home)
	if err != nil || len(as) != 2 || as[0].Name != "api" || as[1].Var() != "LATTICE_ACCT_WORK_MAX" {
		t.Fatalf("load: %+v %v", as, err)
	}
	if fi, err := os.Stat(secretPath(home, "work-max")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("secret file: %v %v", fi.Mode(), err)
	}
	env, err := Env(home, as)
	if err != nil || env["LATTICE_ACCT_WORK_MAX"] != "sk-ant-oat01-abc" || env["LATTICE_ACCT_API"] != "sk-ant-api03-xyz" {
		t.Errorf("env %v %v", env, err)
	}
	cell := CellEnv(as[0])
	if cell["LATTICE_ACCOUNT_ENV"] != "ANTHROPIC_API_KEY" || strings.Contains(strings.Join(mapValues(cell), " "), "sk-ant") {
		t.Errorf("cell env %v: want the variable's name, never the secret", cell)
	}
	if err := Remove(home, "api"); err != nil {
		t.Fatal(err)
	}
	if as, _ := Load(home); len(as) != 1 {
		t.Errorf("after remove: %+v", as)
	}
	if _, err := os.Stat(secretPath(home, "api")); !os.IsNotExist(err) {
		t.Error("removed account's secret is still on disk")
	}
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// Cells go to the least loaded account for its room; a refused account
// halves and recovers; a parked one gets none until its time.
func TestBalance(t *testing.T) {
	now := time.Date(2026, 11, 30, 14, 0, 0, 0, time.Local)
	b := NewBalancer([]Account{{Name: "a", Kind: OAuth}, {Name: "b", Kind: OAuth, Max: 10}, {Name: "c", Kind: OAuth}})
	running := map[string]int{}
	for range 30 {
		a, ok := b.Pick(running, now, nil)
		if !ok {
			t.Fatal("no account with room")
		}
		running[a.Name]++
	}
	if running["b"] != 3 || running["a"]+running["c"] != 27 || running["a"]-running["c"] > 1 {
		t.Errorf("30 cells spread %v: want each about 27%% of its room (b: 3 of 10; a and c: 13 or 14 of 50)", running)
	}
	b.Refused("a", running["a"])
	if b.Limit(Account{Name: "a"}) != running["a"]/2 {
		t.Errorf("after a refusal at %d: limit %d, want half", running["a"], b.Limit(Account{Name: "a"}))
	}
	if a, _ := b.Pick(running, now, nil); a.Name == "a" {
		t.Error("a full account still picked")
	}
	b.Park("c", now.Add(time.Hour))
	if a, _ := b.Pick(running, now, nil); a.Name != "b" {
		t.Errorf("with a full and c parked: %s, want b", a.Name)
	}
	if got := b.Room(running, now, Anthropic); got != 7 {
		t.Errorf("room %d, want b's 7", got)
	}
	if a, _ := b.Pick(running, now.Add(2*time.Hour), nil); a.Name != "c" {
		t.Errorf("after c's park ends: %s, want c", a.Name)
	}
	for range 30 {
		b.Quiet("a", 7)
	}
	if b.Limit(Account{Name: "a"}) != 0 {
		t.Errorf("long after the refusal: limit %d, want none", b.Limit(Account{Name: "a"}))
	}
}

// What a failed cell said decides: a usage limit parks until the time it
// gave, a rate limit backs off, anything else is the cell's own.
func TestRefusal(t *testing.T) {
	now := time.Date(2026, 11, 30, 14, 0, 0, 0, time.Local)
	for note, want := range map[string]string{
		"failed: Claude AI usage limit reached|1764547200":       "usage",
		"failed: 5-hour limit reached ∙ resets 3pm":              "usage",
		"failed: API Error: 429 {\"type\":\"rate_limit_error\"}": "rate",
		"failed: overloaded_error":                               "rate",
		"failed: python3: not found":                             "",
		"failed: lattice: claude did not finish cleanly: Failed to authenticate. API Error: 401 OAuth access token is invalid.": "auth",
		// Codex, as `codex exec --json` ends a refused turn.
		"failed: unexpected status 401 Unauthorized: Incorrect API key provided: sk-x, auth error code: invalid_api_key": "auth",
		"failed: You've hit your usage limit. Try again at 3pm.":                                                         "usage",
		"failed: exceeded retry limit, last status: 429 Too Many Requests":                                               "rate",
		"failed: insufficient_quota: You exceeded your current quota":                                                    "usage",
		// Claude Code's own words for a spent 5-hour or weekly allowance.
		"failed: lattice: the agent did not finish cleanly: You've hit your 5-hour limit · resets 4:20am (UTC)": "usage",
		"failed: You've hit your weekly limit · resets Dec 5, 9am (Europe/London)":                              "usage",
		"failed: you hit your target score":         "",
		"failed: You've hit your rate limit":        "rate",
		"failed: you hit your context window limit": "",
		"failed: We hit your API, then a limit":     "",
		// An agent's own turn limit and a number inside a name are not a refusal.
		"failed: max turns limit reached":                                   "",
		"failed: maximum turns limit reached":                               "",
		"failed: turn limit reached":                                        "",
		"failed: max_turns limit reached":                                   "",
		"failed: open /lattice/results/c/fund-429/summary.md: no such file": "",
		"lost: its worker pod tech-eow-w529 is gone":                        "",
		"failed: exit status 1529":                                          "",
		"failed: exit status 4290":                                          "",
		"failed: max turns limit reached; API Error: 529 overloaded":        "rate",
		"failed: HTTP 429":                                                  "rate",
		"failed: status 529":                                                "rate",
		"failed: Error 429":                                                 "rate",
		"failed: request failed (429)":                                      "rate",
		"failed: 529 Overloaded":                                            "rate",
		"failed: 429":                                                       "rate",
		"failed: max turns limit reached; You've hit your usage limit":      "usage",
		"failed: HTTP/1.1 429":                                              "rate",
		"failed: status=429":                                                "rate",
		"failed: status_code=529":                                           "rate",
		"failed: Error code: 529":                                           "rate",
		"failed: got 429 from api":                                          "rate",
		"failed: request rejected with 429":                                 "rate",
		"failed: claude did not finish cleanly: 429":                        "rate",
		"failed: wrote 429 rows to /lattice/results/c/out.csv":              "",
	} {
		if got, _ := Refusal(note, now); got != want {
			t.Errorf("%q: %q, want %q", note, got, want)
		}
	}
	if _, at := Refusal("5-hour limit reached ∙ resets 3:30pm", now); at.Hour() != 15 || at.Minute() != 30 || at.Day() != 30 {
		t.Errorf("resets 3:30pm: %v", at)
	}
	if _, at := Refusal("limit reached ∙ resets 9am", now); at.Day() != 1 || at.Hour() != 9 {
		t.Errorf("resets 9am, asked at 2pm: %v, want tomorrow", at)
	}
}

// A reset time names its zone in brackets when it is not the laptop's;
// the account rests until then in that zone, not the laptop's.
func TestRefusalResetZone(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	now := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC) // 15:00 in New York
	for _, tc := range []struct {
		note string
		want time.Time
	}{
		{"You've hit your 5-hour limit · resets 4:20am (UTC)", time.Date(2026, 12, 3, 4, 20, 0, 0, time.UTC)},
		{"You've hit your 5-hour limit · resets 9pm (UTC)", time.Date(2026, 12, 2, 21, 0, 0, 0, time.UTC)},
		{"You've hit your 5-hour limit · resets 4pm (America/New_York)", time.Date(2026, 12, 2, 16, 0, 0, 0, ny)},
		{"You've hit your 5-hour limit · resets 4:20am (Etc/UTC)", time.Date(2026, 12, 3, 4, 20, 0, 0, time.UTC)},
		{"You've hit your weekly limit · resets Dec 5, 9am (America/New_York)", time.Date(2026, 12, 5, 9, 0, 0, 0, ny)},
		{"You've hit your weekly limit · resets Jan 2 at 9am (UTC)", time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)},
	} {
		if _, at := Refusal(tc.note, now); !at.Equal(tc.want) {
			t.Errorf("%q: until %v, want %v", tc.note, at, tc.want)
		}
	}
}

// A usage limit with a reset time parks until then; one without (Claude
// Code's "You've hit your usage limit" to a burst) parks for a
// short probe, doubled each time the account refuses again after it, up to
// DefaultPark, and back to short once a cell is served.
func TestUsageParks(t *testing.T) {
	now := time.Date(2026, 11, 30, 14, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		note string
		want []time.Duration // each refusal's park, the next one after the last ended
	}{
		{"usage limit reached|1796083200", nil}, // until that epoch
		{"5-hour limit reached ∙ resets 3pm", []time.Duration{time.Hour}},
		{"You've hit your usage limit · resets 3:30pm", []time.Duration{90 * time.Minute}},
		{"You've hit your usage limit", []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour}},
	} {
		b := NewBalancer([]Account{{Name: "a"}})
		at := now
		for i, want := range tc.want {
			kind, until := Refusal(tc.note, at)
			if kind != "usage" {
				t.Fatalf("%q: kind %q", tc.note, kind)
			}
			if until.IsZero() {
				var ok bool
				if until, ok = b.Probe("a", at); !ok {
					t.Fatalf("%q #%d: no probe park", tc.note, i)
				}
				if _, again := b.Probe("a", at.Add(time.Second)); again {
					t.Errorf("%q #%d: a refusal while it rests parked it again", tc.note, i)
				}
			}
			if got := until.Sub(at); got != want {
				t.Errorf("%q #%d: parked %v, want %v", tc.note, i, got, want)
			}
			at = until
		}
		if tc.want == nil {
			if _, until := Refusal(tc.note, now); !until.Equal(time.Unix(1796083200, 0)) {
				t.Errorf("%q: until %v", tc.note, until)
			}
		}
	}
	b := NewBalancer([]Account{{Name: "a"}})
	b.Probe("a", now)
	b.Served("a")
	if until, _ := b.Probe("a", now.Add(time.Hour)); until.Sub(now.Add(time.Hour)) != ProbePark {
		t.Errorf("after a served cell the probe starts short again, got %v", until.Sub(now.Add(time.Hour)))
	}
}

// Parks are shared by every campaign; the later one stays, past ones go.
func TestSharedParks(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	if err := SavePark(home, "a", Park{Until: now.Add(time.Hour), Why: "usage"}, now); err != nil {
		t.Fatal(err)
	}
	if err := SavePark(home, "a", Park{Until: now.Add(time.Minute)}, now); err != nil {
		t.Fatal(err)
	}
	if err := SavePark(home, "b", Park{Until: now.Add(-time.Minute)}, now); err != nil {
		t.Fatal(err)
	}
	parks, err := LoadParks(home)
	if err != nil || len(parks) != 1 || !parks["a"].Until.After(now.Add(50*time.Minute)) {
		t.Errorf("parks %+v %v", parks, err)
	}
	b := NewBalancer([]Account{{Name: "a"}, {Name: "b"}})
	b.Merge(parks)
	if b.Parked("a", now).IsZero() || !b.Parked("b", now).IsZero() {
		t.Error("merged parks wrong")
	}
}

// Signing an account in again ends whatever rested it.
func TestAddAgainUnparks(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	if err := Add(home, Account{Name: "a", Kind: OAuth}, "t1"); err != nil {
		t.Fatal(err)
	}
	if err := SavePark(home, "a", Park{Until: now.Add(AuthPark), Why: "401"}, now); err != nil {
		t.Fatal(err)
	}
	if err := Add(home, Account{Name: "a", Kind: OAuth}, "t2"); err != nil {
		t.Fatal(err)
	}
	if parks, _ := LoadParks(home); len(parks) != 0 {
		t.Errorf("still resting after signing in again: %+v", parks)
	}
}

// A cell in a box without its account's secret (a pod started before the
// account was added) ends at once, saying so, and the line is not taken
// for the account's own refusal: the account does not rest.
func TestShellMissingSecret(t *testing.T) {
	a := Account{Name: "late", Kind: OAuth}
	for name, line := range map[string]string{"claude": Shell, "codex": CodexShell} {
		cmd := exec.Command("bash", "-c", line+`echo ran`)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "CLAUDE_CODE_OAUTH_TOKEN=pool-token"}
		for k, v := range CellEnv(a) {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 3 || len(out) > 0 {
			t.Errorf("%s: err %v, out %q; want exit 3 before the tool runs", name, err, out)
		}
		if !strings.Contains(stderr.String(), "without account late") {
			t.Errorf("%s: stderr %q", name, stderr.String())
		}
		if kind, _ := Refusal(stderr.String(), time.Now()); kind != "" {
			t.Errorf("%s: %q read as a %s refusal", name, stderr.String(), kind)
		}
	}
}

// CodexShell in a real shell: an OpenAI key becomes
// CODEX_API_KEY; a ChatGPT login runs in its own CODEX_HOME on this machine
// and as a private copy of its auth.json in a sandbox; a pool's
// OPENAI_API_KEY is never taken as the key.
func TestCodexShell(t *testing.T) {
	home := t.TempDir()
	run := func(env map[string]string) string {
		t.Helper()
		cmd := exec.Command("bash", "-c", CodexShell+`printf '%s|%s|' "$CODEX_API_KEY" "$OPENAI_API_KEY"; [ -n "$CODEX_HOME" ] && cat "$CODEX_HOME/auth.json"`)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "OPENAI_API_KEY=pool-key"}
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		out, _ := cmd.Output()
		return string(out)
	}
	key := Account{Name: "oai", Kind: OpenAIKey}
	if got := run(merge(CellEnv(key), map[string]string{key.Var(): "sk-1"})); got != "sk-1||" { // the pool's key unset
		t.Errorf("OpenAI key: %q", got)
	}
	plus := Account{Name: "plus", Kind: ChatGPT}
	if got := run(merge(CellEnv(plus), map[string]string{plus.Var(): `{"copy":1}`})); got != `||{"copy":1}` {
		t.Errorf("ChatGPT copy in a sandbox: %q", got)
	}
	dir := CodexHome(home, "plus")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"own":1}`), 0o600)
	if got := run(merge(CellEnv(plus), map[string]string{plus.Var(): `{"copy":1}`}, HomeEnv(home, []Account{plus}))); got != `||{"own":1}` {
		t.Errorf("ChatGPT on this machine: %q, want its own CODEX_HOME", got)
	}
	if got := run(nil); got != "|pool-key|" {
		t.Errorf("no account: %q", got)
	}
}

// A ChatGPT login is copied to sandboxes only while Codex will not refresh
// the copy there; other kinds always are.
func TestShippable(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	plus := Account{Name: "plus", Kind: ChatGPT}
	if Shippable(home, plus, now) {
		t.Error("no login at all, shippable")
	}
	dir := CodexHome(home, "plus")
	os.MkdirAll(dir, 0o700)
	for days, want := range map[int]bool{1: true, 6: true, 7: false, 9: false} {
		at := now.Add(-time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)
		os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"last_refresh":"`+at+`"}`), 0o600)
		if got := Shippable(home, plus, now); got != want {
			t.Errorf("refreshed %d days ago: shippable %v, want %v", days, got, want)
		}
	}
	if !Shippable(home, Account{Name: "k", Kind: OpenAIKey}, now) {
		t.Error("an API key not shippable")
	}
	if err := Add(home, plus, ""); err != nil {
		t.Fatalf("ChatGPT account with its login: %v", err)
	}
	if s, err := Secret(home, "plus"); err != nil || !strings.Contains(s, "last_refresh") {
		t.Errorf("secret %q, %v: want its auth.json", s, err)
	}
	if err := Add(home, Account{Name: "nologin", Kind: ChatGPT}, ""); err == nil {
		t.Error("ChatGPT account without a login added")
	}
	if err := Remove(home, "plus"); err != nil || fileExists(dir) {
		t.Errorf("remove: %v; login dir left: %v", err, fileExists(dir))
	}
}

func merge(ms ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range ms {
		maps.Copy(out, m)
	}
	return out
}

// Braked names the accounts a refusal for load limited, in the accounts'
// order, until quiet rounds lift the limit.
func TestBalancerBraked(t *testing.T) {
	b := NewBalancer([]Account{{Name: "a"}, {Name: "b"}, {Name: "c"}})
	if got := b.Braked(); got != nil {
		t.Fatalf("braked %v before any refusal", got)
	}
	b.Refused("c", 4)
	b.Refused("a", 6)
	if got := b.Braked(); len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Errorf("braked %v, want [a c]", got)
	}
	for range 20 {
		b.Quiet("c", 0)
	}
	if got := b.Braked(); len(got) != 1 || got[0] != "a" {
		t.Errorf("braked %v after c's quiet rounds, want [a]", got)
	}
}
