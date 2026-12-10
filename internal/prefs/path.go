package prefs

import (
	"os"
	"path/filepath"
)

// Path is the config file: $LATTICE_CONFIG, else
// $XDG_CONFIG_HOME/lattice/config.toml, else ~/.config/lattice/config.toml.
func Path() string {
	if p := os.Getenv("LATTICE_CONFIG"); p != "" {
		return p
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "lattice", "config.toml")
}
