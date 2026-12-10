package main

// lattice accounts: sign in the Claude and Codex accounts
// campaign cells run under, and see how they are used. Secrets are typed or piped here,
// never passed through an admiral.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/sysx"
	"github.com/actava-ai/lattice/internal/termui"
	"github.com/actava-ai/lattice/internal/tools"
)

const accountsUsage = `usage: lattice accounts <command> (the accounts campaign cells run under)
  add <name> [--paste | --stdin] [--api-key] [--max N]
                       sign in a Claude account: a subscription runs ` + "`claude setup-token`" + ` (sign in as that
                       account in the browser) and asks for the token it prints; --paste skips that and asks
                       for a token or key you already have (its kind from its prefix); --stdin reads it from
                       stdin; --api-key asks for an Anthropic API key; --max caps the cells it runs at once
  add <name> --codex [--api-key | --paste | --stdin] [--device-auth] [--max N]
                       sign in an OpenAI account for Codex units: a ChatGPT login runs ` + "`codex login`" + ` in a
                       CODEX_HOME of its own (--device-auth for a machine without a browser); --api-key,
                       --paste or --stdin take an OpenAI API key instead
  add <name> --codex --auth-json PATH [--max N]
                       import a ChatGPT login you already have (its auth.json); lattice becomes its only
                       refresher, so stop using PATH anywhere else
  ls [--json]          every account: kind, cells running now (all campaigns), cap, and its state (ok,
                       slowed, resting, parked), with why and what fixes it; under it how much of its
                       5-hour and weekly allowance is used, when each resets and how old that reading
                       is (an API key: what lattice spent under it); --json prints the same for scripts
  test [name]          a one-line Haiku call under each account (or one), to see it works; it also
                       reads the account's quota, which ls then shows
  unpark <name>        let a resting account run again before its usage limit was due to reset
  rm <name>            forget an account and its secret
Cells spread over the accounts by load; a rate limit slows one account, a usage limit rests it until it resets.
With none signed in, a campaign with goal units does not start, and ls and test show this machine's own Claude login`

var accountsCmds = map[string]func(ctx context.Context, args []string) error{
	"add":    accountsAdd,
	"ls":     accountsLs,
	"test":   accountsTest,
	"unpark": accountsUnpark,
	"rm":     accountsRm,
}

func cmdAccounts(args []string) error {
	if accountsCmds[args[0]] == nil {
		return accountsGroup.unknown(args)
	}
	return accountsGroup.misuse(args[0], args[1:], accountsCmds[args[0]](context.Background(), args[1:]))
}

func accountsAdd(ctx context.Context, args []string) error {
	fs := quietFlags("accounts add")
	apiKey := fs.Bool("api-key", false, "an Anthropic API key, not a subscription")
	limit := fs.Int("max", 0, "the most cells it runs at once (0: rate limits decide)")
	stdin := fs.Bool("stdin", false, "read the token or key from stdin")
	paste := fs.Bool("paste", false, "paste a token or key you already have, without claude setup-token")
	codex := fs.Bool("codex", false, "an OpenAI account for Codex units: a ChatGPT login, or with --api-key an OpenAI key")
	device := fs.Bool("device-auth", false, "with --codex: sign in with a device code, for a machine without a browser")
	authJSON := fs.String("auth-json", "", "with --codex: import the ChatGPT login in this auth.json instead of signing in")
	name, rest := "", args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		name, rest = rest[0], rest[1:]
	}
	switch err := parseFlags(fs, rest); {
	case name == "":
		return usageWhy("the account's name comes first")
	case err != nil:
		return err
	}
	if !accounts.ValidName(name) {
		return fmt.Errorf("account %q: want lowercase letters, digits and -, starting with a letter", name)
	}
	a := accounts.Account{Name: name, Kind: accounts.OAuth, Max: *limit, Added: time.Now().UTC()}
	if *authJSON != "" {
		if err := authJSONClash(*codex, *apiKey, *paste, *stdin, *device); err != nil {
			return err
		}
		return importCodexAccount(a, *authJSON)
	}
	if *codex {
		return addCodexAccount(ctx, a, *apiKey || *paste || *stdin, *stdin, *device)
	}
	what := "the token `claude setup-token` printed"
	if *apiKey {
		a.Kind, what = accounts.APIKey, "the API key"
	}
	var secret string
	var err error
	switch {
	case *stdin:
		secret, err = readLine(os.Stdin)
	case *paste:
		secret, err = askHidden("Paste the token or key for " + name + " (it is not shown): ")
	default:
		if a.Kind == accounts.OAuth {
			if err := setupToken(ctx, name); err != nil {
				return err
			}
		}
		secret, err = askHidden("Paste " + what + " for " + name + " (it is not shown): ")
	}
	if err != nil {
		return err
	}
	a.Kind = secretKind(a.Kind, secret, (*paste || *stdin) && !*apiKey)
	if w := kindWarning(a.Kind, secret); w != "" {
		fmt.Fprintln(os.Stderr, "lattice accounts:", w)
	}
	if err := accounts.Add(logx.Home(), a, secret); err != nil {
		return err
	}
	fmt.Printf("account %s added (%s); `lattice accounts test %s` checks it\n", name, a.Kind, name)
	return nil
}

