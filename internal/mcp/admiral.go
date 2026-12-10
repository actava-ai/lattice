package mcp

import (
	"fmt"
	"strings"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/tools"
)

// admiralHeader is the first line of lattice_status and lattice_brief:
// `admiral: claude-personal · session 3f2a91c · gen 3`.
func (s *Server) admiralHeader() string {
	if s.External {
		return "admiral " + s.Me() + ": external MCP client, no pane"
	}
	cur := supervisor.CurrentOf(s.F.Home, s.F.T, lattice.Session+":main", s.Me())
	line := admiralLine(cur)
	if s.Admiral != "" || len(supervisor.Admirals(s.F.Home)) > 0 { // several admirals: say which one you are
		line = strings.Replace(line, "admiral:", "admiral "+s.Me()+":", 1)
	}
	return line
}

func admiralLine(cur supervisor.Session) string {
	prof := cur.Profile
	if prof == "" {
		prof = "?"
	}
	parts := []string{"admiral: " + prof}
	if id := cur.SessionID; id != "" {
		if len(id) > 7 {
			id = id[:7]
		}
		parts = append(parts, "session "+id)
	}
	if cur.Generation > 0 {
		parts = append(parts, fmt.Sprintf("gen %d", cur.Generation))
	}
	return strings.Join(parts, " · ")
}

// admiralProfile checks the name, writes summary as the handoff and
// schedules the swap; it returns at once because the swap replaces the pane
// this server runs in.
func (s *Server) admiralProfile(name, summary string) (string, error) {
	if s.External {
		return "", errExternalReplace
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("profile is required")
	}
	if _, ok := s.F.Profiles[name]; !ok {
		return "", fmt.Errorf("no profile %q; have: %s", name, strings.Join(tools.Names(s.F.Profiles), ", "))
	}
	if strings.TrimSpace(summary) != "" {
		if err := supervisor.WriteHandoffOf(s.F.Home, s.Me(), summary); err != nil {
			return "", err
		}
	}
	if err := s.SwapProfile(name); err != nil {
		return "", fmt.Errorf("could not schedule the swap: %w", err)
	}
	return fmt.Sprintf("switching admiral to %s in a few seconds. Stop here.", name), nil
}
