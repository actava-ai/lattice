package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

type publishRec struct {
	files map[string][]byte // path on the volume -> last content
	puts  int
	trees []string // names in each tree upload
}

func newPublishPool(t *testing.T, root string) (*campaignPool, *publishRec) {
	t.Helper()
	rec := &publishRec{files: map[string][]byte{}}
	return &campaignPool{id: "c1", root: root, pushed: map[string]fileSig{},
		putFile: func(_ context.Context, data []byte, path string) error {
			rec.puts++
			rec.files[path] = data
			return nil
		},
		putNew: func(_ context.Context, tgz []byte, _ string) error {
			rec.trees = append(rec.trees, tarNames(t, tgz)...)
			return nil
		}}, rec
}

func writeRecord(t *testing.T, root, agent string) string {
	t.Helper()
	dir := filepath.Join(root, "feed", "c1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := pool.FeedName(agent, time.Now())
	if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"agent":"`+agent+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return "feed/c1/" + name
}

// A Modal-only campaign's sync puts its units file on the volume, and
// puts it again only when it changed.
func TestPublishUnitsOnlyWhenChanged(t *testing.T) {
	p, rec := newPublishPool(t, t.TempDir())
	want := "/lattice/runs/c1/units.json"
	for _, units := range []string{`{"a":{}}`, `{"a":{}}`, `{"a":{"Done":true}}`} {
		if err := p.Publish(t.Context(), []byte(units), true); err != nil {
			t.Fatal(err)
		}
	}
	if rec.puts != 2 || string(rec.files[want]) != `{"a":{"Done":true}}` {
		t.Errorf("%d uploads, %v; want 2 with the last content", rec.puts, rec.files)
	}
}

func TestPublishRetriesAfterFailure(t *testing.T) {
	p, rec := newPublishPool(t, t.TempDir())
	ok := p.putFile
	p.putFile = func(context.Context, []byte, string) error { return os.ErrDeadlineExceeded }
	if err := p.Publish(t.Context(), []byte(`{}`), true); err == nil {
		t.Fatal("no error from a failed upload")
	}
	p.putFile = ok
	if err := p.Publish(t.Context(), []byte(`{}`), true); err != nil || rec.puts != 1 {
		t.Errorf("retry: %v, %d uploads", err, rec.puts)
	}
}

// The laptop's change records (agent lattice) are published once each, by
// the Modal-only pool and by the lane pool alike; other agents' are not.
func TestPublishUploadsLatticeRecordsOnce(t *testing.T) {
	root := t.TempDir()
	mine := writeRecord(t, root, "lattice")
	writeRecord(t, root, "c1-u1-1")
	p, rec := newPublishPool(t, root)
	lane := &lanePool{remote: p, local: &localLane{id: "c1", root: t.TempDir()}}
	for range 2 {
		if err := lane.Publish(t.Context(), []byte(`{}`), true); err != nil {
			t.Fatal(err)
		}
	}
	if len(rec.trees) != 1 || rec.trees[0] != mine {
		t.Errorf("uploaded %v, want only %s once", rec.trees, mine)
	}
	later := writeRecord(t, root, "lattice")
	if err := p.Publish(t.Context(), []byte(`{}`), true); err != nil {
		t.Fatal(err)
	}
	if len(rec.trees) != 2 || rec.trees[1] != later {
		t.Errorf("uploaded %v, want %s next", rec.trees, later)
	}
}

// A restarted runner has forgotten what it put: a fresh pool over the same
// root publishes the record again, through the put that leaves existing
// files alone, so the volume's copy is not rewritten.
func TestPublishAfterRestartUsesSkipExistingPut(t *testing.T) {
	root := t.TempDir()
	mine := writeRecord(t, root, "lattice")
	for range 2 {
		p, rec := newPublishPool(t, root)
		if err := p.Publish(t.Context(), []byte(`{}`), true); err != nil {
			t.Fatal(err)
		}
		if len(rec.trees) != 1 || rec.trees[0] != mine {
			t.Fatalf("uploaded %v through putNew, want %s", rec.trees, mine)
		}
	}
}

// A unit on the local box reads units.json under its own root: Publish
// leaves it there, and the board marks an earlier attempt's result
// superseded from it.
func TestLanePublishLeavesUnitsUnderLocalRoot(t *testing.T) {
	remote, _ := newPublishPool(t, t.TempDir())
	root := t.TempDir()
	lane := &lanePool{remote: remote, local: &localLane{id: "c1", root: root}}
	units := []byte(`{"u":{"Latest":2}}`)
	for range 2 { // the second call has nothing to rewrite
		if err := lane.Publish(t.Context(), units, false); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(filepath.Join(root, rel(pool.UnitsFile("c1"))))
	if err != nil || !bytes.Equal(got, units) {
		t.Fatalf("units under the local root: %q, %v", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(root, "runs", "c1", ".units-*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
	t.Setenv("LATTICE_POOL_ROOT", root)
	t.Setenv("LATTICE_CAMPAIGN", "c1")
	t.Setenv("LATTICE_POOL", "")
	t.Setenv("LATTICE_UNIT", "me")
	t.Setenv("LATTICE_PEERS", "read")
	d := pool.Discovery{At: time.Now(), Agent: "c1-u-1", Campaign: "c1", Unit: "u", Headline: "old result"}
	if _, err := pod.Discover(root, d); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runBoard(t.Context(), []string{"--all"}, &out); err != nil || !strings.Contains(out.String(), "superseded by attempt 2") {
		t.Errorf("board: %q, %v", out.String(), err)
	}
}
