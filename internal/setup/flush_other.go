//go:build !darwin && !linux

package setup

// flushInput is a no-op where lattice has no tcflush: only the keys read
// ahead into Term are dropped.
func flushInput(int) {}
