package setup

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fake is a scripted Env: keys are read in order (then the end of input),
// a secret prompt is typed the next of secrets, and every check passes
// unless a test changes it.
type fake struct {
	env      Env
	out      bytes.Buffer
	keys     []rune
	secrets  []string
	typing   []rune // the secret being typed
	attached []string
	accounts []Account
	cur      Current
	lives    int
	tries    int
	auths    int
	flushes  int

	daytonaSrc string   // where the Daytona key is; "" none
	limit      int      // the organization's sandboxes at once
	checkErrs  []error  // CheckDaytona's answers in order, then success
	checked    []string // the keys checked ("" the one found)
	saved      []string // the keys kept

	e2bSrc     string   // where the E2B key is; "" none
	e2bErrs    []error  // CheckE2B's answers in order, then success
	e2bChecked []string // the E2B keys checked ("" the one found)
	e2bSaved   []string // the E2B keys kept
}

// secretHint ends a secret prompt's frame without a live terminal.
const secretHint = "|  Enter checks it | Enter on nothing skips\n"

func newFake(t *testing.T, keys ...rune) *fake {
	t.Helper()
	home := t.TempDir()
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	f := &fake{keys: keys}
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	f.env = Env{
		Out: &f.out, Style: NewStyle(&f.out, true),
		Now:    func() time.Time { return now },
		Home:   home,
		Config: filepath.Join(home, "cfg", "config.toml"),
		Key: func(context.Context) (rune, error) {
			// At a secret prompt the next secret is typed, then Enter.
			if len(f.typing) == 0 && len(f.secrets) > 0 && strings.HasSuffix(f.out.String(), secretHint) {
				f.typing = append([]rune(f.secrets[0]), Enter)
				f.secrets = f.secrets[1:]
			}
			if len(f.typing) > 0 {
				k := f.typing[0]
				f.typing = f.typing[1:]
				return k, nil
			}
			if len(f.keys) == 0 {
				return 0, io.EOF
			}
			k := f.keys[0]
			f.keys = f.keys[1:]
			return k, nil
		},
		Machine: func(context.Context) []Item {
			return []Item{{Name: "tmux", Detail: "tmux 3.8 (lattice needs 3.3 or newer)", Level: OK}, {Name: "locale", Level: OK}, {Name: "PATH", Level: OK}}
		},
		Claude: func(context.Context) Item { return Item{Name: "claude", Detail: "found", Level: OK} },
		Auth:   func(context.Context) (Auth, error) { f.auths++; return Auth{LoggedIn: true, Plan: "max"}, nil },
		Attach: func(_ context.Context, tool string, args ...string) error {
			f.attached = append(f.attached, strings.Join(append([]string{tool}, args...), " "))
			return nil
		},
		LiveCheck:  func(context.Context) (string, error) { f.lives++; return "OK", nil },
		SetupToken: func(context.Context, string) error { f.attached = append(f.attached, "claude setup-token"); return nil },
		TryAccount: func(context.Context, string, string, bool) (string, error) { f.tries++; return "OK", nil },
		Accounts:   func() ([]Account, error) { return f.accounts, nil },
		Codex:      func() bool { return false },
		Agents: func(context.Context) []Agent {
			return []Agent{
				{Command: "claude", Profiles: []string{"claude"}, Installed: true},
				{Command: "copilot", Profiles: []string{"copilot", "claude-copilot"}, Installed: true},
				{Command: "vibe", Profiles: []string{"vibe"}, Install: "uv tool install mistral-vibe"},
			}
		},
		Current:    func() (Current, error) { return f.cur, nil },
		ModalCreds: func() bool { return true },
		ModalCLI:   func() bool { return true },
		DaytonaKey: func() (string, bool) { return f.daytonaSrc, f.daytonaSrc != "" },
		CheckDaytona: func(_ context.Context, key string) (DaytonaAccount, error) {
			f.checked = append(f.checked, key)
			if len(f.checkErrs) > 0 {
				err := f.checkErrs[0]
				f.checkErrs = f.checkErrs[1:]
				if err != nil {
					return DaytonaAccount{}, err
				}
			}
			return DaytonaAccount{Concurrent: f.limit}, nil
		},
		SaveDaytonaKey: func(key string) error {
			f.saved = append(f.saved, key)
			f.daytonaSrc = "~/.lattice/daytona/key"
			return nil
		},
		E2BKey: func() (string, bool) { return f.e2bSrc, f.e2bSrc != "" },
		CheckE2B: func(_ context.Context, key string) error {
			f.e2bChecked = append(f.e2bChecked, key)
			if len(f.e2bErrs) > 0 {
				err := f.e2bErrs[0]
				f.e2bErrs = f.e2bErrs[1:]
				return err
			}
			return nil
		},
		SaveE2BKey: func(key string) error {
			f.e2bSaved = append(f.e2bSaved, key)
			f.e2bSrc = "~/.lattice/e2b/key"
			return nil
		},
		PoolBinary: func() error { return nil },
		SourceRepo: func() (string, bool) { return "/src/lattice", true },
	}
	f.env.Flush = func() { f.flushes++ }
	return f
}

