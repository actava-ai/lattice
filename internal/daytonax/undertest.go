package daytonax

import (
	"errors"
	"os"
	"testing" // Testing alone: a call must know it runs in a test binary
)

// LiveTestEnv is the variable a test sets to 1 to reach Daytona on purpose.
const LiveTestEnv = "LATTICE_TEST_DAYTONA"

// ErrUnderTest is a call's refusal in a test binary that would reach
// Daytona's own control plane: it would act under whatever key this
// machine has (DAYTONA_API_KEY, or the one setup saved). A test points
// URLEnv at a server of its own instead.
var ErrUnderTest = errors.New("daytona: not called from a test: it would use this machine's own Daytona key (point " + URLEnv + " at a test server, or set " + LiveTestEnv + "=1 for a test meant to reach Daytona)")

// underTest is ErrUnderTest for a client on DefaultURL in a test binary
// that has not opted in.
func (c *Client) underTest() error {
	if testing.Testing() && c.base == DefaultURL && os.Getenv(LiveTestEnv) != "1" {
		return ErrUnderTest
	}
	return nil
}
