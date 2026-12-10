package pod

import (
	"context"
	"strings"
)

// TmuxGone is the note of an agent that ended because the pod's own tmux
// server did: killed inside the sandbox, it takes every agent
// with it, and before this the pod waited on them for ever.
const TmuxGone = "pod tmux server gone"

// sessionGone is the note of an agent whose own tmux session went while
// the server stayed: seen missing on two steps in a row, since a server
// that is exiting lists no sessions for a moment before it stops
// answering, and that agent's note is TmuxGone.
const sessionGone = "its tmux session is gone"

// serverGone says whether err is tmux finding no server on the pod's
// socket: none there, or one that no longer answers.
func serverGone(err error) bool {
	s := err.Error()
	return strings.Contains(s, "no server running") || strings.Contains(s, "error connecting to")
}

// restartTmux ends the agents the gone server ran as failed, with
// TmuxGone, and starts a new server, so the pod takes later assignments
// rather than being replaced. Agents still waiting for memory had not
// started, and start on the new server. A failed start is tried again on
// the next tick.
func (p *Pod) restartTmux(ctx context.Context) {
	now := p.Now()
	failed := 0
	for _, tr := range p.agents {
		if tr.st.Finished() || tr.queued {
			continue
		}
		p.finish(ctx, tr, -1, TmuxGone, now)
		failed++
	}
	if err := p.Tmux.Boot(ctx); err != nil {
		p.Log.Error("restart tmux", "failed", failed, "err", err)
		return
	}
	p.Log.Warn("tmux server gone: restarted it", "failed", failed)
}
