package trust

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Codex's own trust dialog writes [projects."<dir>"] trust_level = "trusted"
// into config.toml; lattice writes the same and keeps every other byte.
func TestMarkCodex(t *testing.T) {
	const other = "# my codex config\nmodel = \"gpt-5\" # pinned\n\n[mcp_servers.docs]\ncommand = \"docs\"\nargs = [\"a\", \"b\"]\n"
	cases := []struct {
		name, dir, seed, want string
		changed               bool
	}{
		{"new file", "/w/repo", "",
			"[projects.\"/w/repo\"]\ntrust_level = \"trusted\"\n", true},
		{"other tables and comments kept", "/w/repo", other,
			other + "\n[projects.\"/w/repo\"]\ntrust_level = \"trusted\"\n", true},
		{"no final newline", "/w/repo", "model = \"x\"",
			"model = \"x\"\n\n[projects.\"/w/repo\"]\ntrust_level = \"trusted\"\n", true},
		{"untrusted flipped", "/w/repo",
			other + "[projects.\"/w/repo\"]\ntrust_level = \"untrusted\" # said no\n\n[projects.\"/w/b\"]\ntrust_level = \"untrusted\"\n",
			other + "[projects.\"/w/repo\"]\ntrust_level = \"trusted\" # said no\n\n[projects.\"/w/b\"]\ntrust_level = \"untrusted\"\n", true},
		{"table without trust_level", "/w/repo",
			"[projects.\"/w/repo\"]\nnote = 1\n[x]\ntrust_level = \"no\"\n",
			"[projects.\"/w/repo\"]\ntrust_level = \"trusted\"\nnote = 1\n[x]\ntrust_level = \"no\"\n", true},
		{"trailing comment kept", "/w/repo",
			"[projects.\"/w/repo\"]\n  trust_level = 'untrusted'   # said no\n",
			"[projects.\"/w/repo\"]\n  trust_level = \"trusted\" # said no\n", true},
		{"CRLF kept", "/w/repo",
			"model = \"x\"\r\n[projects.\"/w/repo\"]\r\ntrust_level = \"untrusted\"\r\n[x]\r\n",
			"model = \"x\"\r\n[projects.\"/w/repo\"]\r\ntrust_level = \"trusted\"\r\n[x]\r\n", true},
		{"CRLF table appended", "/w/repo", "model = \"x\"\r\n",
			"model = \"x\"\r\n\r\n[projects.\"/w/repo\"]\r\ntrust_level = \"trusted\"\r\n", true},
		{"CRLF line added under the header", "/w/repo", "[projects.\"/w/repo\"]\r\nnote = 1\r\n",
			"[projects.\"/w/repo\"]\r\ntrust_level = \"trusted\"\r\nnote = 1\r\n", true},
		{"last line without newline", "/w/repo", "[projects.\"/w/repo\"]\ntrust_level = \"no\"",
			"[projects.\"/w/repo\"]\ntrust_level = \"trusted\"", true},
		{"literal key already trusted", "/w/repo",
			"[projects.'/w/repo']\ntrust_level = \"trusted\"\n", "", false},
		{"already trusted", "/w/repo",
			other + "[projects.\"/w/repo\"]\ntrust_level = \"trusted\"\n", "", false},
		{"quote and backslash escaped", `/w/a"b\c`, "",
			"[projects.\"/w/a\\\"b\\\\c\"]\ntrust_level = \"trusted\"\n", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			tmpHome(t, home)
			cfg := filepath.Join(home, ".codex")
			if err := os.Mkdir(cfg, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(cfg, "config.toml")
			if c.seed != "" {
				if err := os.WriteFile(path, []byte(c.seed), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r, err := Mark("codex", nil, c.dir)
			if err != nil {
				t.Fatal(err)
			}
			if r.Changed != c.changed || r.Tool != "codex" || r.File != path {
				t.Errorf("result %+v, want changed %v", r, c.changed)
			}
			want := c.want
			if !c.changed {
				want = c.seed
			}
			if b, _ := os.ReadFile(path); string(b) != want {
				t.Errorf("config.toml:\n%s\nwant:\n%s", b, want)
			}
			if r2, err := Mark("codex", nil, c.dir); err != nil || r2.Changed {
				t.Errorf("second Mark: %+v %v", r2, err)
			}
		})
	}
}

func TestMarkCodexUsesCodexHome(t *testing.T) {
	home := t.TempDir()
	tmpHome(t, home)
	cfg := filepath.Join(home, "codex-elsewhere")
	if err := os.Mkdir(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", cfg)
	if _, err := Mark("codex", nil, "/w/repo"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "config.toml")); err != nil {
		t.Error("CODEX_HOME from the environment ignored")
	}
	own := filepath.Join(home, "own")
	if err := os.Mkdir(own, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Mark("codex", map[string]string{"CODEX_HOME": own}, "/w/repo"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(own, "config.toml")); err != nil {
		t.Error("the profile's CODEX_HOME ignored")
	}
}

// Codex never ran: there is nothing to pre-answer and nothing is written.
func TestMarkCodexMissingConfigDir(t *testing.T) {
	home := t.TempDir()
	tmpHome(t, home)
	if _, err := Mark("codex", nil, "/w/repo"); err == nil {
		t.Fatal("want an error when ~/.codex does not exist")
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Errorf("~/.codex created: %v", err)
	}
}

// The dir already under [projects] in another shape: a second definition
// would make Codex reject the file, so lattice leaves it alone.
func TestMarkCodexRefusesAnotherProjectShape(t *testing.T) {
	for _, seed := range []string{
		"[projects]\n\"/w/repo\" = { trust_level = \"untrusted\" }\n",
		"[projects]\n'/w/repo' = { trust_level = \"untrusted\" }\n",
		"projects.\"/w/repo\".trust_level = \"untrusted\"\n",
		"projects.'/w/repo'.trust_level = \"untrusted\"\n",
		"projects = { '/w/repo' = { trust_level = \"untrusted\" } }\n",
	} {
		home := t.TempDir()
		tmpHome(t, home)
		cfg := filepath.Join(home, ".codex")
		if err := os.Mkdir(cfg, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(cfg, "config.toml")
		if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Mark("codex", nil, "/w/repo"); err == nil || !strings.Contains(err.Error(), "not a") {
			t.Errorf("%q: err = %v, want a refusal", seed, err)
		}
		if b, _ := os.ReadFile(path); string(b) != seed {
			t.Errorf("%q: file changed: %q", seed, b)
		}
	}
}
