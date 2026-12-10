// Package accounts is the accounts campaign cells run under:
// Claude subscription tokens (`claude setup-token`) and Anthropic
// API keys for Claude units, ChatGPT logins (`codex login`) and OpenAI API
// keys for Codex units; one pool shared by every campaign, so cells spread across them and a rate
// limit on one slows only that one. The registry holds names and kinds;
// the secrets sit beside it, one 0600 file each, and reach a cell only as
// an environment variable of its box, never in a log, an inbox or the
// campaign's state.
package accounts

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Kinds of account.
const (
	OAuth     = "oauth"      // a Claude subscription's token: CLAUDE_CODE_OAUTH_TOKEN
	APIKey    = "apikey"     // an Anthropic API key: ANTHROPIC_API_KEY
	ChatGPT   = "chatgpt"    // a ChatGPT login for Codex: its auth.json
	OpenAIKey = "openai-key" // an OpenAI API key for Codex: CODEX_API_KEY
)

// Providers: whose model an account runs, so a Claude unit gets an
// Anthropic account and a Codex unit an OpenAI one.
const (
	Anthropic = "anthropic"
	OpenAI    = "openai"
)

// kinds is every kind, with its provider.
var kinds = map[string]string{OAuth: Anthropic, APIKey: Anthropic, ChatGPT: OpenAI, OpenAIKey: OpenAI}

// Provider is whose models the account runs.
func (a Account) Provider() string { return kinds[a.Kind] }

// ProviderOf is the provider a campaign tool's units need: "codex" runs
// OpenAI's models, anything else Claude's.
func ProviderOf(tool string) string {
	if tool == "codex" {
		return OpenAI
	}
	return Anthropic
}

// Account is one sign-in. Max caps the cells it runs at once (0: only rate
// limits decide).
type Account struct {
	Name  string    `json:"name"`
	Kind  string    `json:"kind"`
	Max   int       `json:"max,omitempty"`
	Added time.Time `json:"added"`
}

// Var is the environment variable that carries the account's secret in a
// box: one per account, so a sandbox holds them all without a clash.
func (a Account) Var() string {
	return "LATTICE_ACCT_" + strings.ToUpper(strings.ReplaceAll(a.Name, "-", "_"))
}

// EnvName is what the tool reads the secret from. A ChatGPT login is a
// whole auth.json, which CodexShell writes into a CODEX_HOME of its own.
func (a Account) EnvName() string {
	switch a.Kind {
	case APIKey:
		return "ANTHROPIC_API_KEY"
	case OpenAIKey:
		return "CODEX_API_KEY"
	case ChatGPT:
		return CodexAuthEnv
	}
	return "CLAUDE_CODE_OAUTH_TOKEN"
}

// CodexAuthEnv is the EnvName of a ChatGPT login: no tool reads it.
const CodexAuthEnv = "LATTICE_CODEX_AUTH"

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

// ValidName says whether s can name an account.
func ValidName(s string) bool { return nameRE.MatchString(s) }

func dir(home string) string          { return filepath.Join(home, "accounts") }
func registryPath(home string) string { return filepath.Join(dir(home), "accounts.json") }
func secretPath(home, name string) string {
	return filepath.Join(dir(home), "secrets", name)
}

// Load is the registered accounts, by name; none is not an error.
func Load(home string) ([]Account, error) {
	b, err := os.ReadFile(registryPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("accounts: %w", err)
	}
	var as []Account
	if err := json.Unmarshal(b, &as); err != nil {
		return nil, fmt.Errorf("accounts: %s: %w", registryPath(home), err)
	}
	slices.SortFunc(as, func(a, b Account) int { return strings.Compare(a.Name, b.Name) })
	return as, nil
}

func save(home string, as []Account) error {
	b, err := json.MarshalIndent(as, "", "  ")
	if err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	return writeFile(registryPath(home), b)
}

// writeFile writes b to path through a temporary file, owner-only.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	return nil
}

// Add registers a, with its secret, replacing an account of that name.
func Add(home string, a Account, secret string) error {
	if !ValidName(a.Name) {
		return fmt.Errorf("account %q: want lowercase letters, digits and -, starting with a letter", a.Name)
	}
	if _, ok := kinds[a.Kind]; !ok {
		return fmt.Errorf("account %s: kind %q: want %s, %s, %s or %s", a.Name, a.Kind, OAuth, APIKey, ChatGPT, OpenAIKey)
	}
	as, err := Load(home)
	if err != nil {
		return err
	}
	if a.Kind == ChatGPT { // signed in by codex login, in CodexHome
		if !fileExists(filepath.Join(CodexHome(home, a.Name), "auth.json")) {
			return fmt.Errorf("account %s: no Codex login in %s", a.Name, CodexHome(home, a.Name))
		}
	} else {
		if secret = strings.TrimSpace(secret); secret == "" {
			return fmt.Errorf("account %s: empty secret", a.Name)
		}
		if err := writeFile(secretPath(home, a.Name), []byte(secret)); err != nil {
			return err
		}
	}
	as = slices.DeleteFunc(as, func(x Account) bool { return x.Name == a.Name })
	if err := save(home, append(as, a)); err != nil {
		return err
	}
	if err := Unpark(home, a.Name); err != nil && !strings.Contains(err.Error(), "not resting") {
		return err // signed in again: whatever rested it may be over
	}
	return dropQuota(home, a.Name) // and what was read of it may be another account's
}

