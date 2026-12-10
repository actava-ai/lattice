package prefs

import (
	"fmt"
	"strings"

	"github.com/actava-ai/lattice/internal/conf"
)

// Agent mail policies for [defaults] agent_mail.
const (
	// MailTeam: same team, or the same repo when neither agent has a team,
	// message freely; other pairs ask. The default.
	MailTeam = "team"
	// MailOpen: every agent may message every other.
	MailOpen = "open"
	// MailAsk: every pair asks first (the older behaviour).
	MailAsk = "ask"
)

func parseAgentMail(sec map[string]conf.Value) (string, error) {
	v := strings.TrimSpace(conf.Str(sec, "agent_mail"))
	switch v {
	case "":
		return "", nil
	case MailTeam, MailOpen, MailAsk:
		return v, nil
	}
	return "", fmt.Errorf("agent_mail %q: want %q, %q or %q", v, MailTeam, MailOpen, MailAsk)
}

// AgentMail is [defaults] agent_mail: who may message whom without asking.
// Lattice-wide; default MailTeam.
func (p *Prefs) AgentMail() string {
	if p == nil || p.agentMail == "" {
		return MailTeam
	}
	return p.agentMail
}
