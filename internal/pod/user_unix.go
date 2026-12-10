//go:build unix

package pod

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
)

// AsUser returns hooks that run commands as, and hand paths to, the named
// user. Not root: both are nil, so tests and a non-root pod run as
// themselves.
func AsUser(name string) (as func(*exec.Cmd), chown func(string) error, home string, err error) {
	if os.Geteuid() != 0 {
		h, _ := os.UserHomeDir() // a missing HOME leaves the agent's HOME unset
		return nil, nil, h, nil
	}
	u, err := user.Lookup(name)
	if err != nil {
		return nil, nil, "", fmt.Errorf("pod: agent user %q: %w", name, err)
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return nil, nil, "", fmt.Errorf("pod: agent user %q has a non-numeric uid or gid", name)
	}
	as = func(c *exec.Cmd) {
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
		c.Env = append(os.Environ(), "HOME="+u.HomeDir, "USER="+name, "LOGNAME="+name)
	}
	chown = func(path string) error { return os.Chown(path, uid, gid) }
	return as, chown, u.HomeDir, nil
}
