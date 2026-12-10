package e2bx

import (
	"errors"
	"net/url"
	"os"
	"strings"
	"testing" // Testing alone: a call must know it runs in a test binary
)

// LiveTestEnv is the variable a test sets to 1 to reach E2B on purpose.
const LiveTestEnv = "LATTICE_TEST_E2B"

// ErrUnderTest is a call's refusal in a test binary that would reach E2B
// itself, its control plane or a sandbox under e2b.app: it would act under
// whatever key this machine has (E2B_API_KEY, or the one setup saved). A
// test points URLEnv and SandboxURLEnv at a server of its own instead.
var ErrUnderTest = errors.New("e2b: not called from a test: it would use this machine's own E2B key (point " + URLEnv + " and " + SandboxURLEnv + " at a test server, or set " + LiveTestEnv + "=1 for a test meant to reach E2B)")

// underTest is ErrUnderTest for a call to E2B's own hosts in a test binary
// that has not opted in.
func underTest(raw string) error {
	if !testing.Testing() || os.Getenv(LiveTestEnv) == "1" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ErrUnderTest // not readable: refused rather than guessed at
	}
	h := u.Hostname()
	if h == "e2b.app" || strings.HasSuffix(h, ".e2b.app") || h == "e2b.dev" || strings.HasSuffix(h, ".e2b.dev") {
		return ErrUnderTest
	}
	return nil
}
