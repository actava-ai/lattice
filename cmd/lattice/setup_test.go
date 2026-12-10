package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/setup"
)

// fakeSetupEnv is setupEnv with every check that would run claude, modal
// or tmux swapped for one that passes.
func fakeSetupEnv(t *testing.T) (setup.Env, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("LATTICE_CONFIG", filepath.Join(dir, "none", "config.toml"))
	t.Setenv("LATTICE_HOME", filepath.Join(dir, "lattice"))
	var out bytes.Buffer
	env := setupEnv()
	env.Out, env.Style, env.Home = &out, setup.NewStyle(&out, true), filepath.Join(dir, "lattice")
	env.Machine = func(context.Context) []setup.Item { return []setup.Item{{Name: "tmux", Detail: "tmux 3.8"}} }
	env.Claude = func(context.Context) setup.Item { return setup.Item{Name: "Claude Code", Detail: "claude found"} }
	env.Auth = func(context.Context) (setup.Auth, error) { return setup.Auth{LoggedIn: true}, nil }
	env.Accounts = func() ([]setup.Account, error) { return nil, nil }
	env.ModalCreds = func() bool { return false }
	env.DaytonaKey = func() (string, bool) { return "", false }
	env.CheckDaytona = func(context.Context, string) (setup.DaytonaAccount, error) {
		t.Error("checked a Daytona key in a test")
		return setup.DaytonaAccount{}, nil
	}
	env.PoolBinary = func() error { return errors.New("none") }
	env.Attach = func(context.Context, string, ...string) error { t.Error("attached a tool in a test"); return nil }
	env.LiveCheck = func(context.Context) (string, error) { t.Error("live check in a test"); return "", nil }
	return env, &out
}

func TestSetupCheckExit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*setup.Env)
		fail   bool
		want   string
	}{
		{"all there", func(*setup.Env) {}, false, "ok Claude sign-in: signed in"},
		{"not signed in", func(e *setup.Env) {
			e.Auth = func(context.Context) (setup.Auth, error) { return setup.Auth{}, nil }
		}, true, "x Claude sign-in: not signed in"},
		{"no tmux", func(e *setup.Env) {
			e.Machine = func(context.Context) []setup.Item {
				return []setup.Item{{Name: "tmux", Detail: "not found on PATH", Level: setup.Fail}}
			}
		}, true, "x tmux: not found on PATH"},
		{"no campaign account is optional", func(*setup.Env) {}, false, "! campaign account: none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, out := fakeSetupEnv(t)
			tc.change(&env)
			err := setupCheck(t.Context(), env)
			var code exitCode
			if got := errors.As(err, &code) && code == 1; got != tc.fail || (!tc.fail && err != nil) {
				t.Errorf("exit = %v, want fail %v", err, tc.fail)
			}
			if !strings.Contains(out.String(), tc.want) {
				t.Errorf("output lacks %q:\n%s", tc.want, out.String())
			}
		})
	}
}

func TestSetupMachineItems(t *testing.T) {
	env := doctorTestEnv(t, "claude")
	vars := map[string]string{"LANG": "C", "PATH": "/usr/bin"}
	env.getenv = func(k string) string { return vars[k] }
	got := map[string]setup.Level{}
	for _, it := range machineItems(env) {
		got[it.Name] = it.Level
	}
	want := map[string]setup.Level{"tmux": setup.OK, "locale": setup.Fail, "PATH": setup.Warn}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v (%v)", k, got[k], v, got)
		}
	}
	if it := claudeItem(doctorTestEnv(t)); it.Level != setup.Fail || it.Fix != setup.ClaudeInstall {
		t.Errorf("no claude: %+v", it)
	}
	if it := claudeItem(doctorTestEnv(t, "claude")); it.Level != setup.OK {
		t.Errorf("claude found: %+v", it)
	}
}

func TestSetupAuthStatus(t *testing.T) {
	for _, tc := range []struct {
		out  string
		err  error
		want setup.Auth
		ok   bool
	}{
		{`{"loggedIn": true, "authMethod": "claude.ai", "email": "a@b.c", "subscriptionType": "max"}`, nil, setup.Auth{LoggedIn: true, Plan: "max"}, true},
		{`{"loggedIn": true, "authMethod": "api_key"}`, nil, setup.Auth{LoggedIn: true}, true},
		{`{"loggedIn": false}`, errors.New("exit status 1"), setup.Auth{}, true},
		{``, errors.New("unknown command"), setup.Auth{}, false},
		{`{"other": 1}`, nil, setup.Auth{}, false},
	} {
		got, err := authStatus([]byte(tc.out), tc.err)
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("authStatus(%q, %v) = %+v, %v", tc.out, tc.err, got, err)
		}
	}
}

