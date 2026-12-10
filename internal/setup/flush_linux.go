package setup

import "golang.org/x/sys/unix"

// flushInput drops the terminal's unread input (tcflush TCIFLUSH); best
// effort.
func flushInput(fd int) { _ = unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH) }
