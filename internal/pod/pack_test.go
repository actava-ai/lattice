package pod

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// unpackNames reads Pack's output back: the names in its tar, in order.
func unpackNames(t *testing.T, out string) []string {
	t.Helper()
	if out == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(out)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	var names []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
}

func writeAt(t *testing.T, root, name string, size int, mt time.Time) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
}

// Pack keeps find's limits: files under the size cap (in whole KiB), only
// those changed after Newer, regular files only, in path order however the
// parallel reads end, up to the total cap.
func TestPackLimits(t *testing.T) {
	old, recent := time.Unix(1000, 0), time.Unix(5000, 0)
	for _, tc := range []struct {
		name string
		o    PackOpts
		want []string
	}{
		{"all, in path order", PackOpts{}, []string{"./a/big", "./a/edge", "./a/under", "./b/recent", "./c/0", "./c/1", "./c/2"}},
		{"under 256 KiB, find's way", PackOpts{MaxFile: 256 << 10}, []string{"./a/under", "./b/recent", "./c/0", "./c/1", "./c/2"}},
		{"changed after", PackOpts{Newer: time.Unix(4000, 0)}, []string{"./b/recent"}},
		{"total cap", PackOpts{MaxFile: 256 << 10, MaxTotal: 255<<10 + 2}, []string{"./a/under", "./b/recent", "./c/0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeAt(t, root, "a/big", 300<<10, old)
			writeAt(t, root, "a/edge", 255<<10+1, old) // rounds up to 256 KiB: left out, as find does
			writeAt(t, root, "a/under", 255<<10, old)
			writeAt(t, root, "b/recent", 1, recent)
			for i := range 3 {
				writeAt(t, root, filepath.Join("c", string(rune('0'+i))), 1, old)
			}
			if err := os.Symlink(filepath.Join(root, "a/under"), filepath.Join(root, "b/link")); err != nil {
				t.Fatal(err)
			}
			t.Chdir(root)
			var out strings.Builder
			if _, err := Pack(&out, []string{"."}, tc.o); err != nil {
				t.Fatal(err)
			}
			if got := unpackNames(t, out.String()); !slices.Equal(got, tc.want) {
				t.Errorf("packed %q, want %q", got, tc.want)
			}
		})
	}
}

// Many files, read in parallel, always pack in the same order; a path not
// there packs nothing, and nothing at all writes nothing.
func TestPackOrderAndNothing(t *testing.T) {
	root := t.TempDir()
	var want []string
	for i := range 3 * GatherParallel {
		name := filepath.Join("units", fmt.Sprintf("u%03d", i), "summary.md")
		writeAt(t, root, name, 10, time.Unix(1000, 0))
		want = append(want, filepath.ToSlash(name))
	}
	t.Chdir(root)
	for range 3 {
		var out strings.Builder
		if _, err := Pack(&out, []string{"units", "feed"}, PackOpts{}); err != nil {
			t.Fatal(err)
		}
		if got := unpackNames(t, out.String()); !slices.Equal(got, want) {
			t.Fatalf("packed %d names, out of order or missing", len(got))
		}
	}
	var out strings.Builder
	if n, err := Pack(&out, []string{"none"}, PackOpts{}); err != nil || n != 0 || out.Len() != 0 {
		t.Errorf("nothing to pack: %d, %v, %d bytes; want no output", n, err, out.Len())
	}
}

// A file gone between the walk and its read is skipped, not an error.
func TestPackSkipsAVanishedFile(t *testing.T) {
	root := t.TempDir()
	writeAt(t, root, "u/a.md", 1, time.Unix(1000, 0))
	writeAt(t, root, "u/b.md", 1, time.Unix(1000, 0))
	t.Chdir(root)
	files, err := packList([]string{"."}, PackOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("u/a.md"); err != nil {
		t.Fatal(err)
	}
	if err := packRead(files); err != nil {
		t.Fatalf("a vanished file failed the pack: %v", err)
	}
	var out strings.Builder
	if n, err := writePack(&out, files); err != nil || n != 1 {
		t.Fatalf("writePack = %d, %v", n, err)
	}
	if got := unpackNames(t, out.String()); !slices.Equal(got, []string{"./u/b.md"}) {
		t.Errorf("packed %q, want ./u/b.md alone", got)
	}
}
