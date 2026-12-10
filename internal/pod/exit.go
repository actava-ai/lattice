package pod

import "time"

// exitWait bounds how long a dead pane may go without an exit status. tmux
// reads it within a tick of the pty closing; past this the agent is
// recorded as failed (exit -1) so the pod can still end.
const exitWait = 10 * time.Second

// waitExit reports whether to wait for a dead pane's exit status rather
// than finish the agent now. Finishing early would read the missing status
// as exit 0 and record a failed agent as done.
func waitExit(tr *tracked, pn PaneState, now time.Time) bool {
	if !pn.NoStatus {
		return false
	}
	if tr.deadAt.IsZero() {
		tr.deadAt = now
	}
	return now.Sub(tr.deadAt) < exitWait
}
