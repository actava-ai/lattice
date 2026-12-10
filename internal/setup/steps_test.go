package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestClaudeStep(t *testing.T) {
	for _, tc := range []struct {
		name  string
		keys  []rune
		setup func(f *fake)
		check func(t *testing.T, f *fake)
	}{
		{"all passing is one line", nil, nil, func(t *testing.T, f *fake) {
			t.Helper()
			f.has(t, "o  This machine -", "ok tmux 3.8  lattice needs 3.3 or newer", "ok Claude replied in 0s", "`  Done.")
			f.lacks(t, "+- Checks")
		}},
		{"a warning shows under Ready", nil, func(f *fake) {
			f.env.Machine = func(context.Context) []Item {
				return []Item{{Name: "tmux", Detail: "tmux 3.8", Level: OK}, {Name: "PATH", Detail: "no ~/.local/bin", Fix: "add it", Level: Warn}}
			}
		}, func(t *testing.T, f *fake) {
			t.Helper()
			f.has(t, "o  This machine -", "|  ! PATH  no ~/.local/bin", "|    -> add it")
		}},
		{"not installed, then found", []rune{Enter}, func(f *fake) {
			n := 0
			f.env.Claude = func(context.Context) Item {
				n++
				if n == 1 {
					return Item{Name: "claude", Level: Fail}
				}
				return Item{Name: "claude", Detail: "found", Level: OK}
			}
		}, func(t *testing.T, f *fake) {
			t.Helper()
			f.has(t, "x  Claude Code is not installed", "npm install -g @anthropic-ai/claude-code", "ok Claude Code  signed in, replied in 0s")
		}},
		{"not signed in asks, then runs the login", []rune{Enter}, func(f *fake) {
			f.env.Auth = func(context.Context) (Auth, error) { return Auth{}, nil }
		}, func(t *testing.T, f *fake) {
			t.Helper()
			f.has(t, "x  Claude Code is not signed in", "Enter signs in (opens a browser) | s skips")
			if !slices.Equal(f.attached, []string{"claude auth login"}) || f.lives != 1 {
				t.Errorf("attached %v, %d live checks", f.attached, f.lives)
			}
		}},
		{"live check fails, signs in again", []rune{Enter}, func(f *fake) {
			f.env.LiveCheck = func(context.Context) (string, error) {
				f.lives++
				if f.lives == 1 {
					return "Invalid API key · Please run /login", errors.New("exit status 1")
				}
				return "OK", nil
			}
		}, func(t *testing.T, f *fake) {
			t.Helper()
			f.has(t, "x  Claude did not reply: Invalid API key", "Enter signs in again | s skips", "ok Claude Code  signed in, replied in 0s")
			if len(f.attached) != 1 || f.lives != 2 {
				t.Errorf("attached %v, %d live checks", f.attached, f.lives)
			}
		}},
		{"login cancelled, skipped", []rune{Enter, 's'}, func(f *fake) {
			f.env.Auth = func(context.Context) (Auth, error) { return Auth{}, nil }
			f.env.Attach = func(context.Context, string, ...string) error { return errors.New("signal: interrupt") }
		}, func(t *testing.T, f *fake) {
			t.Helper()
			f.has(t, "x  Sign-in cancelled")
			if f.lives != 0 {
				t.Errorf("%d live checks after a skip", f.lives)
			}
		}},
		{"a required miss waits", []rune{Enter}, func(f *fake) {
			n := 0
			f.env.Machine = func(context.Context) []Item {
				n++
				if n == 1 {
					return []Item{{Name: "tmux", Detail: "not found on PATH", Fix: "install tmux 3.3 or newer", Level: Fail}, {Name: "PATH", Level: OK}}
				}
				return []Item{{Name: "tmux", Detail: "tmux 3.8", Level: OK}, {Name: "PATH", Level: OK}}
			}
		}, func(t *testing.T, f *fake) {
			t.Helper()
			f.has(t, "x  The grid needs these first", "x tmux  not found on PATH", "-> install tmux", "Checked again:", "ok tmux 3.8\n")
			if strings.Count(f.out.String(), "ok PATH\n") != 1 || f.lives != 1 {
				t.Errorf("%d live checks:\n%s", f.lives, f.out.String())
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.keys...)
			if tc.setup != nil {
				tc.setup(f)
			}
			if res := f.run(t, "claude"); res.Stopped {
				t.Fatalf("stopped:\n%s", f.out.String())
			}
			tc.check(t, f)
		})
	}
}

