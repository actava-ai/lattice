package campaign

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// Load reads campaign id's copy of its file and finds its log, under home.
func Load(home, id string) (Spec, Log, error) {
	dir := Dir(home, id)
	b, err := os.ReadFile(filepath.Join(dir, "campaign.toml"))
	if err != nil {
		return Spec{}, Log{}, fmt.Errorf("campaign %s: %w", id, err)
	}
	s, err := Parse(string(b))
	return s, Log{Path: filepath.Join(dir, "state.jsonl")}, err
}

// List is the campaigns under home, by id.
func List(home string) ([]string, error) {
	ents, err := os.ReadDir(filepath.Join(home, "campaigns"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("campaigns: %w", err)
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// Current is campaign id's spec and state, from its log.
func Current(home, id string) (Spec, *State, error) {
	s, log, err := Load(home, id)
	if err != nil {
		return s, nil, err
	}
	evs, err := log.Read()
	return s, Replay(s, evs), err
}
