package trust

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// ClaudeEditorFiles are the files in which Claude Code, started in dir, may
// find the key binding mode of its prompt (editorMode), first that sets it
// wins: dir's local and project settings, the user's settings, then Claude's
// config file. Managed settings, which an organisation installs outside the
// user's home, are not among them.
func ClaudeEditorFiles(home string, env Env, dir string) []string {
	user := filepath.Join(home, ".claude")
	if v := strings.TrimSpace(env("CLAUDE_CONFIG_DIR")); v != "" {
		user = absDir(home, v)
	}
	return []string{
		filepath.Join(dir, ".claude", "settings.local.json"),
		filepath.Join(dir, ".claude", "settings.json"),
		filepath.Join(user, "settings.json"),
		claudeConfig(home, env),
	}
}

// ClaudeEditorMode is the editorMode a Claude Code started in dir uses:
// "vim", "normal", or "" when no file sets one (normal). A file that is
// missing or does not parse sets nothing.
func ClaudeEditorMode(home string, env Env, dir string) string {
	for _, path := range ClaudeEditorFiles(home, env, dir) {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var c struct {
			EditorMode string `json:"editorMode"`
		}
		if json.Unmarshal(b, &c) == nil && c.EditorMode != "" {
			return c.EditorMode
		}
	}
	return ""
}
