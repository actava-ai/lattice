package main

// Claude Code, started inside tmux, runs `tmux set -as terminal-features
// ",*:RGB"` on the server it is in (seen in Claude Code 2.1.333). On lattice's
// server that is every console and agent pane, and the wildcard tells tmux
// that every terminal shows 24-bit colour. macOS Terminal does not: it reads
// a colour like 38;2;65;190;101 one number at a time, 101 is "bright red
// background", and the dashboard's header turned into a red band with a
// red "idle" dot (2026-12-01). Terminals that have 24-bit colour say so
// through COLORTERM or answer tmux's query, and tmux enables it for them on
// its own; so lattice drops the wildcard before a client attaches. Claude adds
// it again when the next Claude starts, which changes nothing for clients
// already attached: tmux reads terminal features at attach.

import (
	"strings"

	"github.com/actava-ai/lattice/internal/lattice"
)

// wildcardRGB is the terminal-features entry Claude Code adds.
const wildcardRGB = "*:RGB"

// dropWildcardRGB unsets every terminal-features entry that grants RGB to
// all terminals; it returns how many it unset.
func dropWildcardRGB(f *lattice.Lattice) int {
	out, err := f.T.Run("show-options", "-s", "terminal-features")
	if err != nil {
		return 0
	}
	n := 0
	for _, key := range wildcardRGBKeys(out) {
		if _, err := f.T.Run("set-option", "-su", key); err == nil {
			n++
		}
	}
	return n
}

// wildcardRGBKeys picks, from `show-options -s terminal-features`, the
// option keys ("terminal-features[3]") whose value is the RGB wildcard.
func wildcardRGBKeys(out string) []string {
	var keys []string
	for line := range strings.Lines(out) {
		key, val, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		val = strings.Trim(strings.TrimSpace(val), `"`)
		if val == wildcardRGB || val == ","+wildcardRGB {
			keys = append(keys, key)
		}
	}
	return keys
}
