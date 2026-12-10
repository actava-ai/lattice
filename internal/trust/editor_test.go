package trust

import (
	"os"
	"path/filepath"
	"testing"
)

// The prompt's key binding mode is the first of Claude Code's files that
// sets one: the workspace's local settings, its project settings, the
// user's settings, then Claude's config file.
func TestClaudeEditorMode(t *testing.T) {
	const (
		local   = "ws/.claude/settings.local.json"
		project = "ws/.claude/settings.json"
		user    = ".claude/settings.json"
		config  = ".claude.json"
	)
	for _, tc := range []struct {
		name      string
		files     map[string]string
		configDir string // CLAUDE_CONFIG_DIR, relative to home
		want      string
	}{
		{"nothing set", nil, "", ""},
		{"Claude's config file", map[string]string{config: `{"numStartups":3,"editorMode":"vim"}`}, "", "vim"},
		{"the user's settings win over the config file", map[string]string{user: `{"editorMode":"normal"}`, config: `{"editorMode":"vim"}`}, "", "normal"},
		{"the workspace's settings win over the user's", map[string]string{project: `{"editorMode":"vim"}`, user: `{"editorMode":"normal"}`}, "", "vim"},
		{"local settings win over the project's", map[string]string{local: `{"editorMode":"normal"}`, project: `{"editorMode":"vim"}`}, "", "normal"},
		{"a file that does not parse sets nothing", map[string]string{user: `{"editorMode":`, config: `{"editorMode":"vim"}`}, "", "vim"},
		{"a file without the key sets nothing", map[string]string{user: `{"theme":"dark"}`, config: `{"editorMode":"vim"}`}, "", "vim"},
		{"CLAUDE_CONFIG_DIR moves the user's files", map[string]string{"acct/settings.json": `{"editorMode":"vim"}`, config: `{"editorMode":"normal"}`}, "acct", "vim"},
		{"CLAUDE_CONFIG_DIR moves the config file", map[string]string{"acct/.claude.json": `{"editorMode":"vim"}`}, "acct", "vim"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			for rel, body := range tc.files {
				path := filepath.Join(home, rel)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			env := func(k string) string {
				if k == "CLAUDE_CONFIG_DIR" {
					return tc.configDir
				}
				return ""
			}
			if got := ClaudeEditorMode(home, env, filepath.Join(home, "ws")); got != tc.want {
				t.Errorf("ClaudeEditorMode = %q, want %q", got, tc.want)
			}
		})
	}
}
