package board

import "time"

// StopReason is what lattice's Stop hook tells an agent that tries to stop
// while it owes a report.
const StopReason = "Call lattice_report (done, blocked or question) before stopping."

// OwesReport reports whether the agent holds a task and has not ended it:
// lattice handed it work (PromptAt) or a task card, it is not the user's,
// and it has no done, blocked or question report since PromptAt.
// It is the no-report test without the idle timer, for the moment the
// tool says the turn ends.
func (a *Agent) OwesReport(now time.Time) bool {
	if a == nil || (a.PromptAt.IsZero() && a.Card == nil) || a.WithUser(now) {
		return false
	}
	r := a.Report
	return r == nil || r.At.Before(a.PromptAt) || r.State == "progress"
}

// BlockStop decides a Stop/agentStop hook: block when the agent owes a
// report, the tool says this stop is not already a blocked one's retry
// (hookActive, Claude's stop_hook_active), and lattice has not blocked a stop
// since the agent's last prompt (blockedAt, lattice's own marker, which also
// covers a tool that never sets hookActive). So at most one block per
// prompt, never two in a turn.
func (a *Agent) BlockStop(now time.Time, hookActive bool, blockedAt time.Time) bool {
	if hookActive || !a.OwesReport(now) {
		return false
	}
	return blockedAt.IsZero() || blockedAt.Before(a.PromptAt)
}
