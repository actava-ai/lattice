//go:build !unix

package pod

// lockFile: lattice pod runs only in a Linux sandbox; elsewhere there is
// nothing to take turns with.
func lockFile(string) (func(), error) { return func() {}, nil }
