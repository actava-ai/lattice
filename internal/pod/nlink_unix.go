//go:build unix

package pod

import (
	"os"
	"syscall"
)

// linkCount is fi's number of hard links; 1 when the system does not say.
func linkCount(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return toU64(st.Nlink)
	}
	return 1
}

// toU64 widens a link count, whose type differs by system (uint16 on
// darwin, uint64 on linux).
func toU64[T uint16 | uint32 | uint64](v T) uint64 { return uint64(v) }
