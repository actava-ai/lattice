//go:build !unix

package pod

import "os"

// linkCount: lattice pod runs only in a Linux sandbox; elsewhere every
// file counts as having one link.
func linkCount(os.FileInfo) uint64 { return 1 }
