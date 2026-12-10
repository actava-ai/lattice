//go:build !unix

package pod

import (
	"errors"
	"os/exec"
)

// AsUser: pool sandboxes are Linux; lattice pod does not run elsewhere.
func AsUser(string) (func(*exec.Cmd), func(string) error, string, error) {
	return nil, nil, "", errors.New("lattice pod runs only inside a Linux pool sandbox")
}
