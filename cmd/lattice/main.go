// Command lattice is the CLI and TUI for the agent lattice.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/legacy"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/sysx"
	"github.com/actava-ai/lattice/internal/whatsnew"
)

// daemonCmds are the subcommands that run as lattice's own long-lived
// processes; they drop any agent owner tag they were started with.
var daemonCmds = map[string]bool{"watch": true, "grid": true}

func main() {
	// The names from before the rename keep working: old variables
	// are read as the new ones, and the old home and config move on first use.
	legacy.CarryEnv()
	legacy.MoveHome()
	if legacy.OldCommand(os.Args[0]) && stderrIsTerminal() {
		fmt.Fprintln(os.Stderr, "lattice: this command is now called lattice; the old name keeps working for now")
	}
	logx.Init()
	lattice.Version = shortVersion(version, moduleVersion())
	whatsnew.Tag = versionTag(version, moduleVersion())
	if len(os.Args) > 1 && daemonCmds[os.Args[1]] {
		// lattice's own long-lived processes are never an agent's.
		os.Unsetenv(sysx.OwnerEnv)
	}
	if err := run(os.Args[1:]); err != nil {
		if code, ok := errors.AsType[exitCode](err); ok {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, "lattice:", err)
		os.Exit(1)
	}
}

// stderrIsTerminal reports whether a person reads stderr, so the old-name
// notice never lands in a hook's or an MCP client's log.
func stderrIsTerminal() bool {
	st, err := os.Stderr.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
