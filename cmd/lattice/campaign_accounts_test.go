package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/modalx"
)

func TestNeedAccount(t *testing.T) {
	goal := campaign.Unit{ID: "a", Goal: "study"}
	shell := campaign.Unit{ID: "b", Cmd: "true"}
	codex := campaign.Unit{ID: "c", Goal: "study", Tool: campaign.ToolCodex}
	claudeOnly := func(p string) bool { return p == accounts.Anthropic }
	none := func(string) bool { return false }
	cases := []struct {
		name     string
		units    []campaign.Unit
		accounts func(string) bool
		want     error
	}{
		{"goal units, no account", []campaign.Unit{shell, goal}, none, errNoAccount},
		{"goal units, an account", []campaign.Unit{goal}, claudeOnly, nil},
		{"shell units only, no account", []campaign.Unit{shell}, none, nil},
		{"Codex units, only a Claude account", []campaign.Unit{goal, codex}, claudeOnly, errNoOpenAI},
		{"Codex units, an OpenAI account", []campaign.Unit{codex}, func(p string) bool { return p == accounts.OpenAI }, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := needAccount(campaign.Spec{Units: tc.units}, tc.accounts); !errors.Is(got, tc.want) {
				t.Fatalf("needAccount = %v, want %v", got, tc.want)
			}
		})
	}
}

// A runner whose start fails writes the end event, so the campaign reads
// "runner stopped" with why, not "running" with nothing driving it.
func TestCampaignFailedStartEnds(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	dir := campaign.Dir(home, "c1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := "[campaign]\npool = \"nopool\"\n[unit.a]\ncmd = \"true\"\n"
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	// The start fails where the runner opens its pool: no test opens Modal.
	err := drive(t.Context(), "c1", time.Second)
	if !errors.Is(err, modalx.ErrUnderTest) {
		t.Fatalf("drive: %v; want the pool's refusal to open in a test", err)
	}
	s, st, rerr := campaign.Current(home, "c1")
	if rerr != nil {
		t.Fatal(rerr)
	}
	if st.Halted != err.Error() {
		t.Errorf("end event note %q, want the start's error %q", st.Halted, err)
	}
	sum := campaign.Status(home, "c1", s, st)
	if line := statusLine("c1", sum, st); sum.State != campaign.RunnerStopped || !strings.Contains(line, "lattice campaign resume c1") {
		t.Errorf("status line %q", line)
	}
	if err := drive(t.Context(), "nosuch", time.Second); err == nil {
		t.Fatal("no such campaign: want an error")
	}
	if _, err := os.Stat(campaign.Dir(home, "nosuch")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a failed start of no campaign made its dir: %v", err)
	}
}
