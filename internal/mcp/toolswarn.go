package mcp

import "github.com/actava-ai/lattice/internal/tools"

// toolsWarning tells the admiral that ~/.lattice/tools.toml does not parse:
// lattice keeps running on the built-in profiles, so nothing else would show it.
func (s *Server) toolsWarning() string {
	if s.F == nil {
		return ""
	}
	if err := tools.Broken(s.F.Home); err != nil {
		return "\n\n[" + err.Error() + ": its profiles are skipped and lattice runs on the built-in ones until it is fixed; lattice doctor shows it]"
	}
	return ""
}
