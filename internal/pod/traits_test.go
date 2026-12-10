package pod

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

var bucket = pool.VolumeTraits{} // a volume that refuses rename, append and chmod

// blockTmp makes path's temporary name a folder, so a write through it
// fails: only a write straight to path succeeds.
func blockTmp(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
}

// writeJSON without rename writes the final name directly; with rename it
// goes through the temporary file.
func TestWriteJSONByRename(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rename  bool
		wantErr bool
	}{{"rename", true, true}, {"no rename", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "d", "rec.json")
			blockTmp(t, path)
			err := writeJSON(path, map[string]int{"a": 1}, tc.rename)
			if (err != nil) != tc.wantErr {
				t.Fatalf("writeJSON: %v, want an error: %v", err, tc.wantErr)
			}
			if b, _ := os.ReadFile(path); !tc.wantErr && string(b) != "{\"a\":1}\n" {
				t.Errorf("file holds %q", b)
			}
		})
	}
}

// A rename the volume refuses (EIO on a bucket, for a command run by hand
// without LATTICE_POOL_VOLUME) falls back to writing the final name whole.
func TestWriteJSONRenameRefused(t *testing.T) {
	old := renameFile
	t.Cleanup(func() { renameFile = old })
	renameFile = func(string, string) error { return syscall.EIO }
	path := filepath.Join(t.TempDir(), "d", "rec.json")
	if err := writeJSON(path, map[string]int{"a": 1}, true); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{\"a\":1}\n" {
		t.Errorf("file holds %q", b)
	}
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Error("the temporary file is left behind")
	}
}

// Mail and findings on a volume without modes are not opened up with
// chmod (which on Modal makes their folders writable by every agent).
func TestSendAndDiscoverByTraits(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		env  string
		open bool
	}{{"modal", "", true}, {"bucket", bucket.Env(), false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(pool.VolumeEnv, tc.env)
			root := t.TempDir()
			mail, err := Send(root, "a", "b", "hi", now)
			if err != nil {
				t.Fatal(err)
			}
			feed, err := Discover(root, pool.Discovery{At: now, Agent: "a", Campaign: "c", Headline: "h"})
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{mail, feed} {
				if _, err := os.Stat(f); err != nil {
					t.Errorf("%s not written: %v", f, err)
				}
				if _, err := os.Stat(f + ".tmp"); err == nil {
					t.Errorf("%s.tmp left behind", f)
				}
				fi, err := os.Stat(filepath.Dir(f))
				if err != nil {
					t.Fatal(err)
				}
				if (fi.Mode().Perm() == 0o777) != tc.open {
					t.Errorf("%s: mode %v, want opened by chmod: %v", filepath.Dir(f), fi.Mode(), tc.open)
				}
			}
		})
	}
}

// The pod opens the volume's folders to agents with chmod 1777 only where
// the volume has modes, and never chowns a path on a volume without them.
func TestVolumeDirsByTraits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		vol    *pool.VolumeTraits
		opened bool
	}{{"no traits: modal", nil, true}, {"bucket", &bucket, false}} {
		t.Run(tc.name, func(t *testing.T) {
			var chowned []string
			root := t.TempDir()
			p := &Pod{Spec: pool.Spec{Volume: tc.vol}, Root: root, Local: t.TempDir(),
				Chown: func(path string) error { chowned = append(chowned, path); return nil }}
			if err := p.volumeDirs(); err != nil {
				t.Fatal(err)
			}
			for _, d := range []string{"mail", "runs", "feed"} {
				fi, err := os.Stat(filepath.Join(root, d))
				if err != nil {
					t.Fatal(err)
				}
				if (fi.Mode().Perm() == 0o777) != tc.opened {
					t.Errorf("%s: mode %v, want opened by chmod: %v", d, fi.Mode(), tc.opened)
				}
			}
			if err := p.mkdirOwned(filepath.Join(root, "runs", "c", "units", "u")); err != nil {
				t.Fatal(err)
			}
			if err := p.own(filepath.Join(p.Local, "spend")); err != nil {
				t.Fatal(err)
			}
			want := 1 // the local folder always
			if tc.opened {
				want = 2
			}
			if len(chowned) != want {
				t.Errorf("chowned %v, want %d paths", chowned, want)
			}
		})
	}
}
