package supervisor

import (
	"fmt"
	"strings"

	"github.com/actava-ai/lattice/internal/tmux"
)

// Grid names. Every `lattice grid` is a tmux session on
// lattice's server with its own console admiral, an external admiral:
// grid 1 is session GridSession with admiral GridAdmiral, grid N
// is GridSession-N with GridAdmiral-N. cmd/lattice opens the grids; the
// watcher reads which are up to hand them the main admiral's reports when
// main has no pane.
const (
	GridSession = "lattice-grid"
	GridAdmiral = "grid"
	// GridRole is the @role of both panes of a grid; GridPaneOption holds
	// which one a pane is, GridConsole for the user's Claude.
	GridRole       = "grid"
	GridPaneOption = "@lattice_grid_name"
	GridConsole    = "claude"
	// GridClaudeOption is set on a grid's Claude pane by the command that
	// runs in it: GridClaudeUp before Claude starts, GridClaudeGone once it
	// has exited and the user's shell takes the pane. A pane without it was
	// started by a lattice from before the option (amended).
	GridClaudeOption = "@lattice_grid_claude"
	GridClaudeUp     = "1"
	GridClaudeGone   = "0"
)

// GridAdmiralOf is the console admiral of the grid whose tmux session is
// session; false when session is not a grid's.
func GridAdmiralOf(session string) (string, bool) {
	if session == GridSession {
		return GridAdmiral, true
	}
	n, ok := strings.CutPrefix(session, GridSession+"-")
	if !ok || n == "" || ValidName(GridAdmiral+"-"+n) != nil {
		return "", false
	}
	return GridAdmiral + "-" + n, true
}

// GridSessionOf is the tmux session of the grid whose console admiral is
// name; false when name is not a grid's admiral.
func GridSessionOf(name string) (string, bool) {
	if name == GridAdmiral {
		return GridSession, true
	}
	n, ok := strings.CutPrefix(name, GridAdmiral+"-")
	if !ok || n == "" {
		return "", false
	}
	return GridSession + "-" + n, true
}

// GridConsolePane finds, among panes (one `list-panes -a`), the live pane
// that holds the Claude of the grid whose console admiral is name: the pane
// a report's wake line is typed into (amended). ErrNoPane when
// name is not a grid's admiral, its session is not up, or the pane is gone;
// any other error is tmux not answering, which says nothing about the pane.
func GridConsolePane(t *tmux.Client, panes []tmux.PaneInfo, name string) (string, error) {
	session, ok := GridSessionOf(name)
	if !ok {
		return "", ErrNoPane
	}
	for _, p := range panes {
		if p.Session != session || p.Role != GridRole || p.Dead {
			continue
		}
		which, err := t.Run("show-options", "-pqv", "-t", p.ID, GridPaneOption)
		if err != nil {
			return "", fmt.Errorf("grid %s: which pane is %s: %w", name, p.ID, err)
		}
		if strings.TrimSpace(which) == GridConsole {
			return p.ID, nil
		}
	}
	return "", ErrNoPane
}
