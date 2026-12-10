//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/prefs"
)

// A local unit's directory reaches the volume through the hub: packed,
// unpacked in place and committed. Live on Modal: set LATTICE_POOL_LIVE to a
// configured pool's name (it costs a few seconds of the hub).
func TestLivePutTree(t *testing.T) {
	name := os.Getenv("LATTICE_POOL_LIVE")
	if name == "" {
		t.Skip("set LATTICE_POOL_LIVE=<pool> to run against Modal")
	}
	p, err := prefs.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := p.Pool(name)
	if err != nil {
		t.Fatal(err)
	}
	c, err := poolctl.New(t.Context(), cfg, logx.Home())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := up(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	unit := filepath.Join(root, "runs", "livecheck", "units", "u1")
	if err := os.MkdirAll(unit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unit, "summary.md"), []byte("made on the laptop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tgz, err := tgzTree(root, "runs/livecheck/units/u1", "feed/livecheck")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PutTree(t.Context(), tgz, pool.Root); err != nil {
		t.Fatal(err)
	}
	back := filepath.Join(t.TempDir(), "summary.md")
	if err := c.Get(t.Context(), pool.Root+"/runs/livecheck/units/u1/summary.md", back); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(back); string(b) != "made on the laptop\n" {
		t.Errorf("read back %q", b)
	}
}
