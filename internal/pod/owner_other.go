//go:build !unix

package pod

import "errors"

// Owner is the user files made for agents are handed to.
type Owner struct{ UID, GID int }

// AgentOwner: pool sandboxes are Linux; lattice pod does not run elsewhere.
func AgentOwner(string) (*Owner, error) {
	return nil, errors.New("lattice pod runs only inside a Linux pool sandbox")
}