// Remove forgets an account and its secret.
func Remove(home, name string) error {
	as, err := Load(home)
	if err != nil {
		return err
	}
	n := len(as)
	as = slices.DeleteFunc(as, func(x Account) bool { return x.Name == name })
	if len(as) == n {
		return fmt.Errorf("no account %s", name)
	}
	if err := os.Remove(secretPath(home, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("accounts: %w", err)
	}
	if err := os.RemoveAll(CodexHome(home, name)); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	if err := dropQuota(home, name); err != nil {
		return err
	}
	return save(home, as)
}

// Secret is an account's secret: for a ChatGPT login, its auth.json.
func Secret(home, name string) (string, error) {
	path := secretPath(home, name)
	if p := filepath.Join(CodexHome(home, name), "auth.json"); fileExists(p) {
		path = p
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("account %s: %w", name, err)
	}
	return strings.TrimSpace(string(b)), nil
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// Env is every account's secret under its Var: what a box is given so its
// cells can run under any of them.
func Env(home string, as []Account) (map[string]string, error) {
	env := make(map[string]string, len(as))
	for _, a := range as {
		s, err := Secret(home, a.Name)
		if err != nil {
			return nil, err
		}
		env[a.Var()] = s
	}
	return env, nil
}

// CodexHome is where ChatGPT account name keeps its Codex login: a
// CODEX_HOME of its own that `codex login` signs in and Codex refreshes
// in place. Cells on this machine use it as it is (HomeEnv); sandboxes
// get a copy of its auth.json.
func CodexHome(home, name string) string { return filepath.Join(dir(home), "codex", name) }

// HomeEnv is the CODEX_HOME of every ChatGPT account in as, under its
// Var plus _HOME: what the local box adds to Env, so its cells use the
// login itself and never a copy that could refresh out from under it.
func HomeEnv(home string, as []Account) map[string]string {
	env := map[string]string{}
	for _, a := range as {
		if a.Kind == ChatGPT {
			env[a.Var()+"_HOME"] = CodexHome(home, a.Name)
		}
	}
	return env
}

// ShipFor is how fresh a ChatGPT login must be for a sandbox to get a
// copy. Codex refreshes a login about 8 days after its last refresh, and a
// sandbox lives at most a day, so a copy younger than this is never
// refreshed in a sandbox: none rotates the refresh token under the others.
const ShipFor = 7 * 24 * time.Hour

// Shippable says whether a sandbox may get account a's secret now: always,
// but for a ChatGPT login whose last refresh is ShipFor old or more, which
// runs on this machine until Codex refreshes it there.
func Shippable(home string, a Account, now time.Time) bool {
	if a.Kind != ChatGPT {
		return true
	}
	at, err := LastRefresh(home, a.Name)
	return err == nil && now.Sub(at) < ShipFor
}

// LastRefresh is when Codex last refreshed account name's login.
func LastRefresh(home, name string) (time.Time, error) {
	b, err := os.ReadFile(filepath.Join(CodexHome(home, name), "auth.json"))
	if err != nil {
		return time.Time{}, fmt.Errorf("account %s: %w", name, err)
	}
	var auth struct {
		LastRefresh time.Time `json:"last_refresh"`
	}
	if err := json.Unmarshal(b, &auth); err != nil {
		return time.Time{}, fmt.Errorf("account %s: auth.json: %w", name, err)
	}
	return auth.LastRefresh, nil
}

// CellEnv is what one cell is told: which variable holds its account's
// secret and what claude reads it as. The secret itself is not in it.
func CellEnv(a Account) map[string]string {
	return map[string]string{"LATTICE_ACCOUNT": a.Name, "LATTICE_ACCOUNT_VAR": a.Var(), "LATTICE_ACCOUNT_ENV": a.EnvName()}
}

// missing ends a cell whose box does not hold its account's secret (a pod
// started before the account was added): a plain failure, worded so
// Refusal does not take it for the account's own and rest it.
const missing = `if [ -z "$(printenv "$LATTICE_ACCOUNT_VAR")" ]; then echo "lattice: this box was started without account $LATTICE_ACCOUNT" >&2; exit 3; fi; `

// Shell is the line a Claude cell's command starts with: it moves its
// account's secret into the variable claude reads, and clears the other
// one, so a pool's default token does not win.
const Shell = `if [ -n "$LATTICE_ACCOUNT_VAR" ]; then ` + missing + `v=$(printenv "$LATTICE_ACCOUNT_VAR"); unset CLAUDE_CODE_OAUTH_TOKEN ANTHROPIC_API_KEY; export "$LATTICE_ACCOUNT_ENV=$v"; fi; `

// CodexShell is the line a Codex cell's command starts with. An OpenAI key
// goes into CODEX_API_KEY. A ChatGPT login is written as auth.json into a
// CODEX_HOME of the cell's own, so cells never share one copy; the copy is
// fresh enough that Codex does not refresh it in the cell (Shippable), so
// no cell rotates the login's refresh token under the others. A campaign
// with Codex units starts only with an OpenAI account, so a pool
// Secret's OPENAI_API_KEY is never used.
const CodexShell = `if [ -n "$LATTICE_ACCOUNT_VAR" ]; then ` + missing + `v=$(printenv "$LATTICE_ACCOUNT_VAR"); unset CODEX_API_KEY OPENAI_API_KEY; ` +
	`if [ "$LATTICE_ACCOUNT_ENV" = ` + CodexAuthEnv + ` ]; then h=$(printenv "${LATTICE_ACCOUNT_VAR}_HOME"); ` +
	`if [ -n "$h" ]; then export CODEX_HOME="$h"; else CODEX_HOME=$(mktemp -d); export CODEX_HOME; ( umask 077; printf '%s' "$v" > "$CODEX_HOME/auth.json" ); fi; ` +
	`else export CODEX_API_KEY="$v"; fi; fi; `
