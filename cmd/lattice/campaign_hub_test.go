package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/actava-ai/lattice/internal/campaign"
)

// A pool's hub stays up while another campaign on this machine still runs
// on that pool; a stopped one, one on another pool, or the campaign itself
// does not keep it.
func TestPoolInUse(t *testing.T) {
	home := t.TempDir()
	put := func(id, pool, log string) {
		t.Helper()
		dir := campaign.Dir(home, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		toml := "[campaign]\npool = \"" + pool + "\"\n\n[unit.a]\ncmd = \"true\"\n"
		if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte(toml), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "state.jsonl"), []byte(log), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stopped := `{"at":"2026-12-01T00:00:00Z","ev":"stopped"}` + "\n"
	put("self", "science", "")
	put("other-pool", "measure", "")
	put("stopped", "science", stopped)
	for _, tc := range []struct {
		name string
		add  func()
		want bool
	}{
		{"only itself, a stopped one and another pool's", func() {}, false},
		{"another campaign running on the pool", func() { put("running", "science", "") }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.add()
			if got := poolInUse(home, "science", "self"); got != tc.want {
				t.Errorf("poolInUse = %v, want %v", got, tc.want)
			}
		})
	}
}