func TestAgentsStep(t *testing.T) {
	for _, tc := range []struct {
		name   string
		keys   []rune
		cur    Current
		agents []Agent
		want   string // config.toml after
		has    []string
	}{
		{"untick copilot: only claude's profile left", []rune{KeyDown, Space, Enter, Enter, Enter}, Current{},
			nil, "[defaults]\nprofile = \"claude\"\n\n[profile.claude]\nmode = \"accept-edits\"\n",
			[]string{"o  Which coding agents do you use?\n|  claude"}},
		{"run everything needs a yes", []rune{Enter, Enter, KeyDown, Enter, Enter, KeyDown, Enter, 'y', Enter}, Current{Profile: "claude"},
			nil, "[defaults]\nmode = \"auto\"\n",
			[]string{"o  Without asking -", "o  Allow it?\n|  No\n", "o  Allow it?\n|  Yes, without asking\n", "Local agents will edit any file"}},
		{"the current setting is kept: nothing to write", []rune{Enter, Enter, Enter}, Current{Profile: "copilot", ClaudeMode: "accept-edits", ClaudeModeSet: true},
			nil, "", []string{"`  Done."}},
		{"only claude: nothing asked but permissions", []rune{KeyUp, Enter, Enter}, Current{},
			[]Agent{{Command: "claude", Profiles: []string{"claude"}, Installed: true}},
			"[defaults]\nprofile = \"claude\"\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.keys...)
			f.cur = tc.cur
			if tc.agents != nil {
				f.env.Agents = func(context.Context) []Agent { return tc.agents }
			}
			f.run(t, "agents")
			if got := f.config(t); got != tc.want {
				t.Errorf("config.toml = %q, want %q\n%s", got, tc.want, f.out.String())
			}
			f.has(t, tc.has...)
		})
	}
}

func TestPermConfig(t *testing.T) {
	for _, tc := range []struct {
		perm string
		cur  Current
		want string
	}{
		{permEdits, Current{}, `profile.claude.mode="accept-edits"`},
		{permEdits, Current{DefaultMode: "auto", ClaudeMode: "auto"}, `defaults.mode="" profile.claude.mode="accept-edits"`},
		{permAsk, Current{DefaultMode: "auto", ClaudeMode: "accept-edits", ClaudeModeSet: true}, `defaults.mode="" profile.claude.mode=""`},
		{permAsk, Current{}, ``},
		{permAuto, Current{ClaudeMode: "accept-edits", ClaudeModeSet: true}, `defaults.mode="auto" profile.claude.mode="auto"`},
		{permAuto, Current{}, `defaults.mode="auto"`},
	} {
		var got []string
		for _, e := range permConfig(tc.perm, tc.cur) {
			got = append(got, e.Table+"."+e.Key+"="+e.Value)
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("permConfig(%s, %+v) = %v, want %s", tc.perm, tc.cur, got, tc.want)
		}
	}
}

