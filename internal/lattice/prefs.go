package lattice

import (
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/prefs"
)

// Live settings. max_working and the [memory]
// guard are read from config.toml on every use, the way agent_mail is,
// so the user can retune a running lattice -- the overview, the
// admiral's MCP server, an agent -- without restarting anything. A file
// that no longer parses keeps the values loaded at start.
func (f *Lattice) livePrefs() *prefs.Prefs {
	p, err := prefs.Load()
	if err != nil {
		logx.For("lattice").Debug("config.toml; keeping the settings loaded at start", "err", err)
		return f.Prefs
	}
	return p
}

// MaxWorking is the current max_working: how many agents may work at once
// before a spawn queues, 0 = no cap.
func (f *Lattice) MaxWorking() int { return f.livePrefs().MaxWorking() }

// MemPrefs is the current [memory] section: the RAM guard settings.
func (f *Lattice) MemPrefs() prefs.Memory { return f.livePrefs().Memory() }

// FallbackProfile is the spawn default when [defaults] profile is unset:
// a Copilot-driven profile, whatever tool the admiral itself runs.
const FallbackProfile = "claude-copilot"

// DefaultProfile is what a spawn tool uses when the call names no profile:
// [defaults] profile, else FallbackProfile if it is defined ("" = neither).
func (f *Lattice) DefaultProfile() string {
	if p := f.livePrefs().DefaultProfile(); p != "" {
		return p
	}
	if _, ok := f.Profiles[FallbackProfile]; ok {
		return FallbackProfile
	}
	return ""
}