func (f *fake) run(t *testing.T, step string) Result {
	t.Helper()
	res, err := Run(t.Context(), f.env, step)
	if err != nil {
		t.Fatalf("Run(%q): %v\n%s", step, err, f.out.String())
	}
	if len(f.keys) > 0 {
		t.Errorf("keys left unread: %q\n%s", f.keys, f.out.String())
	}
	return res
}

func (f *fake) state(t *testing.T) State {
	t.Helper()
	st, _, err := LoadState(f.env.Home)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (f *fake) config(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.env.Config)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func (f *fake) has(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(f.out.String(), w) {
			t.Errorf("output lacks %q:\n%s", w, f.out.String())
		}
	}
}

func (f *fake) lacks(t *testing.T, never ...string) {
	t.Helper()
	for _, w := range never {
		if strings.Contains(f.out.String(), w) {
			t.Errorf("output has %q:\n%s", w, f.out.String())
		}
	}
}

func TestTrigger(t *testing.T) {
	fail := []Item{{Name: "tmux", Level: Fail}}
	ok := []Item{{Name: "tmux", Level: OK}, {Name: "PATH", Level: Warn}}
	for _, tc := range []struct {
		name string
		r    Readiness
		want bool
	}{
		{"required fail", Readiness{TTY: true, Items: fail, State: true, Wizard: 2}, true},
		{"fresh home", Readiness{TTY: true, Items: ok}, true},
		{"working home, this wizard shown", Readiness{TTY: true, Items: ok, Accounts: true, Wizard: 2}, false},
		{"working home, wizard 1 shown", Readiness{TTY: true, Items: ok, State: true, Wizard: 1}, true},
		{"working home, no setup.json", Readiness{TTY: true, Items: ok, Pools: true}, true},
		{"no tty, required fail", Readiness{Items: fail}, false},
		{"no tty, fresh", Readiness{Items: ok}, false},
	} {
		if got := tc.r.Needed(); got != tc.want {
			t.Errorf("%s: Needed = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Quick setup on a fresh home: the checks in one line, the default agent,
// permissions, a review of exactly what is written, Save, the grid.
func TestQuickSetupFresh(t *testing.T) {
	f := newFake(t, Enter, Enter, Enter, Enter, Enter) // quick, claude, edits, save, grid
	res := f.run(t, "")
	if !res.OpenGrid || res.Stopped {
		t.Fatalf("result = %+v\n%s", res, f.out.String())
	}
	f.has(t, "# lattice setup", "1 Quick setup  recommended  Claude, default agent, permissions  Enter",
		"+- Checks -", " 1/4\n", "+- Agents -", " 2/4\n", "+- Permissions -", " 3/4\n", "+- Review -", " 4/4\n",
		"o  This machine -", "|  ok tmux 3.8  lattice needs 3.3 or newer", "|  ok Claude Code  signed in (Max)", "|  ok Claude replied in 0s",
		"o  Which agent should Claude start when you don't name one?\n|  claude",
		"o  How much may local agents do without asking you?\n|  Edit files, ask before commands",
		"The grid's Claude and campaign units always run without asking.",
		"|  [defaults]", "|  + profile = \"claude\"", "|  [profile.claude]", "|  + mode = \"accept-edits\"",
		"o  Saved to", "\n|  Undo: rm",
		"o  Next steps -", "|  ok Claude Code    signed in (Max)  ", "|  ok Default agent  claude, edits allowed, commands ask  ",
		"|  -  Campaigns      left for later  -> lattice setup campaigns  |", "`  Ready. Enter opens the grid | q quits")
	f.lacks(t, "Keep my setup", "Which coding agents", "Run campaigns in the cloud?")
	want := "[defaults]\nprofile = \"claude\"\n\n[profile.claude]\nmode = \"accept-edits\"\n"
	if got := f.config(t); got != want {
		t.Errorf("config.toml = %q, want %q", got, want)
	}
	st := f.state(t)
	if st.Wizard != WizardVersion || st.CompletedAt.IsZero() || st.BypassAckAt.IsZero() {
		t.Errorf("state = %+v", st)
	}
	if f.lives != 1 || f.auths != 1 {
		t.Errorf("live checks %d, auth status %d; want 1 each", f.lives, f.auths)
	}
}

// Full setup: agents, a new pool on Modal and one account.
func TestFullSetupPoolAndAccount(t *testing.T) {
	f := newFake(t,
		KeyDown, Enter, // full
		Enter, Enter, Enter, // agents, profile, permissions
		Enter,               // Modal (signed in: recommended)
		Enter, Enter, Enter, // pool main, 100, when memory allows
		Enter, Enter, Enter, // sign in, name me, add another: No
		Enter, Enter) // save, grid
	f.secrets = []string{"sk-ant-oat-x"}
	res := f.run(t, "")
	if !res.OpenGrid {
		t.Fatalf("result = %+v\n%s", res, f.out.String())
	}
	f.has(t, "1 [x] claude   installed", "3 [ ] vibe                not installed | uv tool install mistral-vibe",
		"o  Run campaigns in the cloud?\n|  Modal", "o  Modal -", "ok Modal credentials  found", "ok sandbox binary  found",
		"+- Campaigns -", " 4/6\n", "+- Accounts -", " 5/6\n", "+- Review -", " 6/6\n",
		"o  Pool name\n|  main", "o  How many sandboxes at once?\n|  Up to 100", "o  Account name\n|  me",
		"o  Account me added\n|  Claude replied in 0s", "o  Add another account?\n|  No",
		"ok Campaigns      Modal, pool main", "ok Accounts       me")
	want := "[defaults]\nprofile = \"claude\"\n\n[profile.claude]\nmode = \"accept-edits\"\n\n" +
		"[pools.main]\nprofile = \"claude\"\nmax = \"100\"\nlocal_agents = \"auto\"\n"
	if got := f.config(t); got != want {
		t.Errorf("config.toml = %q, want %q", got, want)
	}
	if f.tries != 1 || !slices.Contains(f.attached, "claude setup-token") {
		t.Errorf("tries = %d, attached = %v", f.tries, f.attached)
	}
}

// A home that works preselects Keep my setup: nothing is asked or
// written, and the wizard is not shown again.
func TestKeepMySetup(t *testing.T) {
	f := newFake(t, Enter)
	f.accounts = []Account{{Name: "me", Kind: "oauth", Anthropic: true}}
	if err := SaveState(f.env.Home, State{Wizard: 1}); err != nil {
		t.Fatal(err)
	}
	res := f.run(t, "")
	if !res.OpenGrid {
		t.Fatalf("result = %+v", res)
	}
	f.has(t, "3 Keep my setup  open the grid  Enter", "`  Kept your setup.")
	f.lacks(t, "recommended", "Checking this machine")
	if f.config(t) != "" || f.state(t).Wizard != WizardVersion || f.lives != 0 {
		t.Errorf("config %q, state %+v, live checks %d", f.config(t), f.state(t), f.lives)
	}
}

// Ctrl-C at the welcome counts as Keep my setup, and opens no grid.
func TestStopAtWelcome(t *testing.T) {
	f := newFake(t)
	res := f.run(t, "")
	if !res.Stopped || res.OpenGrid || f.state(t).Wizard != WizardVersion {
		t.Fatalf("result = %+v, state %+v", res, f.state(t))
	}
	f.has(t, "x  How do you want to set up?\n|  Quick setup\n|\n`  Setup stopped. Nothing written to config.toml.")
	for _, live := range []bool{false, true} {
		f := newFake(t)
		f.env.Live = live
		f.run(t, "")
		screen := f.out.String() // what is left once the last redraw erased the frame below it
		if i := strings.LastIndex(screen, "\x1b[J"); i >= 0 {
			screen = screen[i:]
		}
		// The question collapsed to x (■), none still asked above the one closing line.
		if n := strings.Count(screen, "`"); n != 1 || !strings.Contains(screen, "x  How do you want to set up?") {
			t.Errorf("live %v: %d closing lines:\n%q", live, n, f.out.String())
		}
		if live && strings.Contains(screen, "*  ") {
			t.Errorf("a live question is still drawn:\n%q", screen)
		}
	}
}

func TestQuitWithoutSaving(t *testing.T) {
	f := newFake(t, Enter, Enter, Enter, KeyDown, KeyDown, Enter)
	res := f.run(t, "")
	if !res.Stopped || res.OpenGrid {
		t.Fatalf("result = %+v", res)
	}
	f.has(t, "`  Nothing written to config.toml.")
	if _, err := os.Stat(f.env.Config); !os.IsNotExist(err) {
		t.Errorf("config.toml written: %v", err)
	}
	if m, _ := filepath.Glob(f.env.Config + "*"); len(m) > 0 {
		t.Errorf("files written: %v", m)
	}
}

// Change something asks the picked question again, its answer kept as
// the default, then goes back to the review.
func TestChangeSomething(t *testing.T) {
	f := newFake(t, Enter, Enter, Enter, // quick, claude, edits
		KeyDown, Enter, // review: change something
		Enter,          // Default agent
		KeyDown, Enter, // claude -> copilot
		Enter, 'q') // save, quit
	if err := os.MkdirAll(filepath.Dir(f.env.Config), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.env.Config, []byte("# mine\n[defaults]\ntheme = \"nord\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := f.run(t, "")
	if res.OpenGrid {
		t.Fatalf("q opened the grid")
	}
	f.has(t, "o  Change which answer?\n|  Default agent", "o  Which agent should Claude start when you don't name one?\n|  copilot",
		"\n|  Restore: cp")
	want := "# mine\n[defaults]\ntheme = \"nord\"\nprofile = \"copilot\"\n\n[profile.claude]\nmode = \"accept-edits\"\n"
	if got := f.config(t); got != want {
		t.Errorf("config.toml = %q, want %q", got, want)
	}
	if b, err := os.ReadFile(f.env.Config + ".lattice-backup-20261202-100000"); err != nil || string(b) != "# mine\n[defaults]\ntheme = \"nord\"\n" {
		t.Errorf("backup = %q, %v", b, err)
	}
	if strings.Count(f.out.String(), "*  How much may local agents") != 1 {
		t.Errorf("an answer not picked was asked again:\n%s", f.out.String())
	}
}

// Esc goes back one question, never into the checks.
func TestEscBack(t *testing.T) {
	f := newFake(t, KeyDown, Enter, // full
		Esc, Enter, // agents: Esc goes nowhere
		Enter,      // profile
		Esc,        // permissions: back to the profile
		Enter,      // profile again
		Enter,      // permissions
		Enter,      // campaigns: not now (no credentials)
		Enter, 'q') // save, quit
	f.env.ModalCreds = func() bool { return false }
	f.run(t, "")
	if n := strings.Count(f.out.String(), "*  Which agent should Claude start"); n != 2 {
		t.Errorf("profile asked %d times, want 2:\n%s", n, f.out.String())
	}
	if n := strings.Count(f.out.String(), "*  Which coding agents"); n != 1 || f.lives != 1 {
		t.Errorf("agents asked %d times, %d live checks:\n%s", n, f.lives, f.out.String())
	}
	f.has(t, "o  Run campaigns in the cloud?\n|  Not now")
	f.lacks(t, "Add a Claude account")
}

// Every prompt of a run, cut short by the end of input, stops cleanly:
// no error, no grid, no hang, and nothing in config.toml.
func TestEOFAtEveryPrompt(t *testing.T) {
	full := []rune{KeyDown, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter}
	for n := range len(full) {
		f := newFake(t, full[:n]...)
		f.secrets = []string{"tok"}
		res, err := Run(t.Context(), f.env, "")
		if err != nil || res.OpenGrid {
			t.Fatalf("keys %q: %+v, %v\n%s", full[:n], res, err, f.out.String())
		}
		if !res.Stopped || f.config(t) != "" {
			t.Errorf("keys %q: %+v, config %q", full[:n], res, f.config(t))
		}
	}
	f := newFake(t, full[:10]...) // stopped at the secret, after the Claude sign-in
	f.env.Auth = func(context.Context) (Auth, error) { return Auth{}, nil }
	f.keys = append([]rune{KeyDown, Enter, Enter}, full[2:10]...)
	res, err := Run(t.Context(), f.env, "")
	if err != nil || !res.Stopped {
		t.Fatalf("%+v, %v", res, err)
	}
	f.has(t, "`  Setup stopped. Nothing written to config.toml.", "Signed in: Claude Code")
}

func TestCheck(t *testing.T) {
	f := newFake(t)
	f.env.Auth = func(context.Context) (Auth, error) { return Auth{}, nil }
	if items := Check(t.Context(), f.env); !Required(items) {
		t.Errorf("not signed in is no required miss: %v", items)
	}
	f.env.Auth = func(context.Context) (Auth, error) { return Auth{LoggedIn: true}, nil }
	if items := Check(t.Context(), f.env); Required(items) {
		t.Errorf("required miss on a working machine: %v", items)
	}
	if _, err := Run(t.Context(), f.env, "bogus"); err == nil {
		t.Error("a bogus step runs")
	}
}
