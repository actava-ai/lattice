package legacy

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/tmux"
)

// The names from when the product was called fleet. This file
// and the few callers it names are the only places they are read, and nothing
// here prints them in the TUI.
const (
	oldName      = "fleet"
	oldEnvPrefix = "FLEET_"
	newEnvPrefix = "LATTICE_"
	// OldToolPrefix is the MCP tool prefix an older agent or admiral may
	// still call; internal/mcp answers it as the new one.
	OldToolPrefix = "fleet_"
	// OldSocket is the tmux server a grid started before the rename runs on.
	OldSocket = oldName
)

// OldCommand reports whether the program was started under its old name
// (the `fleet` symlink make install leaves beside `lattice`).
func OldCommand(argv0 string) bool { return filepath.Base(argv0) == oldName }

// RepoPath is name in the config dir at the top of a repo: .lattice/name, or
// the .fleet/name a repo set up before the rename still has when only that
// exists, so its worker rules and repo.toml keep applying.
func RepoPath(top, name string) string {
	p := filepath.Join(top, ".lattice", name)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if old := filepath.Join(top, "."+oldName, name); exists(old) {
		return old
	}
	return p
}

// AgentFromBranch is the agent a spawn branch belongs to: lattice/<name>, or
// fleet/<name> for a worktree made before the rename and not merged yet.
func AgentFromBranch(branch string) (string, bool) {
	for _, prefix := range []string{"lattice/", oldName + "/"} {
		if name, ok := strings.CutPrefix(branch, prefix); ok {
			return name, true
		}
	}
	return "", false
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// CarryEnv sets each LATTICE_ variable from its FLEET_ twin when the new one
// is unset, so a shell profile, a config or an agent started by the old
// binary keeps working. Child processes inherit both names.
func CarryEnv() {
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(k, oldEnvPrefix) {
			continue
		}
		nk := newEnvPrefix + strings.TrimPrefix(k, oldEnvPrefix)
		if _, set := os.LookupEnv(nk); !set {
			_ = os.Setenv(nk, v) // a name os.Environ gave back is always valid
		}
	}
}

// MoveHome moves ~/.fleet to ~/.lattice and the config dir fleet to lattice
// on first use, leaving the old paths as symlinks so a running old binary
// keeps its files (MoveDir). An explicit LATTICE_HOME or LATTICE_CONFIG means
// the caller chose the place, so nothing moves. Pools in a moved config get
// their old Modal app and volume written in (PinPools).
func MoveHome() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if oldGridRunning() {
		stayInOldHome(home)
		return
	}
	if os.Getenv("LATTICE_HOME") == "" {
		newHome, oldHome := filepath.Join(home, ".lattice"), filepath.Join(home, "."+oldName)
		dropLocksOnly(newHome, oldHome)
		MoveDir(newHome, oldHome)
	}
	if os.Getenv("LATTICE_CONFIG") != "" {
		return
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(home, ".config")
	}
	oldDir, newDir := filepath.Join(dir, oldName), filepath.Join(dir, "lattice")
	st, err := os.Lstat(oldDir)
	moving := err == nil && st.IsDir()
	if MoveDir(newDir, oldDir) == newDir && moving {
		if err := PinPools(filepath.Join(newDir, "config.toml"), "fleet-pool", "fleet-shared"); err != nil {
			fmt.Fprintln(os.Stderr, "lattice: pools in the moved config keep their defaults:", err)
		}
	}
}

// oldGridRunning reports whether a grid from before the rename still runs on
// its tmux server; tests replace it.
var oldGridRunning = func() bool { return tmux.New(OldSocket).Running() }

// stayInOldHome points this process at the old home and config while a grid
// from before the rename runs in them, so nothing moves under that grid's
// agents and campaigns; the move happens on the first start after it stops.
// An explicit LATTICE_HOME or LATTICE_CONFIG is left as it is.
func stayInOldHome(home string) {
	if old := filepath.Join(home, "."+oldName); os.Getenv("LATTICE_HOME") == "" && realDir(old) {
		_ = os.Setenv("LATTICE_HOME", old) // a fixed name is always valid
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(home, ".config")
	}
	if old := filepath.Join(dir, oldName); os.Getenv("LATTICE_CONFIG") == "" && realDir(old) {
		_ = os.Setenv("LATTICE_CONFIG", filepath.Join(old, "config.toml")) // a fixed name is always valid
	}
}

func realDir(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.IsDir()
}

// dropLocksOnly removes a new home that holds nothing but lock files while
// the old home is still a real dir, so the move is not blocked by locks a test
// or a trust check left there before the first start (MoveDir keeps a new dir
// that exists, and the old home's state would be left behind).
func dropLocksOnly(newHome, oldHome string) {
	if st, err := os.Lstat(oldHome); err != nil || !st.IsDir() {
		return
	}
	entries, err := os.ReadDir(newHome)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() != "locks" {
			return
		}
	}
	_ = os.RemoveAll(newHome) // a failed removal leaves MoveDir's "both exist" path, which logs it
}

// PinPools writes app and volume into every [pools.<name>] section of the
// config at path that sets neither, so a pool made before the rename keeps
// the Modal app and volume it already has. Other lines are left as they are.
func PinPools(path, app, volume string) error {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	var out []string
	var inPool, hasApp, hasVolume bool
	flush := func() {
		if !inPool {
			return
		}
		if !hasApp {
			out = append(out, fmt.Sprintf("app = %q    # from before the rename to lattice", app))
		}
		if !hasVolume {
			out = append(out, fmt.Sprintf("volume = %q    # from before the rename to lattice", volume))
		}
	}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	for sc.Scan() {
		line := sc.Text()
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			flush()
			inPool, hasApp, hasVolume = strings.HasPrefix(t, "[pools."), false, false
		} else if inPool {
			key, _, _ := strings.Cut(t, "=")
			switch strings.TrimSpace(key) {
			case "app":
				hasApp = true
			case "volume":
				hasVolume = true
			}
		}
		out = append(out, line)
	}
	flush()
	if err := sc.Err(); err != nil {
		return fmt.Errorf("scan config: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(out, "\n")+"\n"), 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}
