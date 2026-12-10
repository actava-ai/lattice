package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
)

// retry takes the campaign as name and the unit, "hollow" or "failed" as
// agent, queues them through the code the command runs, and starts a
// runner when none drives the campaign.
func TestPoolToolRetry(t *testing.T) {
	f, s := spawnHome(t, "")
	dir := campaign.Dir(f.Home, "c1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"science\"\nretries = \"0\"\n[unit.a]\ngoal = \"x\"\n[unit.b]\ngoal = \"y\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := (campaign.Log{Path: filepath.Join(dir, "state.jsonl")}).Append(
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "a", Attempt: 1},
		campaign.Event{At: now, Ev: campaign.EvFailed, Unit: "a", Attempt: 1},
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "b", Attempt: 1},
	); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "lattice")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.Exe = exe
	for _, tc := range []struct {
		call  map[string]any
		want  string
		isErr bool
	}{
		{map[string]any{"action": "retry", "name": "c1"}, "agent (a unit, \"hollow\" or \"failed\") are required", true},
		{map[string]any{"action": "retry", "name": "c1", "agent": "b"}, "unit b is running", true},
		{map[string]any{"action": "retry", "name": "c1", "agent": "hollow"}, "no unit ended without a result", true},
		{map[string]any{"action": "retry", "name": "c1", "agent": "failed"}, "a: queued again (attempt 2)\nno runner drives campaign c1: starting one\ncampaign c1:", false},
	} {
		msg, isErr := callText(t, s, "lattice_pool", tc.call)
		if isErr != tc.isErr || !strings.Contains(msg, tc.want) {
			t.Errorf("%v: %q (error %v), want %q", tc.call, msg, isErr, tc.want)
		}
	}
	if _, st, err := campaign.Current(f.Home, "c1"); err != nil || st.Units["a"].State != campaign.Pending {
		t.Errorf("a after retry: %+v, %v", st.Units["a"], err)
	}
}
