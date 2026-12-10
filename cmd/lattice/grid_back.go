package main

// The way back from an agent to the grid. The dashboard's `a`
// switches this terminal to a local agent's own session; that session's
// key table is tmux's root table, where the grid's keys are not. So `a`
// notes the grid on the agent's session (gridReturnOpt), the root
// table's Alt-g reads it and switches back, and the status line names the
// key while the note is there. Alt-g, not Alt-d or Alt-q: those detach and
// close in the grid, and Alt-d is delete-word in the ACP editor.

import (
	"github.com/actava-ai/lattice/internal/theme"
)

// gridReturnOpt, on an agent's session, is the grid session to go back to.
const gridReturnOpt = "@lattice_return"

// gridBackKeys are the keys back: Alt-g as a Meta key, and © for the
// character macOS types for Option-g in a terminal that does not send Meta.
// Each passes its key on to the pane when there is no grid to go back to.
var gridBackKeys = [][2]string{
	{"M-g", "send-keys M-g"},
	{"©", "send-keys -l ©"},
}

// gridBackCmd goes back to the grid the session notes, or runs orElse. The
// note's value is read by run-shell -C, which expands formats (a -t target
// does not); it unsets the note, switches the client, and turns the grid's
// destroy-unattached back on, as an attach would (switch-client does not
// fire client-attached).
func gridBackCmd(orElse string) string {
	// set-option's target is a pane's: an exact session name needs its colon.
	back := "set-option -u -t '=#{session_name}:' " + gridReturnOpt +
		" ; switch-client -t '=#{" + gridReturnOpt + "}'" +
		" ; set-option -t '=#{" + gridReturnOpt + "}:' destroy-unattached on"
	return `if-shell -F "#{` + gridReturnOpt + `}" { run-shell -C "` + back + `" } { ` + orElse + ` }`
}

// gridBackCommands are the root table's keys back and the status line that
// names them on an agent's session left from a grid.
func gridBackCommands() [][]string {
	cmds := [][]string{
		{"set-option", "-g", "status-right", "#{?" + gridReturnOpt + "," + tmuxKeyHint("Alt-g", "back to the grid") + " ,}"},
	}
	for _, k := range gridBackKeys {
		cmds = append(cmds, []string{"bind-key", "-n", k[0], gridBackCmd(k[1])})
	}
	return append(cmds, []string{"set-hook", "-g", gridForgetHook, gridForgetCmd})
}

// gridForgetHook and gridForgetCmd drop the note on every session that
// names a grid when that grid closes (Alt-q's Close, or its terminal
// closing), so neither the status line nor Alt-g points at a grid that is
// gone. A fixed index, so the hook is lattice's alone and running it again
// changes nothing.
const (
	gridForgetHook = "session-closed[42]"
	gridForgetCmd  = `run-shell -C "#{S:#{?#{==:#{` + gridReturnOpt + `},#{hook_session_name}},` +
		`set-option -u -t '=#{session_name}:' ` + gridReturnOpt + ` ;,}}"`
)

// gridNoteReturn is tmux's argv that notes, on the session of pane, the
// session the command runs from (the grid, when the dashboard runs it).
func gridNoteReturn(pane string) []string {
	return []string{"run-shell", "-C", "set-option -t " + pane + " " + gridReturnOpt + " '#{session_name}'"}
}

// tmuxKeyHint is one key and what it does, styled for a tmux status line
// as the panes' hints are: the key in Subtext0, the action dim.
func tmuxKeyHint(key, action string) string {
	return "#[fg=" + theme.Subtext0 + "]" + key + "#[fg=" + theme.Overlay1 + "] " + action + "#[default]"
}

// tmuxHintSep joins key hints on a tmux status line, faint.
func tmuxHintSep() string { return "#[fg=" + theme.Overlay0 + "] · #[default]" }