func TestSetupReadiness(t *testing.T) {
	env, _ := fakeSetupEnv(t)
	asked := 0
	env.Auth = func(context.Context) (setup.Auth, error) { asked++; return setup.Auth{}, nil }
	if r := setupReadiness(t.Context(), env, false); r.Needed() {
		t.Error("needed with no terminal")
	}
	if r := setupReadiness(t.Context(), env, true); !r.Needed() || asked != 0 {
		t.Errorf("fresh home: needed %v, sign-in asked %d times", r.Needed(), asked)
	}
	if err := setup.SaveState(env.Home, setup.State{Wizard: 1}); err != nil {
		t.Fatal(err)
	}
	if r := setupReadiness(t.Context(), env, true); !r.Needed() || asked != 0 {
		t.Errorf("an older wizard shown: needed %v, sign-in asked %d times", r.Needed(), asked)
	}
	if err := setup.SaveState(env.Home, setup.State{Wizard: setup.WizardVersion}); err != nil {
		t.Fatal(err)
	}
	if r := setupReadiness(t.Context(), env, true); !r.Needed() || asked != 1 {
		t.Errorf("set up, signed out: needed %v, asked %d", r.Needed(), asked)
	}
	env.Auth = func(context.Context) (setup.Auth, error) { return setup.Auth{LoggedIn: true}, nil }
	if r := setupReadiness(t.Context(), env, true); r.Needed() {
		t.Errorf("a working lattice runs the wizard: %+v", r)
	}
	env.Auth = func(context.Context) (setup.Auth, error) { return setup.Auth{}, errors.New("timed out") }
	if r := setupReadiness(t.Context(), env, true); r.Needed() {
		t.Errorf("an unknown sign-in runs the wizard: %+v", r)
	}
}

// The wizard's tool rows: one per command, claude first, fake left out,
// each looked up as a spawn would.
func TestSetupAgents(t *testing.T) {
	env := doctorTestEnv(t, "claude", "copilot")
	got := map[string]setup.Agent{}
	var order []string
	for _, a := range setupAgents(env) {
		got[a.Command] = a
		order = append(order, a.Command)
	}
	if len(order) == 0 || order[0] != "claude" {
		t.Fatalf("rows %v", order)
	}
	if _, ok := got["{lattice}"]; ok {
		t.Errorf("the fake agent is a row: %v", order)
	}
	if c := got["copilot"]; !c.Installed || strings.Join(c.Profiles, ",") != "copilot,claude-copilot" || c.Install == "" {
		t.Errorf("copilot = %+v", c)
	}
	if v := got["vibe"]; v.Installed || v.Install == "" {
		t.Errorf("vibe = %+v", v)
	}
	for cmd, install := range map[string]string{
		"codex":  "npm install -g @openai/codex",
		"hermes": "curl -fsSL https://hermes-agent.nousresearch.com/install.sh | bash",
	} {
		if a := got[cmd]; a.Installed || a.Install != install || strings.Join(a.Profiles, ",") != cmd {
			t.Errorf("%s = %+v", cmd, a)
		}
	}
}

func TestSetupCurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("LATTICE_CONFIG", path)
	write(t, path, "[defaults]\nprofile = \"copilot\"\nmode = \"auto\"\n[profile.claude]\nmode = \"accept-edits\"\n[pools.main]\nmax = \"40\"\nlocal_agents = \"off\"\n"+
		"worker_gpu = \"H100\"\nregion = \"us-east\"\nsecrets = [\"hf\"]\n")
	c, err := setupCurrent()
	want := setup.Current{Profile: "copilot", DefaultMode: "auto", ClaudeMode: "accept-edits", ClaudeModeSet: true,
		Pools: []setup.Pool{{Name: "main", Provider: "modal", Max: 40, Local: "off", GPU: true, Region: "us-east", Secrets: []string{"hf"}}}}
	if err != nil || c.Profile != want.Profile || c.DefaultMode != want.DefaultMode || c.ClaudeMode != want.ClaudeMode ||
		!c.ClaudeModeSet || !reflect.DeepEqual(c.Pools, want.Pools) {
		t.Errorf("setupCurrent = %+v, %v", c, err)
	}
}

func TestSetupSourceRepo(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "repo", "bin", "lattice"), "")
	write(t, filepath.Join(dir, "other", "lattice"), "")
	env := doctorTestEnv(t)
	env.exe = filepath.Join(dir, "repo", "bin", "lattice")
	if _, ok := sourceRepo(env); ok {
		t.Error("a checkout with no Makefile")
	}
	write(t, filepath.Join(dir, "repo", "Makefile"), "")
	if repo, ok := sourceRepo(env); !ok || !strings.HasSuffix(repo, "repo") {
		t.Errorf("checkout: %q, %v", repo, ok)
	}
	env.exe = filepath.Join(dir, "other", "lattice")
	if _, ok := sourceRepo(env); ok {
		t.Error("an installed binary is a checkout")
	}
}

func TestSetupUsage(t *testing.T) {
	t.Setenv("LATTICE_CONFIG", filepath.Join(t.TempDir(), "none.toml"))
	if err := cmdSetup([]string{"bogus"}); err == nil || !strings.Contains(err.Error(), "usage: lattice setup") {
		t.Errorf("bogus step: %v", err)
	}
	if _, err := os.Stdin.Stat(); err == nil && interactive() {
		t.Skip("stdin and stdout are a terminal")
	}
	if err := cmdSetup(nil); err == nil || !strings.Contains(err.Error(), "needs a terminal") {
		t.Errorf("no terminal: %v", err)
	}
}

// Signing an account in again keeps its cap and when it was added.
func TestSetupNewAccountKeepsFields(t *testing.T) {
	added := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	as := []accounts.Account{{Name: "me", Kind: accounts.OAuth, Max: 7, Added: added}}
	for _, tc := range []struct {
		name, kind string
		want       accounts.Account
	}{
		{"me", accounts.APIKey, accounts.Account{Name: "me", Kind: accounts.APIKey, Max: 7, Added: added}},
		{"me-2", accounts.OAuth, accounts.Account{Name: "me-2", Kind: accounts.OAuth, Added: now}},
	} {
		if got := newAccount(as, tc.name, tc.kind, now); got != tc.want {
			t.Errorf("newAccount(%s) = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
