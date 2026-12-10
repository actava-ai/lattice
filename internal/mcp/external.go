package mcp

import (
	"errors"
	"fmt"
	"time"
)

// External admiral: an MCP client outside tmux, such as Claude
// Desktop, serving as a registered admiral with no pane. Nothing types into
// its chat, lattice cannot reset or swap it, and the client's tool-call
// timeout is shorter than a tmux admiral's.

// ExternalPointer is an external admiral's MCP server instructions: the
// full rules are about 17 KB, more than a desktop client is known to keep,
// so it gets a pointer to lattice_instructions and what differs for it.
const ExternalPointer = `You are a lattice admiral driven from an MCP client outside tmux. ` +
	`At the start of each chat, call lattice_instructions once and follow the admiral rules it returns. ` +
	`What differs for you: nothing types into this chat, so your agents' reports wait in your mailbox; ` +
	`read them with lattice_reports, or block with lattice_wait (at most 50 s per call here, call it again to keep waiting). ` +
	`lattice_handoff and lattice_admiral_profile are refused: to start fresh, the user opens a new chat. ` +
	`Spawning needs lattice on the user's machine; lattice grid there shows the agents.`

// WaitExternal caps lattice_wait for an external admiral: Claude Desktop ends
// a tool call after about 60 s and progress does not extend it.
const WaitExternal = 50 * time.Second

// errExternalReplace refuses lattice_handoff and lattice_admiral_profile: they
// replace a tmux pane, and an external admiral has none.
var errExternalReplace = errors.New("this admiral is external (an MCP client outside tmux): lattice cannot replace it or swap its profile. Save what matters with lattice_note; the user starts a new chat to begin fresh")

// connectClient is lattice_admiral_add client=claude-desktop: `lattice connect
// claude-desktop --name NAME`, which registers the external admiral and
// writes the client's config.
func (s *Server) connectClient(a args) (string, error) {
	if a.Client != "claude-desktop" {
		return "", fmt.Errorf("client must be claude-desktop")
	}
	if !a.Confirmed {
		return "", fmt.Errorf("not confirmed: this writes Claude Desktop's config; ask the user, then call again with confirmed=true")
	}
	return cliResult(s.runLattice("", "connect", "claude-desktop", "--name", a.Name))
}
