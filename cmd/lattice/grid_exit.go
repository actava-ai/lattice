package main

// Leaving a grid. Each `lattice grid` opens a new grid,
// so a grid whose terminal closed would otherwise stay up with its Claude
// running and pile up. Closing the terminal closes the grid (tmux's
// destroy-unattached, set on the grid's session when a client attaches;
// a client-detached hook was tried and rejected: when a grid was closed,
// its hook ran in another grid's context and closed that one too); Alt-d (or
// tmux's prefix d) detaches and keeps it for `lattice grid -r`; Alt-q asks,
// in a menu, before it closes the grid, and so does the dashboard's q.
// The status line has the same two as buttons. Campaigns are
// not touched: their runners have sessions of their own and keep going on
// Modal.

import (
	"context"
	"strings"

	"github.com/actava-ai/lattice/internal/theme"
	"github.com/actava-ai/lattice/internal/tmux"
)

// gridNameSessOpt is the grid's name on its session, for the menu.
const gridNameSessOpt = "@lattice_grid"

// The commands, as tmux command strings.
const (
	// gridKeepCmd keeps the grid when a client leaves it: with
	// destroy-unattached off it outlives its client.
	gridKeepCmd   = "set-option destroy-unattached off"
	gridDetachCmd = gridKeepCmd + " ; detach-client"
	// gridAttachedCmd, on every attach, makes the grid close when its
	// last client goes: the terminal closing included.
	gridAttachedCmd = "set-option destroy-unattached on"
	// gridQuitMenu asks before it closes the grid. Each item is a verb,
	// padded so what it does lines up, and tmux shows its key at the right.
	gridQuitMenu = `display-menu -T "#[align=centre] Close lattice grid #{` + gridNameSessOpt + `}? " -x C -y C ` +
		`"Close   Claude and the dashboard end" y kill-session ` +
		`"-Campaigns keep running in the cloud" "" "" "" ` +
		`"Detach  lattice grid -r reopens it" d "` + gridDetachCmd + `" ` +
		`"Cancel" n ""`
)

// gridStatusRight is the status line's buttons, named as every key hint
// is: the key, then what it does.
func gridStatusRight() string {
	return "#[range=user|detach]" + tmuxKeyHint("Alt-d", "detach") + "#[norange]" + tmuxHintSep() +
		"#[range=user|quit]" + tmuxKeyHint("Alt-q", "quit") + "#[norange] "
}

// gridMenuStyle draws tmux's menus (the quit menu) in the theme: square
// single lines, the panel's colours, the selected row in the accent.
// A tmux without these options keeps its own style.
func gridMenuStyle() [][]string {
	return [][]string{
		{"set-option", "-g", "menu-style", "fg=" + theme.Text + ",bg=" + theme.Mantle},
		{"set-option", "-g", "menu-selected-style", "fg=" + theme.Crust + ",bg=" + theme.Select},
		{"set-option", "-g", "menu-border-style", "fg=" + theme.Overlay1 + ",bg=" + theme.Mantle},
		{"set-option", "-g", "menu-border-lines", "single"},
	}
}

// gridExitBinds are the grid key table's keys for leaving. Alt-q and Alt-d are
// bound twice: as Meta keys (a terminal that sends Option as Meta) and as
// the characters macOS types for them otherwise (œ, ∂), so they work in
// iTerm2 and Terminal with their default settings.
var gridExitBinds = [][]string{
	{"M-q", gridQuitMenu},
	{"œ", gridQuitMenu},
	{"M-d", gridDetachCmd},
	{"∂", gridDetachCmd},
	{"MouseDown1Status", "if-shell -F \"#{==:#{mouse_status_range},quit}\" { " + gridQuitMenu + " } { if-shell -F \"#{==:#{mouse_status_range},detach}\" { " + gridDetachCmd + " } { switch-client -t = } }"},
}

// gridExit gives the grid's session its way out: the keys, the buttons,
// and the hooks that close it with its terminal.
func gridExit(t *tmux.Client, g gridInst) {
	s := g.session()
	t.Run("set-option", "-t", s, gridNameSessOpt, g.name)
	// Not on the session itself: tmux would close a grid that nobody has
	// attached to yet (lattice grid --no-attach). Each attach sets it.
	t.Run("set-hook", "-t", s, "client-attached", gridAttachedCmd)
	t.Run("set-option", "-t", s, "status-right", gridStatusRight())
	t.Run("set-option", "-t", s, "status-right-length", "40")
	for _, b := range gridExitBinds {
		t.Run("bind-key", "-T", gridKeyTable, b[0], b[1])
	}
	// prefix d is global: in a grid it keeps the grid, elsewhere it detaches.
	t.Run("bind-key", "-T", "prefix", "d", "if-shell", "-F", "#{m:"+gridSession+"*,#{session_name}}", gridDetachCmd, "detach-client")
}

// gridKeepThen is tmux's argv to keep the grid, then run cmd: a client
// leaving it some other way than detaching (attaching to a local agent).
func gridKeepThen(cmd ...string) []string {
	return append(append(strings.Fields(gridKeepCmd), ";"), cmd...)
}

// gridQuitArgs opens the quit menu from a command line, as Alt-q does: tmux
// parses gridQuitMenu (if-shell -F runs a command string), so the menu is
// written once. Run from the dashboard's pane, tmux shows it on the
// grid's client.
func gridQuitArgs() []string { return []string{"if-shell", "-F", "1", gridQuitMenu} }

// gridQuit is the dashboard's q in a grid: the grid's menu, with
// the dashboard running behind it.
func gridQuit(t *tmux.Client) func(context.Context) error {
	// tmux.Client.Run has no ctx: the call is bounded by its timeout, and
	// tmux returns as soon as the menu is up.
	return func(context.Context) error {
		_, err := t.Run(gridQuitArgs()...)
		return err
	}
}
