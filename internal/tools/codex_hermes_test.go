package tools

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func loadDefaults(t *testing.T) map[string]Profile {
	t.Helper()
	ps, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

// Codex runs on tmux: its peer MCP server goes in -c overrides straight
// after the command, the prompt after "--", and a resume is the resume
// subcommand with no prompt ((b)).
func TestCodexArgv(t *testing.T) {
	ps := loadDefaults(t)
	p := ps["codex"]
	v := AgentVars("/bin/lattice", "a1", "")
	peer := []string{"codex", "-c", `mcp_servers.lattice-peer.command="/bin/lattice"`,
		"-c", `mcp_servers.lattice-peer.args=["mcp", "--agent", "a1"]`,
		"-c", "check_for_update_on_startup=false"}
	cases := []struct {
		name     string
		vars     Vars
		launch   Launch
		want     []string
		embedded bool
	}{
		{"spawn with prompt", v, Launch{Prompt: "-fix it"},
			append(slices.Clone(peer), "--", "-fix it"), true},
		{"auto", v, Launch{Mode: AutoMode},
			append(slices.Clone(peer), "--dangerously-bypass-approvals-and-sandbox"), false},
		{"accept-edits", v, Launch{Mode: "accept-edits"},
			append(slices.Clone(peer), "--sandbox", "workspace-write", "--ask-for-approval", "on-request"), false},
		{"resume", AgentVars("/bin/lattice", "a1", "S1"), Launch{Resume: true, Mode: AutoMode},
			append(slices.Clone(peer), "--dangerously-bypass-approvals-and-sandbox", "resume", "S1"), false},
	}
	for _, c := range cases {
		got, embedded := p.Argv(c.vars, c.launch)
		if !reflect.DeepEqual(got, c.want) || embedded != c.embedded {
			t.Errorf("%s: %q (embedded %v)\nwant %q (embedded %v)", c.name, got, embedded, c.want, c.embedded)
		}
	}
	if p.DefaultDriver() != "" || p.HasACP() || p.DefaultModel != "" || !p.HasModelFlag() {
		t.Errorf("codex: driver %q acp %v default_model %q model_args %v", p.DefaultDriver(), p.HasACP(), p.DefaultModel, p.ModelArgs)
	}
	if p.SessionGlob("S1") == "" || filepath.Base(p.SessionGlob("S1")) != "rollout-*-S1.jsonl" {
		t.Errorf("codex session glob %q", p.SessionGlob("S1"))
	}
}

// Hermes runs over ACP: `hermes acp`, its peer MCP server over the session,
// and auto as the dont_ask session mode plus HERMES_YOLO_MODE in its env
// ((f)).
func TestHermesProfile(t *testing.T) {
	ps := loadDefaults(t)
	p := ps["hermes"]
	v := AgentVars("/bin/lattice", "a1", "")
	for _, mode := range []string{"", AutoMode} {
		if got := p.ACPArgv(v, Launch{Mode: mode}); !reflect.DeepEqual(got, []string{"hermes", "acp"}) {
			t.Errorf("hermes acp argv mode %q: %q", mode, got)
		}
	}
	if p.DefaultDriver() != "acp" || !p.ACPSessionMCP() || p.ACPSessionMode(AutoMode) != "dont_ask" ||
		p.ACPSessionMode("") != "default" || p.ACPSessionMode("accept-edits") != "accept_edits" || !p.HasACPMode(AutoMode) {
		t.Errorf("hermes acp keys: %+v", p)
	}
	if e := p.WithACPModeEnv(AutoMode).Env; e["HERMES_YOLO_MODE"] != "1" {
		t.Errorf("hermes auto env %v", e)
	}
	if e := p.WithACPModeEnv("").Env; e["HERMES_YOLO_MODE"] != "" {
		t.Errorf("hermes default env %v", e)
	}
	// On tmux: the TUI with --yolo, --resume and no prompt or peer args.
	if got, emb := p.Argv(v, Launch{Mode: AutoMode, Prompt: "hi"}); !reflect.DeepEqual(got, []string{"hermes", "--yolo"}) || emb {
		t.Errorf("hermes tmux argv %q embedded %v", got, emb)
	}
	if got, _ := p.Argv(AgentVars("/bin/lattice", "a1", "S1"), Launch{Resume: true}); !reflect.DeepEqual(got, []string{"hermes", "--resume", "S1"}) {
		t.Errorf("hermes tmux resume %q", got)
	}
}

// acp_mode_env parses like acp_mode_args, counts as a mode, is inherited
// through acp_from, and never writes into the profile's own env.
func TestACPModeEnv(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "tools.toml"), []byte(`[mine]
command = "mine"
env = { KEEP = "1" }
acp = ["serve"]
acp_mode_env = { yolo = "A=1 B=x=y bad" }

[hermes-work]
command = "hermes"
env = { HERMES_HOME = "/x" }
acp_from = "hermes"

[hermes-plain]
command = "hermes"
`), 0o644)
	ps, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	m := ps["mine"]
	if !m.HasACPMode("yolo") || m.HasACPMode("other") {
		t.Errorf("HasACPMode: yolo %v other %v", m.HasACPMode("yolo"), m.HasACPMode("other"))
	}
	got := m.WithACPModeEnv("yolo").Env
	if want := map[string]string{"KEEP": "1", "A": "1", "B": "x=y"}; !reflect.DeepEqual(got, want) {
		t.Errorf("mode env %v want %v", got, want)
	}
	if len(m.Env) != 1 {
		t.Errorf("profile env written in place: %v", m.Env)
	}
	w := ps["hermes-work"]
	if !w.HasACPMode(AutoMode) || w.WithACPModeEnv(AutoMode).Env["HERMES_YOLO_MODE"] != "1" || w.Env["HERMES_HOME"] != "/x" {
		t.Errorf("hermes-work did not take hermes's acp_mode_env: %+v", w)
	}
	// A profile that runs hermes takes the built-in's acp keys by its
	// command, as one that runs copilot or agy does.
	h := ps["hermes-plain"]
	if h.DefaultDriver() != "acp" || !h.ACPSessionMCP() || h.WithACPModeEnv(AutoMode).Env["HERMES_YOLO_MODE"] != "1" {
		t.Errorf("hermes-plain: driver %q session mcp %v", h.DefaultDriver(), h.ACPSessionMCP())
	}
}

// acp_mcp_reattach: on for Hermes, whose set_model drops the session's MCP
// servers; off for the rest; taken through acp_from unless the profile says.
func TestACPMCPReattach(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "tools.toml"), []byte(`[hermes-work]
command = "hermes"
acp_from = "hermes"

[hermes-off]
command = "hermes"
acp_from = "hermes"
acp_mcp_reattach = false

[mine]
command = "mine"
acp = ["serve"]
acp_mcp = "session"
acp_mcp_reattach = true
`), 0o644)
	ps, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"hermes": true, "hermes-work": true, "hermes-off": false, "mine": true,
		"claude": false, "copilot": false, "agy": false, "codex": false} {
		if got := ps[name].ACPMCPReattach; got != want {
			t.Errorf("%s: acp_mcp_reattach %v, want %v", name, got, want)
		}
	}
}
