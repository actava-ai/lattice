package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
)

// codexImportEnv pins lattice and Codex to temporary homes, so neither the
// user's ~/.lattice nor their own Codex login is read or written.
func codexImportEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	return home
}

// chatGPTLogin is a Codex auth.json holding a ChatGPT login.
func chatGPTLogin(access, refresh string, last time.Time) string {
	return `{"OPENAI_API_KEY":null,"tokens":{"id_token":"i","access_token":"` + access + `","refresh_token":"` + refresh +
		`","account_id":"x"},"last_refresh":"` + last.UTC().Format(time.RFC3339Nano) + `"}`
}

func writeAuth(t *testing.T, dir, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAccountsAddAuthJSON(t *testing.T) {
	valid := chatGPTLogin("acc", "ref", time.Now().Add(-24*time.Hour))
	cases := []struct {
		name  string
		body  string
		flags []string
		want  string // an error containing this; "" for success
	}{
		{"a ChatGPT login", valid, []string{"--codex"}, ""},
		{"no refresh token", chatGPTLogin("acc", "", time.Now()), []string{"--codex"}, "not a Codex ChatGPT login"},
		{"an API key only", `{"OPENAI_API_KEY":"sk-x","tokens":null}`, []string{"--codex"}, "--codex --api-key"},
		{"not JSON", "sk-not-json", []string{"--codex"}, "not a Codex ChatGPT login"},
		{"without --codex", valid, nil, "add --codex"},
		{"with --api-key", valid, []string{"--codex", "--api-key"}, "no --api-key"},
		{"with --paste", valid, []string{"--codex", "--paste"}, "no --paste"},
		{"with --stdin", valid, []string{"--codex", "--stdin"}, "no --stdin"},
		{"with --device-auth", valid, []string{"--codex", "--device-auth"}, "no --device-auth"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := codexImportEnv(t)
			src := writeAuth(t, t.TempDir(), tc.body)
			args := append([]string{"oa", "--auth-json", src}, tc.flags...)
			err := accountsAdd(t.Context(), args)
			dst := filepath.Join(accounts.CodexHome(home, "oa"), "auth.json")
			as, lerr := accounts.Load(home)
			if lerr != nil {
				t.Fatal(lerr)
			}
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("accountsAdd %v = %v, want an error with %q", args, err, tc.want)
				}
				if _, serr := os.Stat(dst); serr == nil || len(as) > 0 {
					t.Fatalf("refused import left auth.json (%v) or accounts %v", serr, as)
				}
				return
			}
			if err != nil {
				t.Fatalf("accountsAdd %v: %v", args, err)
			}
			assertImported(t, home, "oa", tc.body)
		})
	}
}

// assertImported checks account name is a ChatGPT login whose auth.json
// is body, owner-only.
func assertImported(t *testing.T, home, name, body string) {
	t.Helper()
	dir := accounts.CodexHome(home, name)
	got, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil || !bytes.Equal(got, []byte(body)) {
		t.Fatalf("auth.json = %q, %v; want %q", got, err, body)
	}
	for p, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "auth.json"): 0o600} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != want {
			t.Fatalf("%s: mode %v, %v; want %v", p, fi.Mode().Perm(), err, want)
		}
	}
	as, err := accounts.Load(home)
	if err != nil || len(as) != 1 || as[0].Name != name || as[0].Kind != accounts.ChatGPT {
		t.Fatalf("accounts = %+v, %v; want one %s %s", as, err, accounts.ChatGPT, name)
	}
}

