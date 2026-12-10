package e2bx

import (
	"errors"
	"os"
	"testing"
)

// The variable comes first, then the file setup writes; the file is the
// user's alone, and a save over an old one keeps that.
func TestKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv(KeyEnv, "")
	if _, _, err := Key(home); !errors.Is(err, ErrNoKey) {
		t.Fatalf("no key: %v", err)
	}
	if err := SaveKey(home, " e2b_file \n"); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey(home, "e2b_file2"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(KeyPath(home))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file %v %v", fi, err)
	}
	if k, src, err := Key(home); err != nil || k != "e2b_file2" || src != KeyPath(home) {
		t.Errorf("from the file: %q %q %v", k, src, err)
	}
	t.Setenv(KeyEnv, "e2b_env")
	if k, src, err := Key(home); err != nil || k != "e2b_env" || src != KeyEnv {
		t.Errorf("from the variable: %q %q %v", k, src, err)
	}
}
