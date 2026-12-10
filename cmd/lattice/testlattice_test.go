package main

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/tmux"
)

// testLattice builds a Lattice on a throwaway socket with state in a temp dir and
// a "fake" admiral profile that just sleeps.
func testLattice(t *testing.T) *lattice.Lattice {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COPILOT_HOME", t.TempDir())
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "no-config.toml"))
	t.Setenv("LATTICE_ADMIRAL_PROFILE", "fake")
	t.Setenv("LATTICE_ADMIRAL_DIR", home)
	t.Setenv("LATTICE_SUPERVISOR_PROFILE", "")
	t.Setenv("LATTICE_SUPERVISOR_DIR", "")
	os.WriteFile(filepath.Join(home, "tools.toml"), []byte("[fake]\ncommand = \"sh\"\nargs = [\"-c\", \"sleep 300\"]\npatterns = \"fake\"\n[sup2]\ncommand = \"sh\"\nargs = [\"-c\", \"sleep 301\"]\npatterns = \"fake\"\n"), 0o644)
	tc := &tmux.Client{Socket: fmt.Sprintf("lattice-test-%d", rand.Int63()), Config: "/dev/null"}
	t.Cleanup(func() { tc.KillServer() })
	f, err := lattice.New(tc, home, "/nonexistent/lattice")
	if err != nil {
		t.Fatal(err)
	}
	// copilot and claude need not be installed where the tests run.
	f.LookCmd = func(string) error { return nil }
	return f
}

// isolate points lattice's state and config at temp dirs.
func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("LATTICE_HOME", t.TempDir())
	t.Setenv("LATTICE_CONFIG", filepath.Join(t.TempDir(), "none.toml"))
}
