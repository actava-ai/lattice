package main

import (
	"bytes"
	"errors"
	"testing"
)

// plainTerm pins what termui reads from the environment, so the output is
// plain text with Unicode glyphs at 80 columns.
func plainTerm(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{"LANG": "en_US.UTF-8", "LC_ALL": "", "LC_CTYPE": "", "TERM": "xterm", "COLUMNS": "80", "NO_COLOR": "", "FORCE_COLOR": ""} {
		t.Setenv(k, v)
	}
}

func TestWriteDoctorPlain(t *testing.T) {
	plainTerm(t)
	for _, c := range []struct {
		name   string
		checks []doctorCheck
		want   string
		fail   bool
	}{
		{"all pass", []doctorCheck{
			{Name: "tmux", Level: levelOK, Detail: "tmux 3.6a (lattice needs 3.3 or newer)"},
			{Name: "board", Level: levelOK, Detail: "board.json and closed.json read"},
			{Name: "profile claude", Level: levelOK, Detail: "claude found (driver tmux, the grid's)"},
		}, `System
  ✓ tmux    tmux 3.6a (lattice needs 3.3 or newer)

Lattice
  ✓ board   board.json and closed.json read

Agent tools
  ✓ claude  claude found (driver tmux, the grid's)

✓ All 3 checks passed
`, false},
		{"problems", []doctorCheck{
			{Name: "PATH", Level: levelWarn, Detail: "~/.local/bin is not on PATH, so lattice and the agent CLIs there won't run from a shell; add to your shell profile:", Fix: `export PATH="$HOME/.local/bin:$PATH"`},
			{Name: "pools", Level: levelWarn, Detail: "no provider signed in", Fix: "lattice setup campaigns"},
			{Name: "profile claude", Level: levelFail, Detail: "claude not found", Fix: "npm install -g @anthropic-ai/claude-code"},
			{Name: "optional: graphify", Level: levelInfo, Detail: "not installed: code graphs for agents are off", Fix: "uv tool install graphifyy"},
		}, `System
  ! PATH      ~/.local/bin is not on PATH, so lattice and the agent CLIs there
              won't run from a shell; add to your shell profile:
              → export PATH="$HOME/.local/bin:$PATH"

Agent tools
  ✗ claude    claude not found
              → npm install -g @anthropic-ai/claude-code

Campaigns
  ! pools     no provider signed in
              → lattice setup campaigns

Optional
  · graphify  not installed: code graphs for agents are off
              → uv tool install graphifyy

✗ 1 problem, 2 warnings
  1. npm install -g @anthropic-ai/claude-code
  2. export PATH="$HOME/.local/bin:$PATH"
  3. lattice setup campaigns
`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var b bytes.Buffer
			err := writeDoctor(&b, c.checks, false)
			if got := errors.Is(err, exitCode(1)); got != c.fail {
				t.Errorf("exit 1 = %v, want %v (%v)", got, c.fail, err)
			}
			if b.String() != c.want {
				t.Errorf("got\n%s\nwant\n%s", b.String(), c.want)
			}
		})
	}
}
