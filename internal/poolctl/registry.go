// Package poolctl is the laptop's side of a pool:
// it puts the lattice binary on the shared volume, starts sandboxes for
// agents, reads their status back through the hub, routes mail between
// sandboxes, and finds an agent's sandbox to peek at, send to or attach
// to. It keeps one small local file per pool, boxes.json, mapping lattice's
// box names to Modal sandbox ids.
package poolctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Box is one sandbox lattice started: with fixed agents (pool spawn), or a
// worker pod with slots that takes agents as they are assigned.
type Box struct {
	ID       string    `json:"id"`
	Agents   []string  `json:"agents,omitempty"`
	Created  time.Time `json:"created"`
	Slots    int       `json:"slots,omitempty"`
	Campaign string    `json:"campaign,omitempty"`
	// CellEnv is the fingerprint of each account variable the pod got at
	// its start (cellenv.go); never the values.
	CellEnv map[string]string `json:"cell_env,omitempty"`
}

// Registry is boxes.json: box name to sandbox.
type Registry struct {
	Boxes map[string]Box `json:"boxes"`
}

func loadRegistry(path string) (Registry, error) {
	r := Registry{Boxes: map[string]Box{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("parse %s: %w", path, err)
	}
	if r.Boxes == nil {
		r.Boxes = map[string]Box{}
	}
	return r, nil
}

func (r Registry) save(path string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("encode boxes: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("make %s: %w", filepath.Dir(path), err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename %s: %w", tmp, err)
	}
	return nil
}

// Workers are the campaign's worker boxes, by name.
func (r Registry) Workers(campaign string) map[string]Box {
	out := map[string]Box{}
	for name, b := range r.Boxes {
		if b.Slots > 0 && b.Campaign == campaign {
			out[name] = b
		}
	}
	return out
}

// BoxOf is the box running agent and its sandbox id.
func (r Registry) BoxOf(agent string) (string, Box, bool) {
	for name, b := range r.Boxes {
		if slices.Contains(b.Agents, agent) {
			return name, b, true
		}
	}
	return "", Box{}, false
}
