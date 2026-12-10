package mcp

import (
	"os"
	"testing"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/playbook"
	"github.com/actava-ai/lattice/internal/testenv"
)

// TestMain keeps spawns hermetic: the playbook's repo-layer walk stops at the
// temp root, so no test reads the user's ~/.lattice/worker.md.
func TestMain(m *testing.M) {
	playbook.Ceiling = os.TempDir()
	lattice.WakeSettle = 0 // wakes typed at once in tests
	os.Exit(testenv.Main(m))
}
