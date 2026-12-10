package main

// OpenAI accounts for Codex units: a ChatGPT login, signed in by
// `codex login` into a CODEX_HOME of the account's own, or an OpenAI API
// key. Codex is optional: these matter only to a campaign that names it.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/companion"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/sysx"
)

// addCodexAccount signs in a for Codex units: with key, an OpenAI API key
// typed, pasted or piped (fromStdin); else a ChatGPT login through
// `codex login` in the account's own CODEX_HOME.
func addCodexAccount(ctx context.Context, a accounts.Account, key, fromStdin, device bool) error {
	home := logx.Home()
	secret := ""
	if key {
		a.Kind = accounts.OpenAIKey
		var err error
		if fromStdin {
			secret, err = readLine(os.Stdin)
		} else {
			secret, err = askHidden("Paste the OpenAI API key for " + a.Name + " (it is not shown): ")
		}
		if err != nil {
			return err
		}
		if !strings.HasPrefix(secret, "sk-") {
			fmt.Fprintln(os.Stderr, "lattice accounts: this does not look like an OpenAI API key (sk-…)")
		}
	} else {
		a.Kind = accounts.ChatGPT
		if err := codexLogin(ctx, a.Name, accounts.CodexHome(home, a.Name), device); err != nil {
			return err
		}
	}
	if err := accounts.Add(home, a, secret); err != nil {
		return err
	}
	fmt.Printf("account %s added (%s, for Codex units); `lattice accounts test %s` checks it\n", a.Name, a.Kind, a.Name)
	return nil
}

// codexSpec is the codex CLI as a companion. It is not
// registered: Codex is optional, so lattice doctor shows its line only once an
// OpenAI account is signed in (checkCodex).
var codexSpec = companion.Spec{Name: "codex", Feature: "Codex campaign units on this machine", Hint: "npm install -g @openai/codex"}

// codexLogin runs `codex login` in this terminal with CODEX_HOME set to
// dir: Codex's own ChatGPT sign-in, kept apart from the user's ~/.codex so
// neither refreshes the other's token away.
func codexLogin(ctx context.Context, name, dir string, device bool) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("signing in needs a terminal; or add an OpenAI API key with --api-key --stdin")
	}
	codex, err := companion.Find(codexSpec)
	if err != nil {
		return fmt.Errorf("%w: %s", err, codexSpec.Hint)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("account %s: %w", name, err)
	}
	fmt.Printf("Signing in %s: sign in with the ChatGPT account you want for %s.\n", name, name)
	args := []string{"login"}
	if device {
		args = append(args, "--device-auth")
	}
	argv := codex.Argv(args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(envWithout("CODEX_HOME", "CODEX_API_KEY", "OPENAI_API_KEY"), "CODEX_HOME="+dir)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("codex login: %w", err)
	}
	return nil
}

// tryCodexAccount asks Codex for one word under OpenAI account a, as a
// cell would run, and returns what it said or why it failed. A ChatGPT
// login's call is a saved one, not --ephemeral: only a saved run writes
// the rollout file that carries the login's quota, which is
// read and then deleted. An OpenAI key has no quota to read.
func tryCodexAccount(ctx context.Context, a accounts.Account) (string, *accounts.Reading, error) {
	home := logx.Home()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	codex, err := companion.Find(codexSpec)
	if err != nil {
		return err.Error(), nil, err
	}
	args := []string{"exec", "--json", "--skip-git-repo-check", "--ephemeral", "--ignore-user-config", "Reply with the single word OK."}
	env, codexHome := envWithout("CODEX_HOME", "CODEX_API_KEY", "OPENAI_API_KEY"), accounts.CodexHome(home, a.Name)
	if a.Kind == accounts.ChatGPT {
		args = slices.DeleteFunc(args, func(s string) bool { return s == "--ephemeral" })
		env = append(env, "CODEX_HOME="+codexHome)
	} else {
		secret, err := accounts.Secret(home, a.Name)
		if err != nil {
			return err.Error(), nil, err
		}
		empty, err := os.MkdirTemp("", "lattice-codex-")
		if err != nil {
			return err.Error(), nil, err
		}
		defer os.RemoveAll(empty)
		env = append(env, "CODEX_HOME="+empty, "CODEX_API_KEY="+secret) // no other login to fall back on
	}
	argv := codex.Argv(args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env, cmd.Dir = env, os.TempDir()
	// Cut off, the whole process group ends, and a child still holding the
	// output cannot keep the caller waiting (as askHaiku).
	sysx.KillGroupOnCancel(cmd)
	cmd.WaitDelay = callWaitDelay
	var out bytes.Buffer
	cmd.Stdout = &out
	started := time.Now()
	err = cmd.Run()
	res, _ := pod.Meter(&out, io.Discard, "") // reading from memory cannot fail
	var quota *accounts.Reading
	if a.Kind == accounts.ChatGPT {
		quota = takeRollout(codexHome, started, time.Now().UTC())
	}
	if err == nil && res.IsError {
		err = errors.New(res.Said)
	}
	if err != nil {
		return cmp.Or(res.Said, err.Error()), quota, fmt.Errorf("account %s: %w", a.Name, err)
	}
	return res.Said, quota, nil
}

// envWithout is this process's environment less the named variables.
func envWithout(names ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); !slices.Contains(names, k) {
			env = append(env, kv)
		}
	}
	return env
}

