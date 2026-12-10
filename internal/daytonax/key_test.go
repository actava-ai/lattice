package daytonax

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestKey(t *testing.T) {
	for _, tc := range []struct {
		name, env, file string
		key, source     string // source "file": the key file
		err             error
	}{
		{"nothing", "", "", "", "", ErrNoKey},
		{"the variable wins", "dtn_env", "dtn_file\n", "dtn_env", KeyEnv, nil},
		{"the file, trimmed", "", "  dtn_file\n", "dtn_file", "file", nil},
		{"an empty file is none", "", "\n", "", "", ErrNoKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv(KeyEnv, tc.env)
			if tc.file != "" {
				_ = os.MkdirAll(filepath.Dir(KeyPath(home)), 0o700)
				if err := os.WriteFile(KeyPath(home), []byte(tc.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			key, src, err := Key(home)
			if tc.source == "file" {
				tc.source = KeyPath(home)
			}
			if !errors.Is(err, tc.err) || key != tc.key || src != tc.source {
				t.Errorf("Key = %q, %q, %v; want %q, %q, %v", key, src, err, tc.key, tc.source, tc.err)
			}
		})
	}
}

// SaveKey writes the file readable by the user alone, in a private folder,
// even over a stale temporary file another save left readable by all.
func TestSaveKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv(KeyEnv, "")
	if err := os.MkdirAll(filepath.Dir(KeyPath(home)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(KeyPath(home)+".tmp", []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey(home, " dtn_saved \n"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(KeyPath(home))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v, err %v; want 0600", fi.Mode().Perm(), err)
	}
	if di, _ := os.Stat(filepath.Dir(KeyPath(home))); di.Mode().Perm() != 0o700 {
		t.Errorf("key folder mode %v, want 0700", di.Mode().Perm())
	}
	if key, _, _ := Key(home); key != "dtn_saved" {
		t.Errorf("read back %q", key)
	}
}
