package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/campaign"
)

// `lattice pod pack` gives what the laptop's readers take from the shell
// lines: Collect's (campaign.Unpack) and PullTree's (untarInto), files
// and bytes unchanged.
func TestPodPackRoundTrip(t *testing.T) {
	vol := t.TempDir()
	files := map[string]string{"runs/c/units/u1/summary.md": "answer", "runs/c/units/u2/sub/data.txt": "1,2\n", "feed/c/f1.json": "{}"}
	for name, body := range files {
		p := filepath.Join(vol, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pack := func(dir string, args ...string) []byte {
		t.Helper()
		t.Chdir(dir)
		var out strings.Builder
		if err := runPack(args, &out); err != nil {
			t.Fatal(err)
		}
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(out.String()), ""))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	// Collect: run in the units folder, named ./<unit>/<file>.
	got := t.TempDir()
	n, err := campaign.Unpack(pack(filepath.Join(vol, "runs/c/units"), "--max-file", "262144", "."), got)
	if err != nil || n != 2 {
		t.Fatalf("Unpack = %d, %v", n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(got, "u2/sub/data.txt")); string(b) != "1,2\n" {
		t.Errorf("collected %q", b)
	}

	// PullTree: run at the volume's root over the units and the feed.
	mirror := t.TempDir()
	if err := untarInto(mirror, pack(vol, "--max-file", "1048576", "--newer", "1", "runs/c/units", "feed/c"), func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if b, _ := os.ReadFile(filepath.Join(mirror, name)); string(b) != body {
			t.Errorf("%s pulled as %q, want %q", name, b, body)
		}
	}
}
