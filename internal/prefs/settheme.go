package prefs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Edit is one key to set in config.toml: Value is a TOML literal
// (`"claude"`, `100`), Table a table name such as defaults, profile.claude
// or pools.main.
type Edit struct {
	Table, Key, Value string
}

// SetTheme writes `theme = "<name>"` under [defaults] in the config file
// (the overview's theme picker).
func SetTheme(name string) error {
	return SetKeys(Path(), []Edit{{Table: "defaults", Key: "theme", Value: strconv.Quote(name)}})
}

// SetKeys sets each edit's key in the config file at path.
// The rest of the file is kept as written: an existing key is replaced in
// place, a new one goes after the last key of its table, and a table that
// is not there is added at the end. A symlinked config is written through
// the link, atomically, keeping its mode.
func SetKeys(path string, edits []Edit) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read config: %w", err)
	}
	mode := fs.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	out := string(b)
	for _, e := range edits {
		out = setKey(out, e.Table, e.Key, e.Value)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("config dir: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config.toml.*")
	if err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	defer os.Remove(tmp.Name()) // gone after the rename; cleans up on error
	if _, err := tmp.WriteString(out); err != nil {
		tmp.Close()
		return fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

// tableOf is the name of the table a header line such as `[pools.main] #
// c` opens, "" for a line that is no header.
func tableOf(t string) (string, bool) {
	if !strings.HasPrefix(t, "[") || strings.HasPrefix(t, "[[") {
		return "", false
	}
	end := strings.Index(t, "]")
	if end < 0 {
		end = len(t)
	}
	parts := strings.Split(t[1:end], ".")
	for i, p := range parts {
		parts[i] = strings.Trim(strings.TrimSpace(p), `"`)
	}
	return strings.Join(parts, "."), true
}

// setKey sets key = val (val already TOML) in table of the TOML text s.
func setKey(s, table, key, val string) string {
	line := key + " = " + val
	lines := strings.Split(s, "\n")
	sec, last := "", -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if name, ok := tableOf(t); ok || strings.HasPrefix(t, "[[") {
			sec = name
			if sec == table {
				last = i
			}
			continue
		}
		if sec != table || t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		last = i
		if k, _, ok := strings.Cut(t, "="); ok && strings.Trim(strings.TrimSpace(k), `"`) == key {
			lines[i] = line
			return strings.Join(lines, "\n")
		}
	}
	if last >= 0 {
		return strings.Join(append(lines[:last+1], append([]string{line}, lines[last+1:]...)...), "\n")
	}
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if s != "" {
		s += "\n"
	}
	return s + "[" + table + "]\n" + line + "\n"
}