func TestCampaignsStep(t *testing.T) {
	for _, tc := range []struct {
		name  string
		keys  []rune
		setup func(f *fake)
		want  string
		has   []string
	}{
		{"not now writes nothing", []rune{KeyUp, Enter}, nil, "", []string{"o  Run campaigns in the cloud?\n|  Not now"}},
		{"another number, a new pool name", []rune{Enter, 's', 'c', 'i', Enter, KeyDown, KeyDown, Enter, '0', Enter, Backspace, '4', '0', Enter, KeyDown, Enter, Enter}, nil,
			"[pools.sci]\nprofile = \"claude\"\nmax = \"40\"\nlocal_agents = \"off\"\n",
			[]string{"A whole number, 1 or more.", "o  Sandboxes at once\n|  40", "o  Also run units on this machine?\n|  Never"}},
		{"credentials skipped: no pool asked", []rune{Enter, 's'}, func(f *fake) {
			n := 0
			f.env.ModalCreds = func() bool { n++; return n == 1 } // offered, then gone
			f.env.ModalCLI = func() bool { return false }
		}, "", []string{"|  ! Modal credentials  not found\n|    -> pip install modal && modal setup\n|  Enter checks again | s skips\n",
			"o  Modal -", "|  Campaigns left for later: lattice setup campaigns  |"}},
		{"no binary, no checkout", []rune{Enter, 's'}, func(f *fake) {
			f.env.PoolBinary = func() error { return errors.New("none") }
			f.env.SourceRepo = func() (string, bool) { return "", false }
		}, "", []string{"x sandbox binary  not installed: the install line puts it there", "-> curl -fsSL https://raw.githubusercontent.com/actava-ai/lattice/main/install.sh | sh\n", "Enter checks again | s skips"}},
		{"no binary, no checkout, a moved home", []rune{Enter, 's'}, func(f *fake) {
			f.env.PoolBinary = func() error { return errors.New("none") }
			f.env.SourceRepo = func() (string, bool) { return "", false }
			f.env.HomeSet = true
		}, "", []string{"install.sh | LATTICE_HOME=/", " sh\n"}},
		{"no binary: make it in the default home", []rune{Enter, 's'}, func(f *fake) {
			f.env.PoolBinary = func() error { return errors.New("none") }
		}, "", []string{"-> cd /src/lattice && make pool-binary\n"}},
		{"no binary: make it in a moved home", []rune{Enter, 's'}, func(f *fake) {
			f.env.PoolBinary = func() error { return errors.New("none") }
			f.env.HomeSet = true
		}, "", []string{"-> cd /src/lattice && LATTICE_HOME=/", " make pool-binary"}},
		{"no binary: a moved home under ~ is said with ~", []rune{Enter, 's'}, func(f *fake) {
			f.env.PoolBinary = func() error { return errors.New("none") }
			f.env.HomeSet = true
			f.env.Home = filepath.Join(os.Getenv("HOME"), "lab", ".lattice")
		}, "", []string{"-> cd /src/lattice && LATTICE_HOME=~/lab/.lattice make pool-binary\n"}},
		{"modal setup ends with no credentials: asks, no relaunch", []rune{KeyDown, Enter, 's'}, func(f *fake) {
			f.env.ModalCreds = func() bool { return false }
		}, "", []string{"x Modal credentials  still not found after modal setup", "Enter signs in again | s skips"}},
		{"existing pool kept", []rune{Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "science", Max: 100, Local: "auto"}}
		}, "", []string{"o  Campaign pool -", "|  science | Modal | up to 100 sandboxes", "|  Units also run on this machine when memory allows.", "o  Keep this pool?\n|  Keep it"}},
		{"existing pool changed keeps its name", []rune{KeyDown, Enter, Enter, KeyDown, Enter, Enter, Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "science", Max: 100, Local: "auto"}}
		}, "[pools.science]\nmax = \"5000\"\n", []string{"ok sandbox binary  found", "-+\n|\n*  How many sandboxes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.keys...)
			t.Setenv("HOME", t.TempDir())
			f.env.Width = func() int { return 400 } // a fix line whole, on one line
			if tc.setup != nil {
				tc.setup(f)
			}
			f.run(t, "campaigns")
			if got := f.config(t); got != tc.want {
				t.Errorf("config.toml = %q, want %q\n%s", got, tc.want, f.out.String())
			}
			f.has(t, tc.has...)
		})
	}
}

