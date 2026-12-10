package mcp

import "strings"

// CLIParity maps every `lattice` command (and `lattice admiral` subcommand) to
// the admiral MCP tool that does the same, or to why there is none:
// "user: …" for the user's own terminal or keys, "agent: …" for what an
// agent runs in its own worktree, "infra: …" for what lattice itself runs,
// and "integration: lattice_<name> …" for a command of an integration whose
// admiral verbs are grouped under that one tool's `action` argument.
// A test fails when a command in the usage text has no entry here, or a tool
// named here is missing, so a new command can't skip the admiral.
var CLIParity = map[string]string{
	"grid":            "user: a screen for the user, whose Claude there has lattice_pool; an admiral reads campaigns with lattice_pool",
	"spawn":           "lattice_spawn",
	"adopt":           "lattice_adopt",
	"sessions":        "lattice_sessions",
	"ls":              "lattice_status",
	"info":            "lattice_info",
	"spend":           "lattice_status",
	"stats":           "user: counts lattice's own interventions for tuning its policy; the admiral needs no tool",
	"send":            "lattice_send",
	"peek":            "lattice_peek",
	"close":           "lattice_close",
	"park":            "lattice_park",
	"wake":            "lattice_park",
	"takeover":        "lattice_takeover",
	"team":            "lattice_team",
	"mcp":             "infra: the MCP server itself",
	"connect":         "lattice_admiral_add",
	"mail":            "agent: agent-to-agent mail (peer tools); the admiral reads it with lattice_access limit=N",
	"access":          "lattice_access_decide",
	"report":          "agent: an agent's report (peer tool lattice_report)",
	"reports":         "lattice_reports",
	"wait":            "lattice_wait",
	"admiral add":     "lattice_admiral_add",
	"admiral ls":      "lattice_admirals",
	"admiral close":   "lattice_admiral_close",
	"admiral min":     "user: pane layout",
	"admiral act":     "user: the admiral pane key bindings",
	"admiral reply":   "user: quotes into the admiral's own input box (Alt-r)",
	"admiral give":    "lattice_handover",
	"admiral reset":   "lattice_handoff",
	"admiral profile": "lattice_admiral_profile",
	"admiral restart": "lattice_admiral_profile",
	"note":            "lattice_note",
	"rule":            "lattice_note",
	"playbook":        "agent: prints the playbook lattice already prepends to every spawn prompt",
	"touching":        "lattice_touching",
	"exec":            "agent: runs a build or test from its own worktree",
	"worktrees":       "lattice_worktrees",
	"branches":        "lattice_branches",
	"adr":             "lattice_adr",
	"design":          "agent: prints one part of the repo's DESIGN.md for an agent working in it",
	"merge":           "agent: runs in the agent's own worktree (playbook checklist step 8); the admiral asks the agent",
	"graph":           "user: builds the repo's code graph; lattice hands it to agents through GRAPHIFY_OUT",
	"profiles":        "lattice_profiles",
	"models":          "lattice_profiles",
	"snap":            "user: captures status fixtures for lattice's own tests",
	"version":         "lattice_changes",
	"config":          "user: explains the user's own config.toml layers",
	"doctor":          "user: a pre-flight check of the user's machine before lattice grid",
	"setup":           "user: the first-run wizard in the user's own terminal; it signs in accounts, which never pass through an admiral",
	"watch":           "infra: the status watcher lattice grid starts",
	"hook":            "infra: tool hooks call it",
	"pod":             "infra: the supervisor inside a pool sandbox and its helpers",
}

// integrationPrefix marks a CLIParity value whose command belongs to an
// integration's grouped admiral tool.
const integrationPrefix = "integration:"

// ParityTool is the admiral tool for a CLIParity value, "" for an exclusion.
func ParityTool(v string) string {
	if strings.HasPrefix(v, "lattice_") {
		return v
	}
	if t, ok := IntegrationTool(v); ok {
		return t
	}
	return ""
}

// IntegrationTool is the grouped tool an "integration: lattice_<name> …"
// value names; ok is false for any other value.
func IntegrationTool(v string) (string, bool) {
	rest, ok := strings.CutPrefix(v, integrationPrefix)
	if !ok {
		return "", false
	}
	name, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
	if !strings.HasPrefix(name, "lattice_") {
		return "", false
	}
	return name, true
}

// ToolNames lists the admiral server's tools.
func ToolNames() []string {
	out := make([]string, len(toolDefs))
	for i, t := range toolDefs {
		out[i] = t.Name
	}
	return out
}
