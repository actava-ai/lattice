package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// schema is the setup.json format version.
const schema = 1

// WizardVersion is the wizard a setup.json records once it was shown:
// plain lattice shows a newer one once.
const WizardVersion = 2

// State is ~/.lattice/setup.json: when setup
// last completed, when the user acknowledged that agents run with
// bypassPermissions, and the wizard version last shown. Nothing secret.
type State struct {
	Schema      int       `json:"schema"`
	CompletedAt time.Time `json:"completed_at,omitzero"`
	BypassAckAt time.Time `json:"bypass_ack_at,omitzero"`
	Wizard      int       `json:"wizard,omitempty"`
}

// StatePath is setup.json in the lattice home.
func StatePath(home string) string { return filepath.Join(home, "setup.json") }

// LoadState reads setup.json; ok is false when there is none.
func LoadState(home string) (st State, ok bool, err error) {
	b, err := os.ReadFile(StatePath(home))
	if errors.Is(err, os.ErrNotExist) {
		return State{Schema: schema}, false, nil
	}
	if err != nil {
		return State{Schema: schema}, false, fmt.Errorf("setup state: %w", err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return State{Schema: schema}, true, fmt.Errorf("setup state: %s: %w", StatePath(home), err)
	}
	return st, true, nil
}

// SaveState writes setup.json through a temporary file, owner-only.
func SaveState(home string, st State) error {
	st.Schema = schema
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("setup state: %w", err)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("setup state: %w", err)
	}
	p := StatePath(home)
	if err := os.WriteFile(p+".tmp", append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("setup state: %w", err)
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return fmt.Errorf("setup state: %w", err)
	}
	return nil
}
