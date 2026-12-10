//go:build unix

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// The laptop's box runs units as processes; a unit that ends well is
// uploaded (its directory and the campaign's findings) before it shows as
// done, and one whose upload fails shows as still working until it works.
func TestLocalBoxRunsUnitsAndUploadsThem(t *testing.T) {
	var (
		mu    sync.Mutex
		files []string
		fail  = true // the first upload fails
	)
	put := func(_ context.Context, tgz []byte) error {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			fail = false
			return errors.New("hub away")
		}
		files = append(files, tarNames(t, tgz)...)
		return nil
	}
	lane, err := startLocal(t.Context(), t.TempDir(), "c1", 2, 0, 0, volumeIO{put: put, get: func(context.Context, time.Time) ([]byte, error) { return nil, nil }}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lane.stop()
	var agents []pool.Agent
	for _, u := range []string{"u1", "u2"} {
		agents = append(agents, pool.Agent{Name: "c1-" + u + "-1", Campaign: "c1", Unit: u, Attempt: 1,
			Argv: []string{"sh", "-c", `echo "found by $LATTICE_UNIT" > "$LATTICE_UNIT_DIR/summary.md"`}})
	}
	if err := lane.assign(agents); err != nil {
		t.Fatal(err)
	}
	var sts []pool.Status
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		sts = lane.index(t.Context())
		if len(sts) == 2 && sts[0].State == pool.Done && sts[1].State == pool.Done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("units did not end: %+v", sts)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"runs/c1/units/u1/summary.md", "runs/c1/units/u2/summary.md"} {
		if !slices.Contains(files, want) {
			t.Errorf("uploaded %v, want %s", files, want)
		}
	}
	if !lane.alive() || lane.slots != 2 {
		t.Errorf("alive %v, slots %d", lane.alive(), lane.slots)
	}
}

func tarNames(t *testing.T, tgz []byte) []string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	var out []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, h.Name)
	}
}

// The local box syncs both ways with one writer per path: its units and
// findings go up, others' come down, and neither overwrites the other's.
func TestLocalBoxSyncsBothWays(t *testing.T) {
	vol := t.TempDir() // the volume, below its root
	var mu sync.Mutex
	var putNames []string
	io := volumeIO{
		put: func(_ context.Context, tgz []byte) error {
			mu.Lock()
			putNames = append(putNames, tarNames(t, tgz)...)
			mu.Unlock()
			return untarInto(vol, tgz, func(string) bool { return false })
		},
		get: func(_ context.Context, _ time.Time) ([]byte, error) {
			return tgzTree(vol, "runs/c1/units", "feed/c1")
		},
	}
	lane, err := startLocal(t.Context(), t.TempDir(), "c1", 2, 0, 0, io, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lane.stop()
	err = lane.assign([]pool.Agent{{Name: "c1-u1-1", Campaign: "c1", Unit: "u1", Attempt: 1,
		Argv: []string{"sh", "-c", `echo mine > "$LATTICE_UNIT_DIR/summary.md"`}}})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if sts := lane.index(t.Context()); len(sts) == 1 && sts[0].State == pool.Done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("u1 did not end")
		}
	}
	write := func(root, name, body string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(vol, "runs/c1/units/r1/summary.md", "theirs")
	write(vol, "feed/c1/0000000000000000001-c1-r1-1.json", "{}")
	write(vol, "runs/c1/units/u1/summary.md", "a stale copy")
	if err := lane.pull(t.Context()); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(lane.root, name)); return string(b) }
	if read("runs/c1/units/r1/summary.md") != "theirs" || read("feed/c1/0000000000000000001-c1-r1-1.json") != "{}" {
		t.Error("a remote unit's files or findings did not come down")
	}
	if got := read("runs/c1/units/u1/summary.md"); got != "mine\n" {
		t.Errorf("the pull overwrote this box's own unit: %q", got)
	}
	mu.Lock()
	putNames = nil
	mu.Unlock()
	write(lane.root, "runs/c1/units/u1/notes.md", "more")
	if err := lane.push(t.Context(), []string{"u1", "r1"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(putNames) != 1 || putNames[0] != "runs/c1/units/u1/notes.md" {
		t.Errorf("pushed %v, want only u1's new file (never r1's, never unchanged ones)", putNames)
	}
}

// The laptop's own change records are its to write: a pull never rewrites
// them, while another box's records and units still come down.
func TestIsOwnCountsTheLaptopsRecords(t *testing.T) {
	l := &localLane{id: "c1", ownUnits: map[string]bool{"u1": true}, ownAgents: map[string]bool{"c1-u1-1": true}}
	feed := rel(pool.FeedDir("c1")) + "/"
	for name, want := range map[string]bool{
		feed + pool.FeedName(laptopAgent, time.Unix(1, 0)): true,
		feed + pool.FeedName("c1-u1-1", time.Unix(1, 0)):   true,
		feed + pool.FeedName("c1-u2-1", time.Unix(1, 0)):   false,
		rel(pool.UnitDir("c1", "u1")) + "/summary.md":      true,
		rel(pool.UnitDir("c1", "u2")) + "/summary.md":      false,
	} {
		if got := l.isOwn(name); got != want {
			t.Errorf("isOwn(%s) = %v, want %v", name, got, want)
		}
	}
}