// The user's own Codex login is refused however PATH names it: two
// Codexes refreshing one login log each other out.
func TestCodexImportRefusesLiveLogin(t *testing.T) {
	body := chatGPTLogin("acc", "ref", time.Now())
	cases := []struct {
		name  string
		setup func(t *testing.T) string // the PATH given
	}{
		{"$CODEX_HOME/auth.json", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			t.Setenv("CODEX_HOME", dir)
			return writeAuth(t, dir, body)
		}},
		{"~/.codex/auth.json", func(t *testing.T) string {
			t.Helper()
			return writeAuth(t, filepath.Join(os.Getenv("HOME"), ".codex"), body)
		}},
		{"a symlink to it", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			t.Setenv("CODEX_HOME", dir)
			link := filepath.Join(t.TempDir(), "copy.json")
			if err := os.Symlink(writeAuth(t, dir, body), link); err != nil {
				t.Fatal(err)
			}
			return link
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := codexImportEnv(t)
			src := tc.setup(t)
			err := accountsAdd(t.Context(), []string{"oa", "--codex", "--auth-json", src})
			if err == nil || !strings.Contains(err.Error(), "your own Codex") {
				t.Fatalf("import of the live login: %v, want a refusal", err)
			}
			if as, _ := accounts.Load(home); len(as) > 0 {
				t.Fatalf("accounts = %+v, want none", as)
			}
		})
	}
}

// A login imported over an account of that name replaces it, as signing
// in again does.
func TestCodexImportReplacesAccount(t *testing.T) {
	home := codexImportEnv(t)
	if err := accounts.Add(home, accounts.Account{Name: "oa", Kind: accounts.OpenAIKey}, "sk-old"); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"first", "second"} {
		body := chatGPTLogin(token, "ref-"+token, time.Now())
		if err := accountsAdd(t.Context(), []string{"oa", "--codex", "--auth-json", writeAuth(t, t.TempDir(), body)}); err != nil {
			t.Fatalf("import %s: %v", token, err)
		}
		assertImported(t, home, "oa", body)
	}
}

// The login of an account lattice already holds is refused: a copy would
// give it two refreshers. Nothing is written and a1 is left as it was.
func TestCodexImportRefusesHeldLogin(t *testing.T) {
	cases := []struct {
		name, as, want string
	}{
		{"another account's login", "a2", "lattice account a1's own login"},
		{"the account's own login", "a1", "already account a1's login"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := codexImportEnv(t)
			body := chatGPTLogin("acc", "ref", time.Now())
			if err := accountsAdd(t.Context(), []string{"a1", "--codex", "--auth-json", writeAuth(t, t.TempDir(), body)}); err != nil {
				t.Fatalf("import a1: %v", err)
			}
			held := filepath.Join(accounts.CodexHome(home, "a1"), "auth.json")
			err := accountsAdd(t.Context(), []string{tc.as, "--codex", "--auth-json", held})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("import of a1's login as %s: %v, want an error with %q", tc.as, err, tc.want)
			}
			assertImported(t, home, "a1", body)
			if _, err := os.Stat(accounts.CodexHome(home, "a2")); err == nil {
				t.Fatal("refused import left a CODEX_HOME for a2")
			}
		})
	}
}

func TestCodexImportedMessage(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	const local = "its units run on this machine"
	cases := []struct {
		name      string
		at        time.Time
		known     bool
		age       string
		localOnly bool
	}{
		{"refreshed a day ago", now.Add(-24 * time.Hour), true, "last refreshed 1 day ago", false},
		{"refreshed 8 days ago", now.Add(-8 * 24 * time.Hour), true, "last refreshed 8 days ago", true},
		{"no last_refresh", time.Time{}, false, "last refresh unknown", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := importedMessage("oa", "/x/auth.json", tc.at, tc.known, now)
			if !strings.Contains(msg, "account oa added (chatgpt, imported from /x/auth.json, "+tc.age+")") {
				t.Errorf("message %q: want the age %q", msg, tc.age)
			}
			if strings.Contains(msg, local) != tc.localOnly {
				t.Errorf("message %q: %q line present = %v, want %v", msg, local, !tc.localOnly, tc.localOnly)
			}
			if !strings.Contains(msg, "stop using /x/auth.json anywhere else") {
				t.Errorf("message %q: want the stop-using line", msg)
			}
		})
	}
}
