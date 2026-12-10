package main

// lattice setup: the first-run wizard before the grid. The steps
// live in internal/setup; this file gives them lattice doctor's checks, the
// accounts code and this terminal.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/companion"
	"github.com/actava-ai/lattice/internal/daytonax"
	"github.com/actava-ai/lattice/internal/e2bx"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/logo"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/setup"
	"github.com/actava-ai/lattice/internal/sysx"
	"github.com/actava-ai/lattice/internal/tools"
)

const setupUsage = `usage: lattice setup [claude | agents | campaigns | accounts] [--check]
  asks what lattice needs, one question at a time: quick or full setup,
  then the checks (Claude Code signed in, tested with one Haiku reply), your coding agents,
  the default one and its permissions, Modal, Daytona or E2B for campaigns and their accounts, a review of
  what it writes to config.toml, then the grid. A step asks only that part again; --check
  prints the checklist and exits 1 when a required item fails`

func cmdSetup(args []string) error {
	fs := cmdFlags("setup")
	check := fs.Bool("check", false, "print the checklist; exit 1 when a required item fails")
	step, rest := "", args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		step, rest = rest[0], rest[1:]
	}
	if err := fs.Parse(rest); err != nil || fs.NArg() > 0 || (step != "" && !slices.Contains(setup.Steps(), step)) {
		return errors.New(setupUsage)
	}
	ctx := context.Background()
	env := setupEnv()
	if *check {
		return setupCheck(ctx, env)
	}
	if !interactive() {
		return errors.New("lattice setup needs a terminal; lattice setup --check or lattice doctor checks without one")
	}
	res, err := setup.Run(ctx, env, step)
	if err != nil || !res.OpenGrid {
		return err
	}
	os.Unsetenv(sysx.OwnerEnv) // the grid is lattice's own, never an agent's
	return runLatticeCmd("grid", nil)
}

// setupCheck prints every step's checklist; exit 1 on a required miss.
func setupCheck(ctx context.Context, env setup.Env) error {
	items := setup.Check(ctx, env)
	setup.PrintItems(env.Out, env.Style, items, env.Width())
	if setup.Required(items) {
		return exitCode(1)
	}
	return nil
}

func interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// gridSetup runs the wizard before a grid when it is needed;
// false means the user stopped and no grid opens.
func gridSetup(args []string) (bool, error) {
	if slices.ContainsFunc(args, func(a string) bool { return a == "--pane" || a == "--list" || a == "--no-attach" }) {
		return true, nil
	}
	ctx := context.Background()
	env := setupEnv()
	if !setupReadiness(ctx, env, interactive()).Needed() {
		return true, nil
	}
	res, err := setup.Run(ctx, env, "")
	return res.OpenGrid, err
}

// setupReadiness reads, fast and offline, what decides a first run: the
// required checks (the sign-in only when nothing else already decides),
// whether the lattice home is fresh and the wizard version last shown.
func setupReadiness(ctx context.Context, env setup.Env, tty bool) setup.Readiness {
	r := setup.Readiness{TTY: tty}
	if !tty {
		return r
	}
	var st setup.State
	st, r.State, _ = setup.LoadState(env.Home) // an unreadable setup.json still counts as there
	r.Wizard = st.Wizard
	as, _ := env.Accounts()
	cur, _ := env.Current()
	ids, _ := campaign.List(env.Home)
	r.Accounts, r.Pools, r.Campaigns = len(as) > 0, len(cur.Pools) > 0, len(ids) > 0
	r.Items = append(env.Machine(ctx), env.Claude(ctx))
	if !setup.Required(r.Items) && !r.Fresh() && r.Wizard >= setup.WizardVersion {
		a, err := env.Auth(ctx)
		r.Items = append(r.Items, setup.SignInItem(a.LoggedIn, err))
	}
	return r
}