// secretKind is the kind of a Claude account's secret: a pasted one that
// is an API key says so by its prefix.
func secretKind(kind, secret string, pasted bool) string {
	if pasted && strings.HasPrefix(secret, "sk-ant-api") {
		return accounts.APIKey
	}
	return kind
}

// setupToken runs `claude setup-token` in this terminal: Claude Code's own
// sign-in for a long-lived subscription token.
func setupToken(ctx context.Context, name string) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("signing in needs a terminal; or pipe the token with --stdin")
	}
	fmt.Printf("Signing in %s: a browser opens. Sign in there as the account you want for %s.\n", name, name)
	return runSetupToken(ctx)
}

// runSetupToken runs `claude setup-token` attached, with no preamble: the
// wizard says what happens on its own rail.
func runSetupToken(ctx context.Context) error {
	if err := runAttached(exec.CommandContext(ctx, claudeBin(), "setup-token")); err != nil {
		return fmt.Errorf("claude setup-token: %w", err)
	}
	return nil
}

// runAttached runs cmd on this terminal. Ctrl-C there ends only cmd:
// lattice ignores SIGINT until it exits.
func runAttached(cmd *exec.Cmd) error {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	defer signal.Stop(ch)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// claudeBin is the claude of lattice's claude profile.
func claudeBin() string {
	if ps, err := tools.Load(logx.Home()); err == nil && ps["claude"].Command != "" {
		return ps["claude"].Command
	}
	return "claude"
}

// kindWarning notes a secret that does not look like its kind.
func kindWarning(kind, secret string) string {
	switch {
	case kind == accounts.OAuth && strings.HasPrefix(secret, "sk-ant-api"):
		return "this looks like an API key; add it with --api-key"
	case kind == accounts.APIKey && strings.HasPrefix(secret, "sk-ant-oat"):
		return "this looks like a subscription token; add it without --api-key"
	}
	return ""
}

// askHidden reads a secret with echo off. Ctrl-C or Ctrl-D stops it with
// the terminal restored.
func askHidden(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return readLine(os.Stdin)
	}
	old, err := term.GetState(fd)
	if err != nil {
		return "", fmt.Errorf("read secret: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprint(os.Stderr, prompt)
	type read struct {
		b   []byte
		err error
	}
	ch := make(chan read, 1)
	go func() {
		b, err := term.ReadPassword(fd)
		ch <- read{b, err}
	}()
	select {
	case <-ctx.Done():
		_ = term.Restore(fd, old)
		fmt.Fprintln(os.Stderr)
		return "", errors.New("read secret: interrupted")
	case rd := <-ch:
		fmt.Fprintln(os.Stderr)
		if rd.err != nil {
			return "", fmt.Errorf("read secret: %w", rd.err)
		}
		return strings.TrimSpace(string(rd.b)), nil
	}
}

func readLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read secret: %w", err)
	}
	return strings.TrimSpace(line), nil
}

func accountsLs(_ context.Context, args []string) error {
	fs := quietFlags("accounts ls")
	asJSON := fs.Bool("json", false, "print the accounts, their state and their quota as JSON")
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	if fs.NArg() > 0 {
		return extraArg(fs.Arg(0))
	}
	home, now := logx.Home(), time.Now()
	es, err := campaign.Accounts(home, campaign.AccountUsage(home), now)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeAccountsJSON(os.Stdout, es)
	}
	o := termui.New(os.Stdout)
	for _, l := range accounts.ListLines(es, now) {
		if under, ok := strings.CutPrefix(l, "    "); ok && o.Rich {
			l = "    " + o.Dim(under)
		}
		fmt.Println(l)
	}
	return nil
}

// accountEntries is every account for the grid's accounts line and page;
// nil when the registry, the parks or the quota cannot be read: the line
// is left out rather than show a wrong state, and lattice accounts ls
// says the error.
func accountEntries(home string, use accounts.Usage, now time.Time) []accounts.Entry {
	es, err := campaign.Accounts(home, use, now)
	if err != nil {
		return nil
	}
	return es
}

