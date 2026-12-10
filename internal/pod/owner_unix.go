//go:build unix

package pod

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
)

// Owner is the user files made for agents are handed to.
type Owner struct{ UID, GID int }

// AgentOwner is the agent user's ids when this process is root, the only
// case in which files must be handed over; nil otherwise.
func AgentOwner(name string) (*Owner, error) {
	if os.Geteuid() != 0 {
		return nil, nil //nolint:nilnil // not root: agents run as this user, nothing to hand over
	}
	u, err := user.Lookup(name)
	if err != nil {
		return nil, fmt.Errorf("pod: agent user %q: %w", name, err)
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return nil, fmt.Errorf("pod: agent user %q has a non-numeric uid or gid", name)
	}
	return &Owner{uid, gid}, nil
}