// setupEnv is the wizard's view of this machine and terminal.
func setupEnv() setup.Env {
	denv := machineEnv()
	_, loc := logo.Locale(os.Getenv)
	dumb := os.Getenv("TERM") == "dumb"
	keys := setup.NewTerm(os.Stdin, os.Stdout)
	return setup.Env{
		Out:   os.Stdout,
		Style: setup.NewStyle(os.Stdout, dumb || !logo.UTF8(loc)),
		Live:  !dumb && term.IsTerminal(int(os.Stdout.Fd())),
		Width: func() int {
			w, _, err := term.GetSize(int(os.Stdout.Fd()))
			if err != nil {
				return 80
			}
			return w
		},
		Now:     time.Now,
		Home:    denv.home,
		HomeSet: os.Getenv("LATTICE_HOME") != "",
		Config:  prefs.Path(),
		Log:     logx.For("setup"),
		Key:     keys.Key,
		Flush:   keys.Flush,
		Hold:    keys.Hold,

		Machine:    func(context.Context) []setup.Item { return machineItems(denv) },
		Claude:     func(context.Context) setup.Item { return claudeItem(denv) },
		Auth:       claudeAuth,
		Attach:     attachTool,
		LiveCheck:  liveCheck,
		SetupToken: func(ctx context.Context, _ string) error { return runSetupToken(ctx) },
		TryAccount: tryNewAccount,
		Accounts:   setupAccounts,
		Codex:      func() bool { _, err := exec.LookPath(codexCmd); return err == nil },
		Agents:     func(context.Context) []setup.Agent { return setupAgents(denv) },
		Current:    setupCurrent,

		ModalCreds: func() bool { return modalCreds(denv) },
		ModalCLI:   func() bool { _, err := companion.Find(companion.Modal); return err == nil },
		DaytonaKey: func() (string, bool) { s := daytonaKeySource(denv); return s, s != "" },
		CheckDaytona: func(ctx context.Context, key string) (setup.DaytonaAccount, error) {
			return checkDaytona(ctx, denv.home, key)
		},
		SaveDaytonaKey: func(key string) error { return daytonax.SaveKey(denv.home, key) },
		E2BKey: func() (string, bool) {
			src := keySource(denv, e2bx.KeyEnv, e2bx.KeyPath(denv.home))
			return src, src != ""
		},
		CheckE2B:   func(ctx context.Context, key string) error { return checkE2B(ctx, denv.home, key) },
		SaveE2BKey: func(key string) error { return e2bx.SaveKey(denv.home, key) },
		PoolBinary: func() error { _, err := poolctl.LocalBinary(denv.home); return err },
		SourceRepo: func() (string, bool) { return sourceRepo(denv) },
	}
}

// machineItems are doctor's tmux, locale and PATH checks as setup's
// step 1 shows them: a UTF-8 locale is required there, since the agents'
// panes inherit it.
func machineItems(env doctorEnv) []setup.Item {
	return []setup.Item{
		itemOf(checkTmux(env.tmuxVersion), false),
		itemOf(checkLocale(env.getenv), true),
		itemOf(checkLocalBin(env), false),
	}
}

// claudeItem is doctor's check of the grid's claude.
func claudeItem(env doctorEnv) setup.Item {
	pr, _ := prefs.Load()                            // a broken config.toml is lattice doctor's to report
	ps, _ := tools.LoadWith(env.home, pr.ToolsDoc()) // the built-in profiles load regardless
	f := &lattice.Lattice{Home: env.home, Exe: env.exe, Profiles: ps, Prefs: pr, LookCmd: env.look}
	it := itemOf(checkProfile(f, "claude", ps, true), false)
	it.Name = "Claude Code"
	if it.Level == setup.Fail {
		it.Fix = setup.ClaudeInstall
	}
	return it
}

// itemOf is a doctor line as a checklist item; required turns its warning
// into a required miss.
func itemOf(c doctorCheck, required bool) setup.Item {
	it := setup.Item{Name: c.Name, Detail: c.Detail, Fix: c.Fix}
	switch {
	case c.Level == levelFail, c.Level == levelWarn && required:
		it.Level = setup.Fail
	case c.Level == levelWarn:
		it.Level = setup.Warn
	}
	return it
}

// claudeAuth asks `claude auth status --json`, which reads Claude Code's
// own login without a model call.
func claudeAuth(ctx context.Context) (setup.Auth, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, claudeBin(), "auth", "status", "--json").Output()
	return authStatus(out, err)
}