func TestAccountStep(t *testing.T) {
	t.Run("failed test not kept, asked again", func(t *testing.T) {
		f := newFake(t, KeyDown, Enter, Enter, KeyDown, KeyDown, Enter)
		f.secrets = []string{"sk-ant-api-bad"}
		var pasted []bool
		f.env.TryAccount = func(_ context.Context, _, _ string, paste bool) (string, error) {
			f.tries++
			pasted = append(pasted, paste)
			return "Invalid API key", errors.New("exit status 1")
		}
		f.run(t, "accounts")
		f.has(t, "x  Claude did not reply: Invalid API key")
		if f.tries != 1 || !pasted[0] {
			t.Errorf("tries = %d, pasted = %v", f.tries, pasted)
		}
	})
	t.Run("empty paste goes back", func(t *testing.T) {
		f := newFake(t, KeyDown, Enter, Enter, KeyDown, KeyDown, Enter)
		f.secrets = []string{""}
		f.run(t, "accounts")
		if f.tries != 0 || strings.Count(f.out.String(), "o  Add a Claude account") != 2 {
			t.Errorf("tries = %d:\n%s", f.tries, f.out.String())
		}
	})
	t.Run("none signed in: the codex line alone, not under Signed in", func(t *testing.T) {
		f := newFake(t, KeyDown, KeyDown, Enter)
		f.env.Codex = func() bool { return true }
		f.run(t, "accounts")
		f.has(t, "o  Accounts -", "OpenAI for Codex: lattice accounts add <name> --codex")
		f.lacks(t, "Signed in")
	})
	t.Run("two accounts; an added one is a wall", func(t *testing.T) {
		f := newFake(t, Enter, Enter, 'y', Esc, KeyDown, Enter, Enter, 'n')
		f.accounts = []Account{{Name: "me", Kind: "chatgpt"}}
		f.env.Codex = func() bool { return true }
		f.secrets = []string{"a", "b"}
		f.run(t, "accounts")
		f.has(t, "o  Signed in -", "|  me  ChatGPT for Codex", "OpenAI for Codex: lattice accounts add <name> --codex", "-+\n|\n*  Add a Claude account", "o  Account name\n|  me-2", "o  Account name\n|  me-3")
		if f.tries != 2 {
			t.Errorf("tries = %d", f.tries)
		}
	})
}

func TestAccountName(t *testing.T) {
	for _, tc := range []struct {
		as   []Account
		want string
	}{
		{nil, "me"},
		{[]Account{{Name: "me", Anthropic: true}}, "me-2"},
		{[]Account{{Name: "me", Kind: "chatgpt"}, {Name: "me-2", Kind: "chatgpt"}}, "me-3"},
	} {
		if got := accountName(tc.as); got != tc.want {
			t.Errorf("accountName(%v) = %q, want %q", tc.as, got, tc.want)
		}
	}
}

// Save goes through a symlinked config.toml and keeps what was there.
func TestSaveThroughSymlink(t *testing.T) {
	f := newFake(t, Enter, Enter, Enter, Enter, 'q')
	target := filepath.Join(t.TempDir(), "real.toml")
	if err := os.WriteFile(target, []byte("[squad]\nmax = 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(f.env.Config), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f.env.Config); err != nil {
		t.Fatal(err)
	}
	f.run(t, "")
	b, _ := os.ReadFile(target)
	if !strings.HasPrefix(string(b), "[squad]\nmax = 3\n\n[defaults]\nprofile = \"claude\"") {
		t.Errorf("target = %q", b)
	}
}

// An account name follows the registry's rule before any sign-in runs.
func TestAccountNameRule(t *testing.T) {
	f := newFake(t, Enter, Backspace, Backspace, 'M', 'e', '!', Enter, Backspace, Backspace, Backspace, 'w', Enter, 'n')
	f.secrets = []string{"tok"}
	f.run(t, "accounts")
	f.has(t, "Want lowercase letters, digits and -, starting with a letter.", "o  Account name\n|  w")
	if f.tries != 1 {
		t.Errorf("tries = %d", f.tries)
	}
}

// The spinner line is cut to the terminal's width like a frame line.
func TestSpinnerFitsWidth(t *testing.T) {
	r, out := promptRunner(t, nil, true)
	now := time.Now()
	r.env.Now = func() time.Time { now = now.Add(time.Second); return now }
	done := make(chan struct{})
	_, _, _ = r.wait(t.Context(), strings.Repeat("checking ", 20), func(context.Context) (string, error) {
		<-time.After(250 * time.Millisecond)
		close(done)
		return "", nil
	})
	<-done
	for l := range strings.SplitSeq(out.String(), "\r") {
		l = strings.TrimSuffix(l, "\x1b[K")
		if len(l) > 39 {
			t.Errorf("spinner line of %d cells on a 40-cell terminal: %q", len(l), l)
		}
	}
	if !strings.Contains(out.String(), "checking") {
		t.Errorf("no spinner drawn: %q", out)
	}
}