func accountsTest(ctx context.Context, args []string) error {
	if len(args) > 1 {
		return extraArg(args[1])
	}
	home := logx.Home()
	as, err := testTargets(home, args)
	if err != nil {
		return err
	}
	failed := 0
	o := termui.New(os.Stdout)
	for _, a := range as {
		var out string
		task := &termui.Task{Doing: "Testing " + a.Name, Done: "Tested " + a.Name}
		err := termui.Progress(ctx, os.Stderr, task, func(ctx context.Context) error {
			var err error
			out, err = checkAccount(ctx, home, a, tryAccount)
			task.Done = a.Name + " works: " + out
			return err
		})
		switch {
		case err != nil && o.Rich:
			failed++
			fmt.Println("  " + out)
			continue
		case err != nil:
			failed++
			fmt.Printf("%-16s failed: %s\n", a.Name, out)
			continue
		case !o.Rich:
			fmt.Printf("%-16s ok: %s\n", a.Name, out)
		}
		for _, l := range quotaLinesOf(home, a, time.Now()) {
			fmt.Println("    " + o.Dim(l))
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d accounts failed", failed)
	}
	return nil
}

// tryAccount asks Haiku (or Codex, for an OpenAI account) for one word
// under account a, as a cell would run: what it said, what the call said
// of the account's quota (nil when it said nothing) and the error. This
// machine's own login is asked with no token of lattice's in the way.
func tryAccount(ctx context.Context, a accounts.Account) (string, *accounts.Reading, error) {
	switch {
	case a.Kind == accounts.Machine:
		return askHaiku(ctx, 2*time.Minute, nil)
	case a.Provider() == accounts.OpenAI:
		return tryCodexAccount(ctx, a)
	}
	secret, err := accounts.Secret(logx.Home(), a.Name)
	if err != nil {
		return err.Error(), nil, err
	}
	return tryClaude(ctx, a, secret)
}

// tryClaude asks Haiku for one word with secret as Claude account a's,
// in place of any login of this shell.
func tryClaude(ctx context.Context, a accounts.Account, secret string) (string, *accounts.Reading, error) {
	line, quota, err := askHaiku(ctx, 2*time.Minute, []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"}, a.EnvName()+"="+secret)
	if err != nil {
		return line, quota, fmt.Errorf("account %s: %w", a.Name, err)
	}
	return line, quota, nil
}

// askHaiku runs one `claude -p` call to Haiku (a fraction of a cent),
// with drop and CLAUDECODE taken out of the environment and extra added:
// what Claude said last, the quota its stream reported and the error. It
// asks for the stream because only that carries the quota. The
// call runs in the temporary folder, not where lattice was started, so
// no project's settings or hooks have a say in a check of an account;
// when it is cut off, its whole process group ends, and a child that
// still holds its output cannot keep the caller waiting.
func askHaiku(ctx context.Context, timeout time.Duration, drop []string, extra ...string) (string, *accounts.Reading, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, claudeBin(), "-p", "Reply with the single word OK.", "--model", "haiku", "--max-budget-usd", "0.05",
		"--output-format", "stream-json", "--verbose")
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); k != "CLAUDECODE" && !slices.Contains(drop, k) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, extra...)
	cmd.Dir = os.TempDir()
	sysx.KillGroupOnCancel(cmd)
	cmd.WaitDelay = callWaitDelay
	out, err := cmd.CombinedOutput()
	said, quota, failed := claudeSaid(out)
	if err == nil && failed {
		err = errors.New(said)
	}
	return said, quota, err
}

// oneAccount is the usage error of a command that takes one account's
// name and got none or more.
func oneAccount(args []string) error {
	if len(args) == 0 {
		return usageWhy("name the account")
	}
	return extraArg(args[1])
}

func accountsUnpark(_ context.Context, args []string) error {
	if len(args) != 1 {
		return oneAccount(args)
	}
	if err := accounts.Unpark(logx.Home(), args[0]); err != nil {
		return err
	}
	fmt.Printf("account %s may run again; a campaign running now takes it within a round\n", args[0])
	return nil
}

func accountsRm(_ context.Context, args []string) error {
	if len(args) != 1 {
		return oneAccount(args)
	}
	if err := accounts.Remove(logx.Home(), args[0]); err != nil {
		return err
	}
	fmt.Printf("account %s removed; campaigns running now keep it until they end\n", args[0])
	return nil
}
