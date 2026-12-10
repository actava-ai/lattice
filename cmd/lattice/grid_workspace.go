package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/supervisor"
)

// gridWorkspace is the directory lattice grid's Claude runs in, made ready:
// a project .mcp.json with the lattice server as the console admiral, and
// project settings that enable it, allow its tools and let Claude read the
// results campaigns bring home. Plain `claude` there has lattice, so a
// session the user starts again by hand (claude -c) has it too.
func gridWorkspace(f *lattice.Lattice, g gridInst) (string, error) {
	dir := g.dir(f.Home)
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o700); err != nil {
		return "", fmt.Errorf("grid workspace: %w", err)
	}
	mcpJSON := map[string]any{"mcpServers": map[string]any{"lattice": map[string]any{
		"type": "stdio", "command": f.Exe, "args": []string{"mcp", "--admiral", g.admiral(), "--console"},
	}}}
	if err := writeJSON(filepath.Join(dir, ".mcp.json"), mcpJSON); err != nil {
		return "", err
	}
	if err := mergeGridSettings(filepath.Join(dir, ".claude", "settings.json"), filepath.Join(f.Home, "campaigns")); err != nil {
		return "", err
	}
	if p, ok := f.Profiles["claude"]; ok {
		f.TrustDir("claude", p, dir)
	}
	return dir, ensureConsoleAdmiral(f.Home, g.admiral())
}

// mergeGridSettings adds what lattice needs to the workspace's project
// settings and keeps anything else the user put there.
func mergeGridSettings(path, results string) error {
	set := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &set); err != nil {
			return fmt.Errorf("grid workspace: %s: %w", path, err)
		}
	}
	set["enabledMcpjsonServers"] = addString(set["enabledMcpjsonServers"], "lattice")
	perms, _ := set["permissions"].(map[string]any)
	if perms == nil {
		perms = map[string]any{}
	}
	perms["allow"] = addString(perms["allow"], "mcp__lattice")
	perms["additionalDirectories"] = addString(perms["additionalDirectories"], results)
	set["permissions"] = perms
	return writeJSON(path, set)
}

// addString is the JSON list v with s in it.
func addString(v any, s string) []any {
	list, _ := v.([]any)
	if slices.Contains(list, any(s)) {
		return list
	}
	return append(list, s)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("grid workspace: %w", err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("grid workspace: %w", err)
	}
	return nil
}

// ensureConsoleAdmiral registers name as an external admiral
// when it is not one: a mailbox and no pane. It takes no admiral slot of
// [admiral] max, which counts the admirals with panes.
func ensureConsoleAdmiral(home, name string) error {
	if name == "" || name == "main" {
		return fmt.Errorf("--console needs --admiral NAME, not main")
	}
	if supervisor.IsExternal(home, name) {
		return nil
	}
	if _, ok := supervisor.Find(home, name); ok {
		return fmt.Errorf("admiral %s has a pane: --console needs an external one", name)
	}
	if _, err := supervisor.AddExternal(home, name, 0); err != nil {
		return fmt.Errorf("console admiral %s: %w", name, err)
	}
	return nil
}
