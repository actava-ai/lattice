package lattice

import (
	"time"

	"github.com/actava-ai/lattice/internal/acphost"
	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/status"
)

// subagents updates a.Subagents: from the tool's
// session event log when the profile names one (Copilot's, which also
// sees a finished subagent woken again), else from the tool's own
// SubagentStart/SubagentStop hooks once they have reported one
// (Claude), else from an ACP agent's transcript (agy). An agent whose pane
// is gone or dead has nothing running.
func (f *Lattice) subagents(a *board.Agent, alive bool, now time.Time) {
	if !alive {
		a.Subagents = status.EndSubagents(a.Subagents, now)
		return
	}
	path := f.Profiles[a.Profile].SubagentLogPath(a.SessionID)
	if path == "" {
		if subs, ok := status.ReadHookSubs(f.Home, a.Name, now); ok {
			a.Subagents = subs
			return
		}
	}
	if path == "" && a.ACP() {
		// agy keeps no event log lattice reads; its host's transcript names
		// the subagents it starts.
		st, off := status.ReadACPSubagents(acphost.TranscriptPath(f.Home, a.Name), a.SubLogOffset, status.Subs{List: a.Subagents}, now)
		a.Subagents, a.SubLogOffset = st.List, off
		return
	}
	if path == "" {
		a.Subagents = status.PruneSubagents(a.Subagents, now)
		return
	}
	st, off := status.ReadSubagents(path, a.SubLogOffset, status.Subs{List: a.Subagents, Known: a.SubKnown}, now)
	a.Subagents, a.SubKnown, a.SubLogOffset = st.List, st.Known, off
}
