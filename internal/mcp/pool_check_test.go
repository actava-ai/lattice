package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/campaign"
)

// check is one of lattice_pool's actions; it needs a pool and refuses bad
// flags before it touches Modal.
func TestPoolToolCheckArgs(t *testing.T) {
	_, s := spawnHome(t, "")
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"no pool", map[string]any{"action": "check"}, "name: the pool"},
		{"bad module", map[string]any{"action": "check", "name": "p", "text": "--import os;rm"}, "Python module name"},
		{"relative path", map[string]any{"action": "check", "name": "p", "text": "--path data"}, "absolute path"},
		{"relative write", map[string]any{"action": "check", "name": "p", "text": "--import numpy --write data"}, "absolute directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg, isErr := callText(t, s, "lattice_pool", tc.args)
			if !isErr || !strings.Contains(msg, tc.want) {
				t.Errorf("%q (error %v), want an error with %q", msg, isErr, tc.want)
			}
		})
	}
	enum := poolToolDef.InputSchema["properties"].(map[string]any)["action"].(map[string]any)["enum"].([]string)
	if !slices.Contains(enum, "check") {
		t.Errorf("action enum %v lacks check", enum)
	}
	// Both places the tool lists check's flags name --write.
	text := poolToolDef.InputSchema["properties"].(map[string]any)["text"].(map[string]any)["description"].(string)
	for _, where := range []string{poolToolDef.Description, text} {
		if !strings.Contains(where, "--write /p") {
			t.Errorf("check's flags lack --write in: %.80s…", where)
		}
	}
	if !strings.Contains(poolToolDef.Description, "preflight = { imports = [...], paths = [...], writes = [...] }") {
		t.Error("the campaign file's preflight in the tool description lacks writes")
	}
}

// A campaign its preflight refused has no directory; lattice_pool campaign
// on its id says that it did not start and why. An id that was never
// started is still an error.
func TestPoolToolCampaignSaysWhyItDidNotStart(t *testing.T) {
	f, s := spawnHome(t, "")
	why := "campaign c9 did not start: preflight failed\n✗ python imports wsp_kit: ModuleNotFoundError: No module named 'wsp_kit'\n    fix: install it in the pool's image"
	if err := campaign.SetRefusal(f.Home, "c9", why); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id      string
		want    string
		wantErr bool
	}{
		{"c9", why, false},
		{"c10", "campaign c10", true},
	} {
		msg, isErr := callText(t, s, "lattice_pool", map[string]any{"action": "campaign", "name": tc.id})
		if isErr != tc.wantErr || !strings.Contains(msg, tc.want) {
			t.Errorf("campaign %s: %q (error %v), want %q (error %v)", tc.id, msg, isErr, tc.want, tc.wantErr)
		}
	}
}
