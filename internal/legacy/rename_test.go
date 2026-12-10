package legacy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOldCommand(t *testing.T) {
	for _, tc := range []struct {
		argv0 string
		want  bool
	}{
		{"fleet", true},
		{"/home/u/.local/bin/fleet", true},
		{"lattice", false},
		{"/usr/bin/fleetwood", false},
	} {
		if got := OldCommand(tc.argv0); got != tc.want {
			t.Errorf("OldCommand(%q) = %v, want %v", tc.argv0, got, tc.want)
		}
	}
}

// TestCarryEnv: an old variable fills its unset twin and never overrides one
// that is set.
func TestCarryEnv(t *testing.T) {
	t.Setenv("FLEET_RENAME_TEST_A", "old-a")
	t.Setenv("FLEET_RENAME_TEST_B", "old-b")
	t.Setenv("LATTICE_RENAME_TEST_B", "new-b")
	t.Cleanup(func() { _ = os.Unsetenv("LATTICE_RENAME_TEST_A") })
	CarryEnv()
	if got := os.Getenv("LATTICE_RENAME_TEST_A"); got != "old-a" {
		t.Errorf("A = %q, want the old value carried over", got)
	}
	if got := os.Getenv("LATTICE_RENAME_TEST_B"); got != "new-b" {
		t.Errorf("B = %q, want the new value kept", got)
	}
}

func TestAgentFromBranch(t *testing.T) {
	for _, tc := range []struct {
		branch, name string
		ok           bool
	}{
		{"lattice/a1", "a1", true},
		{"fleet/a1", "a1", true},
		{"main", "", false},
		{"feat/x", "", false},
	} {
		name, ok := AgentFromBranch(tc.branch)
		if name != tc.name || ok != tc.ok {
			t.Errorf("AgentFromBranch(%q) = %q, %v; want %q, %v", tc.branch, name, ok, tc.name, tc.ok)
		}
	}
}

// TestRepoPath: the new dir wins, an old-only file is still found, and with
// neither the new path is the one to create.
func TestRepoPath(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		want  string
	}{
		{"new only", []string{".lattice/worker.md"}, ".lattice/worker.md"},
		{"old only", []string{".fleet/worker.md"}, ".fleet/worker.md"},
		{"both", []string{".lattice/worker.md", ".fleet/worker.md"}, ".lattice/worker.md"},
		{"neither", nil, ".lattice/worker.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			top := t.TempDir()
			for _, f := range tc.files {
				p := filepath.Join(top, f)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := RepoPath(top, "worker.md"); got != filepath.Join(top, tc.want) {
				t.Errorf("RepoPath = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestMoveHome: the old home moves and stays as a link, also when a new home
// holding only locks was made first; an explicit LATTICE_HOME moves nothing.
func TestMoveHome(t *testing.T) {
	for _, tc := range []struct {
		name      string
		newLocks  bool
		explicit  bool
		oldGrid   bool
		wantMoved bool
	}{
		{"plain", false, false, false, true},
		{"locks in the way", true, false, false, true},
		{"explicit home", false, true, false, false},
		{"old grid still runs", false, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			was := oldGridRunning
			oldGridRunning = func() bool { return tc.oldGrid }
			t.Cleanup(func() { oldGridRunning = was })
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("LATTICE_CONFIG", filepath.Join(home, "config.toml"))
			t.Setenv("LATTICE_HOME", "")
			if tc.explicit {
				t.Setenv("LATTICE_HOME", filepath.Join(home, "elsewhere"))
			}
			old := filepath.Join(home, ".fleet")
			if err := os.MkdirAll(old, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(old, "board.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.newLocks {
				if err := os.MkdirAll(filepath.Join(home, ".lattice", "locks"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			MoveHome()
			_, err := os.Stat(filepath.Join(home, ".lattice", "board.json"))
			if moved := err == nil; moved != tc.wantMoved {
				t.Fatalf("moved = %v, want %v", moved, tc.wantMoved)
			}
			if tc.wantMoved {
				if st, err := os.Lstat(old); err != nil || st.Mode()&os.ModeSymlink == 0 {
					t.Errorf("old home is not left as a link: %v", err)
				}
			}
			if tc.oldGrid && os.Getenv("LATTICE_HOME") != old {
				t.Errorf("with an old grid running, LATTICE_HOME = %q, want the old home", os.Getenv("LATTICE_HOME"))
			}
		})
	}
}

// TestPinPools: a pool section without app or volume gets the old names, one
// that sets them keeps its own, and other sections are untouched.
func TestPinPools(t *testing.T) {
	in := strings.Join([]string{
		"[defaults]",
		"theme = \"lane\"",
		"",
		"[pools.science]",
		"max = \"100\"",
		"",
		"[pools.own]",
		"app = \"mine\"",
		"volume = \"my-vol\"",
	}, "\n") + "\n"
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PinPools(path, "fleet-pool", "fleet-shared"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	science := out[strings.Index(out, "[pools.science]"):strings.Index(out, "[pools.own]")]
	own := out[strings.Index(out, "[pools.own]"):]
	if !strings.Contains(science, `app = "fleet-pool"`) || !strings.Contains(science, `volume = "fleet-shared"`) {
		t.Errorf("science not pinned:\n%s", science)
	}
	if strings.Contains(own, "fleet-") {
		t.Errorf("own pool changed:\n%s", own)
	}
	if !strings.HasPrefix(out, "[defaults]\ntheme = \"lane\"\n") {
		t.Errorf("defaults changed:\n%s", out)
	}
	if err := PinPools(filepath.Join(t.TempDir(), "none.toml"), "a", "b"); err != nil {
		t.Errorf("a missing config is not an error: %v", err)
	}
}