// authStatus reads loggedIn and the plan (subscriptionType) from `claude
// auth status --json`, which exits non-zero when signed out but still says
// so. The email it also prints is never read.
func authStatus(out []byte, err error) (setup.Auth, error) {
	var st struct {
		LoggedIn *bool  `json:"loggedIn"`
		Plan     string `json:"subscriptionType"`
	}
	if json.Unmarshal(out, &st) == nil && st.LoggedIn != nil {
		return setup.Auth{LoggedIn: *st.LoggedIn, Plan: st.Plan}, nil
	}
	if err != nil {
		return setup.Auth{}, fmt.Errorf("claude auth status: %w", err)
	}
	return setup.Auth{}, errors.New("claude auth status: no loggedIn in its output")
}

// attachTool runs claude (lattice's claude profile) or the modal companion
// on this terminal.
func attachTool(ctx context.Context, tool string, args ...string) error {
	bin := claudeBin()
	if tool == companion.Modal.Name {
		t, err := companion.Find(companion.Modal)
		if err != nil {
			return fmt.Errorf("modal: %w", err)
		}
		argv := t.Argv(args...)
		bin, args = argv[0], argv[1:]
	}
	if err := runAttached(exec.CommandContext(ctx, bin, args...)); err != nil {
		return fmt.Errorf("%s %s: %w", tool, strings.Join(args, " "), err)
	}
	return nil
}

// liveCheck is one Haiku reply under the user's own Claude Code login;
// Ctrl-C skips it.
func liveCheck(ctx context.Context) (string, error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	line, _, err := askHaiku(ctx, time.Minute, nil)
	return checkResult(ctx, line, err)
}

// tryNewAccount tests secret as Claude account name and adds the account
// only when Claude replies, as lattice accounts add and test do. An account
// signed in again keeps what it had (its cap, when it was added).
func tryNewAccount(ctx context.Context, name, secret string, pasted bool) (string, error) {
	as, _ := accounts.Load(logx.Home()) // unreadable: accounts.Add reports it
	a := newAccount(as, name, secretKind(accounts.OAuth, secret, pasted), time.Now().UTC())
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	line, quota, err := tryClaude(ctx, a, secret)
	if line, err = checkResult(ctx, line, err); err != nil {
		return line, err
	}
	if err := accounts.Add(logx.Home(), a, secret); err != nil {
		return err.Error(), fmt.Errorf("add account %s: %w", name, err)
	}
	// The call just spent said how much of the account's quota is used:
	// keep it, so the account does not say "not read yet". The
	// account is signed in whether or not the reading can be kept.
	if err := keepReading(logx.Home(), a, quota); err != nil {
		logx.For("accounts").Warn("the new account's quota reading was not kept", "account", name, "err", err)
	}
	return line, nil
}

// checkResult turns a call cut short by Ctrl-C into setup.ErrSkipped, and
// gives a failure with no output its error as the line.
func checkResult(ctx context.Context, line string, err error) (string, error) {
	switch {
	case ctx.Err() != nil:
		return "", setup.ErrSkipped
	case err != nil && line == "":
		return err.Error(), err
	}
	return line, err
}

// newAccount is account name of kind, or the registered one of that name
// signed in again with its other fields kept.
func newAccount(as []accounts.Account, name, kind string, now time.Time) accounts.Account {
	for _, a := range as {
		if a.Name == name {
			a.Kind = kind
			return a
		}
	}
	return accounts.Account{Name: name, Kind: kind, Added: now}
}

func setupAccounts() ([]setup.Account, error) {
	as, err := accounts.Load(logx.Home())
	out := make([]setup.Account, 0, len(as))
	for _, a := range as {
		out = append(out, setup.Account{Name: a.Name, Kind: a.Kind, Anthropic: a.Provider() == accounts.Anthropic})
	}
	return out, err
}

// sourceRepo is the lattice checkout this binary was built in: it runs as
// <repo>/bin/lattice with a Makefile beside bin/.
func sourceRepo(env doctorEnv) (string, bool) {
	exe, err := filepath.EvalSymlinks(env.exe)
	if err != nil || filepath.Base(filepath.Dir(exe)) != "bin" {
		return "", false
	}
	repo := filepath.Dir(filepath.Dir(exe))
	if _, err := os.Stat(filepath.Join(repo, "Makefile")); err != nil {
		return "", false
	}
	return tildePath(env, repo), true
}
