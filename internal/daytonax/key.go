package daytonax

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// KeyEnv is the variable a Daytona v2 key is read from first.
const KeyEnv = "DAYTONA_API_KEY"

// ErrNoKey is no key in KeyEnv or the key file.
var ErrNoKey = errors.New("no Daytona key: set " + KeyEnv + " or run `lattice setup campaigns`")

// KeyPath is the file `lattice setup` keeps the key in, under the lattice
// home.
func KeyPath(home string) string { return filepath.Join(home, "daytona", "key") }

// Key is the Daytona key and where it came from: KeyEnv when it is set,
// else the key file. lattice never prints the key, only its source.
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
		return "", "", fmt.Errorf("read the Daytona key: %w", err)
	}
	k := strings.TrimSpace(string(b))
	if k == "" {
		return "", "", ErrNoKey
	}
	return k, p, nil
}

// SaveKey keeps key in the key file, readable by the user alone.
func SaveKey(home, key string) error {
	p := KeyPath(home)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("save the Daytona key: %w", err)
	}
	// A stale temporary file (an earlier save that died) is removed first:
	// written over, it would keep its own, maybe wider, mode.
	tmp := p + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("save the Daytona key: %w", err)
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("save the Daytona key: %w", err)
	}
	_, err = f.WriteString(strings.TrimSpace(key) + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp) // best effort: the error says what failed
		return fmt.Errorf("save the Daytona key: %w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		return fmt.Errorf("save the Daytona key: %w", err)
	}
	return nil
}
