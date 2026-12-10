package pod

// Size and mtime miss a rewrite of the same size within the clock's
// granularity, so the relay applies git's racy rule: a file recorded
// within racyWindow of its mtime is not trusted by its size and mtime
// alone. Its record keeps a sha256 of what it held, and the next look
// compares contents; once a look finds it unchanged with its mtime well in
// the past, the hash is dropped and size and mtime suffice again.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"time"
)

// racyWindow is how close to its mtime a record must be to be unverified:
// a coarse filesystem clock ticks in up to 2 s.
const racyWindow = 2 * time.Second

// racy says whether a file with mtime mod, recorded at at, is unverified.
func racy(mod, at time.Time) bool { return at.Sub(mod) < racyWindow }

// newHash is the hash the relay keeps; hashSum renders it.
func newHash() hash.Hash { return sha256.New() }

func hashSum(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }

// hashFile is rel's content hash under root, opened without following a
// symlink out of it.
func hashFile(root *os.Root, rel string) (string, error) {
	f, err := root.Open(rel)
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", rel, err)
	}
	defer f.Close()
	h := newHash()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %s: %w", rel, err)
	}
	return hashSum(h), nil
}
