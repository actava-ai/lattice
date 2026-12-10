package pod

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// A running cell's working folder reaches its unit's work/ in the shared
// workspace, changed files only, caches and big files left out, and its
// step log becomes progress.log.
func TestSnapshotCopiesWorkInProgress(t *testing.T) {
	root, local, work := t.TempDir(), t.TempDir(), t.TempDir()
	p := &Pod{Spec: pool.Spec{Pool: "p", Sandbox: "box", Worker: true}, Root: root, Local: local}
	p.defaults()
	tr := &tracked{spec: pool.Agent{Name: "c-u1-1", Campaign: "c", Unit: "u1", Dir: work}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(work, "node_modules"), 0o755))
	must(os.WriteFile(filepath.Join(work, "fit.py"), []byte("print(1)"), 0o644))
	must(os.WriteFile(filepath.Join(work, "node_modules", "x.js"), []byte("x"), 0o644))
	must(os.WriteFile(filepath.Join(work, "big.bin"), make([]byte, snapMaxFile+1), 0o644))
	must(os.MkdirAll(filepath.Dir(p.logPath(tr.spec.Name)), 0o755))
	must(os.WriteFile(p.logPath(tr.spec.Name), []byte("● reading the data\n  → Bash python3 fit.py\n"), 0o644))

	if n := p.snapshot(tr); n != 2 {
		t.Errorf("first snapshot wrote %d files, want fit.py and progress.log", n)
	}
	unit := filepath.Join(root, relRoot(pool.UnitDir("c", "u1")))
	if b, err := os.ReadFile(filepath.Join(unit, "work", "fit.py")); err != nil || string(b) != "print(1)" {
		t.Errorf("work/fit.py: %q %v", b, err)
	}
	for _, not := range []string{"node_modules/x.js", "big.bin"} {
		if _, err := os.Stat(filepath.Join(unit, "work", not)); err == nil {
			t.Errorf("copied %s", not)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(unit, "progress.log")); !strings.Contains(string(b), "python3 fit.py") {
		t.Errorf("progress.log: %q", b)
	}
	if n := p.snapshot(tr); n != 0 {
		t.Errorf("nothing changed, yet %d files written", n)
	}
	time.Sleep(10 * time.Millisecond) //nolint:forbidigo // a newer mtime for the edit below
	must(os.WriteFile(filepath.Join(work, "fit.py"), []byte("print(2)"), 0o644))
	if n := p.snapshot(tr); n != 1 {
		t.Errorf("one file changed, %d written", n)
	}
}

// snapshotAll runs once a SyncEvery and only for running cells.
func TestSnapshotAllIsTimed(t *testing.T) {
	p := &Pod{Spec: pool.Spec{Pool: "p", Sandbox: "box"}, Root: t.TempDir(), Local: t.TempDir(), SyncEvery: time.Minute}
	p.defaults()
	now := time.Now()
	p.snapshotAll(now)
	if !p.snapped.Equal(now) {
		t.Fatal("first snapshot not taken")
	}
	p.snapshotAll(now.Add(30 * time.Second))
	if !p.snapped.Equal(now) {
		t.Error("a snapshot 30 s after the last, with SyncEvery a minute")
	}
}
