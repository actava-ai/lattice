package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/playbook"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/testenv"
)

// errPoolOpened is what a pool command gets, in tests, once its arguments
// passed every check made before the pool is opened.
var errPoolOpened = errors.New("test: would open pool")

// TestMain keeps spawns hermetic: the playbook's repo-layer walk stops at the
// temp root, so no test reads the user's ~/.lattice/worker.md.
func TestMain(m *testing.M) {
	// No test opens a pool on Modal: a name with no [pools] section still
	// opens one there, with the defaults and the user's own Modal sign-in.
	openPool = func(_ context.Context, name string) (*poolctl.Ctl, error) {
		return nil, fmt.Errorf("%w %s", errPoolOpened, name)
	}
	playbook.Ceiling = os.TempDir()
	lattice.WakeSettle = 0 // wakes typed at once in tests
	os.Exit(testenv.Main(m))
}