// authJSONClash refuses --auth-json with a flag it cannot go with: it
// imports a ChatGPT login, so it runs no sign-in and takes no key.
func authJSONClash(codex, apiKey, paste, stdin, device bool) error {
	if !codex {
		return errors.New("--auth-json imports a Codex login: add --codex")
	}
	for _, f := range []struct {
		name string
		set  bool
	}{{"--api-key", apiKey}, {"--paste", paste}, {"--stdin", stdin}, {"--device-auth", device}} {
		if f.set {
			return fmt.Errorf("--auth-json takes no %s: it imports a ChatGPT login, with no sign-in and no key", f.name)
		}
	}
	return nil
}

// importCodexAccount adds a as the ChatGPT login in the auth.json at path:
// a copy of that file in place of `codex login`. From then on
// lattice's Codex is the login's only refresher.
func importCodexAccount(a accounts.Account, path string) error {
	home := logx.Home()
	a.Kind = accounts.ChatGPT
	if err := importCodexLogin(home, a.Name, path); err != nil {
		return err
	}
	if err := accounts.Add(home, a, ""); err != nil {
		return err
	}
	at, err := accounts.LastRefresh(home, a.Name)
	fmt.Print(importedMessage(a.Name, path, at, err == nil && !at.IsZero(), time.Now()))
	return nil
}

// importCodexLogin writes the ChatGPT login at path, unchanged, as account
// name's auth.json. It refuses anything else, and the user's own Codex
// login: two Codexes refreshing one login log each other out.
func importCodexLogin(home, name, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("account %s: %w", name, err)
	}
	if err := checkCodexAuth(b, path, name); err != nil {
		return err
	}
	if live := liveCodexAuth(); live != "" && sameFile(path, live) {
		return fmt.Errorf("%s is the login your own Codex uses, and both would refresh it: sign in a separate login with lattice accounts add %s --codex (or --device-auth)", path, name)
	}
	if err := refuseHeldLogin(home, name, path); err != nil {
		return err
	}
	dir := accounts.CodexHome(home, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("account %s: %w", name, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("account %s: %w", name, err)
	}
	if err := writeWhole(filepath.Join(dir, "auth.json"), b); err != nil {
		return fmt.Errorf("account %s: %w", name, err)
	}
	return nil
}

// refuseHeldLogin refuses path when it is the login of an account lattice
// already holds: a copy would give one login two refreshers. Account
// name's own login is refused too, since it is already there.
func refuseHeldLogin(home, name, path string) error {
	as, err := accounts.Load(home)
	if err != nil {
		return fmt.Errorf("account %s: %w", name, err)
	}
	for _, a := range as {
		if !sameFile(path, filepath.Join(accounts.CodexHome(home, a.Name), "auth.json")) {
			continue
		}
		if a.Name == name {
			return fmt.Errorf("%s is already account %s's login: nothing to import", path, name)
		}
		return fmt.Errorf("%s is lattice account %s's own login; importing it gives one login two refreshers: sign in a new login with lattice accounts add %s --codex", path, a.Name, name)
	}
	return nil
}

// checkCodexAuth says whether b, read from path, is a Codex ChatGPT login:
// tokens with an access and a refresh token.
func checkCodexAuth(b []byte, path, name string) error {
	var auth struct {
		APIKey string `json:"OPENAI_API_KEY"`
		Tokens struct {
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(b, &auth); err == nil && auth.Tokens.Access != "" && auth.Tokens.Refresh != "" {
		return nil
	}
	if auth.APIKey != "" {
		return fmt.Errorf("%s holds an OpenAI API key, not a ChatGPT login: use lattice accounts add %s --codex --api-key", path, name)
	}
	return fmt.Errorf("%s is not a Codex ChatGPT login (no access and refresh token)", path)
}

// liveCodexAuth is the login file of the user's own Codex.
func liveCodexAuth() string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return filepath.Join(h, "auth.json")
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(h, ".codex", "auth.json")
}

// sameFile says whether a and b are one file, through symlinks, hard
// links and a case-insensitive file system.
func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

// writeWhole writes b to path owner-only through a temporary file in the
// same directory, so no reader ever sees half of it.
func writeWhole(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".auth.json-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // gone after the rename; left only by a failure
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// importedMessage is the reply to an imported login: its age, where its
// units may run (ShipFor), and to stop using the source copy, whose next
// refresh would log lattice's copy out where lattice cannot see it.
func importedMessage(name, path string, at time.Time, known bool, now time.Time) string {
	age := "last refresh unknown"
	if known {
		age = "last refreshed " + daysAgo(now.Sub(at))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "account %s added (%s, imported from %s, %s); `lattice accounts test %s` checks it\n", name, accounts.ChatGPT, path, age, name)
	if !known || now.Sub(at) >= accounts.ShipFor {
		b.WriteString("its units run on this machine until Codex refreshes it, then also in sandboxes\n")
	}
	fmt.Fprintf(&b, "stop using %s anywhere else: a refresh there rotates the refresh token and logs lattice's copy out\n", path)
	return b.String()
}

// daysAgo is d as whole days past.
func daysAgo(d time.Duration) string {
	switch n := int(d / (24 * time.Hour)); {
	case n <= 0:
		return "today"
	case n == 1:
		return "1 day ago"
	default:
		return fmt.Sprintf("%d days ago", n)
	}
}
