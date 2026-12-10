package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/daytonax"
	"github.com/actava-ai/lattice/internal/e2bx"
	"github.com/actava-ai/lattice/internal/prefs"
)

func TestCheckPools(t *testing.T) {
	userHome, home := t.TempDir(), t.TempDir()
	cfg := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("LATTICE_CONFIG", cfg)
	t.Setenv("LATTICE_POOL_BINARY", "")
	env := doctorEnv{home: home, userHome: userHome, getenv: func(string) string { return "" }}
	load := func() *prefs.Prefs {
		t.Helper()
		p, err := prefs.Load()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, shown := checkPools(env, load()); shown {
		t.Fatal("no pools, no campaigns: the line should not show")
	}
	if err := os.WriteFile(cfg, []byte("[pools.science]\nprofile = \"fake\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, shown := checkPools(env, load())
	// On linux/amd64 lattice's own binary is the sandboxes' (poolctl.LocalBinary).
	ownBin := runtime.GOOS == "linux" && runtime.GOARCH == "amd64"
	if !shown || c.Level != levelWarn || !strings.Contains(c.Detail, "Modal credentials") || strings.Contains(c.Detail, "linux/amd64") == ownBin || !strings.Contains(c.Detail, "lattice accounts add") {
		t.Fatalf("no credentials, no binary, no account: %+v", c)
	}
	// Both ways to get the binary are named: a release install and a source build.
	if !ownBin && (!strings.Contains(c.Detail, "install.sh | sh` again") || !strings.Contains(c.Detail, "make pool-binary") || !strings.Contains(c.Detail, "$LATTICE_POOL_BINARY")) {
		t.Fatalf("the missing binary names no way to get it: %s", c.Detail)
	}
	_ = os.WriteFile(filepath.Join(userHome, ".modal.toml"), []byte("[x]\n"), 0o600)
	bin := filepath.Join(home, "pools", "lattice-linux-amd64")
	_ = os.MkdirAll(filepath.Dir(bin), 0o755)
	_ = os.WriteFile(bin, []byte("x"), 0o755)
	if c, _ := checkPools(env, load()); c.Level != levelWarn || !strings.Contains(c.Detail, "lattice accounts add") || strings.Contains(c.Detail, "linux/amd64") {
		t.Fatalf("credentials and binary, no account: %+v", c)
	}
	if err := accounts.Add(home, accounts.Account{Name: "mine", Kind: accounts.OAuth}, "sk-ant-oat01-test"); err != nil {
		t.Fatal(err)
	}
	if c, _ := checkPools(env, load()); c.Level != levelOK {
		t.Fatalf("with all three: %+v", c)
	}
}

// Each pool's provider shows in the line, and only the providers in use
// need credentials: a Daytona pool its key, from the variable or the file
// setup writes; Modal's only when a pool runs on Modal.
func TestCheckPoolsProviders(t *testing.T) {
	userHome := t.TempDir()
	home := filepath.Join(userHome, ".lattice")
	cfg := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("LATTICE_CONFIG", cfg)
	bin := filepath.Join(t.TempDir(), "lattice-linux-amd64")
	_ = os.WriteFile(bin, []byte("x"), 0o755)
	t.Setenv("LATTICE_POOL_BINARY", bin)
	if err := accounts.Add(home, accounts.Account{Name: "mine", Kind: accounts.OAuth}, "sk-ant-oat01-test"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, toml string
		envKey     string
		keyFile    bool
		level      string
		has, lacks []string
	}{
		{"daytona without a key", "[pools.main]\nprovider = \"daytona\"\n", "", false, levelWarn,
			[]string{"main · Daytona", "a Daytona key", "lattice setup campaigns"}, []string{"Modal"}},
		{"daytona key in the variable", "[pools.main]\nprovider = \"daytona\"\n", "dtn_x", false, levelOK,
			[]string{"main · Daytona", "Daytona key (DAYTONA_API_KEY)"}, []string{"Modal", "dtn_x"}},
		{"daytona key in the file", "[pools.main]\nprovider = \"daytona\"\n", "", true, levelOK,
			[]string{"Daytona key (~/.lattice/daytona/key)"}, []string{"Modal", "dtn_file"}},
		{"both providers, Modal lacking", "[pools.main]\nprovider = \"daytona\"\n[pools.sci]\nprofile = \"fake\"\n", "dtn_x", false, levelWarn,
			[]string{"main · Daytona", "sci · Modal", "missing Modal credentials"}, []string{"Daytona key"}},
		{"e2b without a key", "[pools.main]\nprovider = \"e2b\"\ne2b_plan = \"hobby\"\n", "", false, levelWarn,
			[]string{"main · E2B Hobby", "an E2B key (set E2B_API_KEY", "lattice setup campaigns"}, []string{"Modal", "Daytona"}},
		{"e2b key in the variable", "[pools.main]\nprovider = \"e2b\"\ne2b_plan = \"pro\"\n", "e2b_x", false, levelOK,
			[]string{"main · E2B Pro", "E2B key (E2B_API_KEY)"}, []string{"Modal", "e2b_x"}},
		{"e2b key in the file", "[pools.main]\nprovider = \"e2b\"\ne2b_plan = \"pro\"\n", "", true, levelOK,
			[]string{"E2B key (~/.lattice/e2b/key)"}, []string{"Modal", "e2b_file"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(cfg, []byte(tc.toml), 0o644); err != nil {
				t.Fatal(err)
			}
			_ = os.RemoveAll(filepath.Join(home, "daytona"))
			_ = os.RemoveAll(filepath.Join(home, "e2b"))
			e2b := strings.Contains(tc.toml, "e2b")
			if tc.keyFile {
				save := daytonax.SaveKey
				if e2b {
					save = e2bx.SaveKey
				}
				if err := save(home, "dtn_file"); err != nil {
					t.Fatal(err)
				}
			}
			env := doctorEnv{home: home, userHome: userHome, getenv: func(k string) string {
				if (k == daytonax.KeyEnv && !e2b) || (k == e2bx.KeyEnv && e2b) {
					return tc.envKey
				}
				return ""
			}}
			p, err := prefs.Load()
			if err != nil {
				t.Fatal(err)
			}
			c, shown := checkPools(env, p)
			if !shown || c.Level != tc.level {
				t.Fatalf("level %v shown %v, want %v: %+v", c.Level, shown, tc.level, c)
			}
			for _, h := range tc.has {
				if !strings.Contains(c.Detail, h) {
					t.Errorf("detail %q lacks %q", c.Detail, h)
				}
			}
			for _, l := range tc.lacks {
				if strings.Contains(c.Detail, l) {
					t.Errorf("detail %q has %q", c.Detail, l)
				}
			}
		})
	}
}

// Codex is optional: its line shows only once an OpenAI account
// is signed in, and warns when codex is not installed.
func TestCheckCodex(t *testing.T) {
	home := t.TempDir()
	installed := false
	env := doctorEnv{home: home, look: func(string) error {
		if installed {
			return nil
		}
		return os.ErrNotExist
	}}
	if _, shown := checkCodex(env); shown {
		t.Fatal("no OpenAI account: the line should not show")
	}
	if err := accounts.Add(home, accounts.Account{Name: "claudeonly", Kind: accounts.OAuth}, "sk-ant-oat-x"); err != nil {
		t.Fatal(err)
	}
	if _, shown := checkCodex(env); shown {
		t.Fatal("a Claude account alone: the line should not show")
	}
	if err := accounts.Add(home, accounts.Account{Name: "oai", Kind: accounts.OpenAIKey}, "sk-x"); err != nil {
		t.Fatal(err)
	}
	if c, shown := checkCodex(env); !shown || c.Level != levelWarn {
		t.Fatalf("OpenAI account, no codex: %+v", c)
	}
	installed = true
	if c, _ := checkCodex(env); c.Level != levelOK {
		t.Fatalf("with codex: %+v", c)
	}
}
