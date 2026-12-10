package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/pool"
)

// storeHub is a hub's store: which dirs it has, and each tree put on it.
type storeHub struct {
	has  bool
	puts map[string][]string // dir -> the file names of the tree put there
}

func (h *storeHub) HasDir(context.Context, string) (bool, error) { return h.has, nil }

func (h *storeHub) PutTreeNew(_ context.Context, tgz []byte, dir string) error {
	zr, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return err
	}
	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		h.puts[dir] = append(h.puts[dir], hdr.Name)
	}
	return nil
}

// A resume on a new hub (its store lacks the campaign's units) puts the
// results and findings that came home back on it; a hub that has them,
// or a campaign with nothing home, gets nothing.
func TestRestoreOnHub(t *testing.T) {
	home := t.TempDir()
	results := campaign.ResultsDir(home, "c1")
	for name, body := range map[string]string{
		"REPORT.md":            "# report",
		"fit-001/summary.md":   "found a",
		"fit-002/out/data.csv": "1,2",
	} {
		p := filepath.Join(results, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	feed, _ := json.Marshal([]pool.Discovery{{ID: "0001-c1-fit-001-1", Agent: "c1-fit-001-1", Campaign: "c1", Headline: "a", At: time.Now()}})
	if err := os.WriteFile(filepath.Join(campaign.Dir(home, "c1"), campaign.FeedFile), feed, 0o644); err != nil {
		t.Fatal(err)
	}
	units := filepath.Dir(pool.UnitDir("c1", "x"))
	for _, tc := range []struct {
		name string
		id   string
		has  bool
		n    int
		want map[string][]string
	}{
		{"a new hub", "c1", false, 3, map[string][]string{
			units:     {"fit-001/summary.md", "fit-002/out/data.csv"},
			pool.Root: {"feed/c1/0001-c1-fit-001-1.json"},
		}},
		{"the hub has them", "c1", true, 0, map[string][]string{}},
		{"nothing came home", "c2", false, 0, map[string][]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &storeHub{has: tc.has, puts: map[string][]string{}}
			n, err := restoreOnHub(t.Context(), h, home, tc.id)
			if err != nil || n != tc.n {
				t.Fatalf("restoreOnHub = %d, %v; want %d", n, err, tc.n)
			}
			for dir := range h.puts {
				slices.Sort(h.puts[dir])
			}
			if len(h.puts) != len(tc.want) {
				t.Fatalf("put %v, want %v", h.puts, tc.want)
			}
			for dir, files := range tc.want {
				if !slices.Equal(h.puts[dir], files) {
					t.Errorf("put in %s: %v, want %v", dir, h.puts[dir], files)
				}
			}
		})
	}
}
