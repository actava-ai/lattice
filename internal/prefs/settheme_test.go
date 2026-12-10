package prefs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetKey(t *testing.T) {
	for _, tc := range []struct{ name, in, table, want string }{
		{"empty file", "", "defaults", "[defaults]\ntheme = \"nord\"\n"},
		{"no such table", "[profile.x]\ncmd = \"y\"", "defaults", "[profile.x]\ncmd = \"y\"\n\n[defaults]\ntheme = \"nord\"\n"},
		{"replaces in place", "[defaults]\nmode = \"auto\"\ntheme = \"lane\"\n[x]\ntheme = \"keep\"\n", "defaults", "[defaults]\nmode = \"auto\"\ntheme = \"nord\"\n[x]\ntheme = \"keep\"\n"},
		{"adds after the table's last key", "# c\n[defaults] # d\nmode = \"auto\"\n\n[x]\n", "defaults", "# c\n[defaults] # d\nmode = \"auto\"\ntheme = \"nord\"\n\n[x]\n"},
		{"keeps comments", "[defaults]\n# theme = \"old\"\nmode = \"\" # why\n", "defaults", "[defaults]\n# theme = \"old\"\nmode = \"\" # why\ntheme = \"nord\"\n"},
		{"other table's key untouched", "[x]\ntheme = \"keep\"\n[defaults]\n", "defaults", "[x]\ntheme = \"keep\"\n[defaults]\ntheme = \"nord\"\n"},
		{"dotted table created", "[defaults]\nmode = \"\"\n", "profile.claude", "[defaults]\nmode = \"\"\n\n[profile.claude]\ntheme = \"nord\"\n"},
		{"dotted table found", "[ profile.\"claude\" ]\nmode = \"auto\"\n[pools.main]\n", "profile.claude", "[ profile.\"claude\" ]\nmode = \"auto\"\ntheme = \"nord\"\n[pools.main]\n"},
		{"array of tables is no table", "[pools.main]\n[[pools.main.x]]\ntheme = \"a\"\n", "pools.main", "[pools.main]\ntheme = \"nord\"\n[[pools.main.x]]\ntheme = \"a\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := setKey(tc.in, tc.table, "theme", `"nord"`); got != tc.want {
				t.Fatalf("got\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

func TestSetKeysInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg", "config.toml")
	edits := []Edit{
		{"defaults", "profile", `"claude"`},
		{"pools.main", "profile", `"claude"`},
		{"pools.main", "max", `"100"`},
		{"pools.main", "local_agents", `"auto"`},
	}
	if err := SetKeys(path, edits); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	want := "[defaults]\nprofile = \"claude\"\n\n[pools.main]\nprofile = \"claude\"\nmax = \"100\"\nlocal_agents = \"auto\"\n"
	if string(b) != want {
		t.Fatalf("got\n%q\nwant\n%q", b, want)
	}
	t.Setenv("LATTICE_CONFIG", path)
	p, err := Load()
	if err != nil || p.DefaultProfile() != "claude" || len(p.PoolNames()) != 1 {
		t.Fatalf("read back %v %v", p, err)
	}
	if c, err := p.Pool("main"); err != nil || c.Max != 100 {
		t.Fatalf("pool %+v %v", c, err)
	}
}

func TestSetThemeThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.toml")
	if err := os.WriteFile(target, []byte("[defaults]\ntheme = \"lane\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.toml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LATTICE_CONFIG", link)
	if err := SetTheme("dracula"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
	b, _ := os.ReadFile(target)
	st, _ := os.Stat(target)
	if string(b) != "[defaults]\ntheme = \"dracula\"\n" || st.Mode().Perm() != 0o600 {
		t.Fatalf("got %q mode %v", b, st.Mode().Perm())
	}
	if p, err := Load(); err != nil || p.Theme() != "dracula" {
		t.Fatalf("read back %v %v", p, err)
	}
}
