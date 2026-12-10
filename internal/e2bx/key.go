package e2bx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// KeyEnv is the variable an E2B API key is read from first.
const KeyEnv = "E2B_API_KEY"

// ErrNoKey is no key in KeyEnv or the key file.
var ErrNoKey = errors.New("no E2B key: set " + KeyEnv + " or run `lattice setup campaigns`")

// KeyPath is the file `lattice setup` keeps the key in, under the lattice
// home.
func KeyPath(home string) string { return filepath.Join(home, "e2b", "key") }

// Key is the E2B key and where it came from: KeyEnv when it is set, else
// the key file. lattice never prints the key, only its source.
func Key(home string) (key, source string, err error) {
	if k := strings.TrimSpace(os.Getenv(KeyEnv)); k != "" {
		return k, KeyEnv, nil
	}
	p := KeyPath(home)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", "", ErrNoKey
	}
	if err != nil {
		return "", "", fmt.Errorf("read the E2B key: %w", err)
	}
	k := strings.TrimSpace(string(b))
	if k == "" {
		return "", "", ErrNoKey
	}
	return k, p, nil
}

// SaveKey keeps key in the key file, readable by the user alone.
func SaveKey(home, key string) error {
	return writePrivate(KeyPath(home), []byte(strings.TrimSpace(key)+"\n"), "save the E2B key")
}

// writePrivate writes data to p whole, readable by the user alone: a
// temporary file made with O_EXCL at mode 0600, then renamed into place.
func writePrivate(p string, data []byte, what string) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	// A stale temporary file (an earlier save that died) is removed first:
	// written over, it would keep its own, maybe wider, mode.
	tmp := p + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s: %w", what, err)
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp) // best effort: the error says what failed
		return fmt.Errorf("%s: %w", what, err)
	}
	if err := os.Rename(tmp, p); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}
