package main

// lattice's tmux server (tmux -L lattice) holds the grid session and every local
// agent's window. configure sets its options before a client attaches:
// mouse, clipboard, terminal features, colours and the pane borders that
// name the grid's panes and each agent. The grid's own keys are its key
// table (grid.go); the root table keeps only pane switching, zoom and the
// key back to the grid, for an agent's window reached with `a`.

import (
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"path"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/logo"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/theme"
	"github.com/actava-ai/lattice/internal/tools"
)

// configure sets server options, key bindings and border polish, and
// records which set it applied in chromeOption, for hotApply.
func configure(f *lattice.Lattice) {
	dropWildcardRGB(f) // before a client attaches: see truecolor.go
	configureWith(f, append(tmuxCommands(f), extTmux(f)...))
}

// configureWith is configure with the commands already built.
func configureWith(f *lattice.Lattice, cmds [][]string) {
	for _, a := range cmds {
		f.T.Run(a...)
	}
	f.T.Run("set-option", "-g", chromeOption, chromeStamp(cmds))
}

// chromeOption holds the stamp of the tmux commands configure last ran.
const chromeOption = "@lattice_chrome"

// chromeStamp identifies a set of tmux commands: a build that changes an
// option, hook or binding changes it.
func chromeStamp(cmds [][]string) string {
	h := sha256.New()
	for _, a := range cmds {
		for _, s := range a {
			h.Write([]byte(s))
			h.Write([]byte{0})
		}
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// hotApply brings a running lattice's tmux server up to this binary:
// the watcher runs it each time it starts, which includes re-exec'ing into a
// new build. Every command configure runs is idempotent, so it only
// runs when the stamp differs. It reports whether it re-applied anything.
func hotApply(f *lattice.Lattice) bool {
	if !f.T.HasSession(lattice.Session) && !anyGridUp(f.T) {
		return false
	}
	cmds := append(tmuxCommands(f), extTmux(f)...)
	cur, _ := f.T.Run("show-options", "-gqv", chromeOption)
	applied := strings.TrimSpace(cur) != chromeStamp(cmds)
	if applied {
		configure(f)
		logx.For("watch").Info("re-applied tmux options for this build", "commands", len(cmds))
	}
	if n := relinkClients(f); n > 0 {
		logx.For("watch").Info("re-attached clients for OSC 8 hyperlinks", "clients", n)
	}
	return applied
}

// hyperlinkTerms is the TERM pattern lattice gives tmux's hyperlinks feature.
const hyperlinkTerms = "xterm*"

// relinkedOption lists the client pids relinkClients already re-attached.
const relinkedOption = "@lattice_relinked"

type staleClient struct{ name, pid, session string }

// staleLinkClients picks from list-clients output (name, pid, termname,
// termfeatures, session, control mode; tab-separated) the clients that
// should have tmux's hyperlinks feature but lack it, skipping the pids in
// done.
func staleLinkClients(listing, done string) []staleClient {
	skip := map[string]bool{}
	for p := range strings.FieldsSeq(done) {
		skip[p] = true
	}
	var out []staleClient
	for l := range strings.SplitSeq(listing, "\n") {
		c := strings.Split(l, "\t")
		if len(c) < 6 || c[0] == "" || c[4] == "" || c[5] == "1" || skip[c[1]] {
			continue
		}
		if ok, _ := path.Match(hyperlinkTerms, c[2]); !ok {
			continue
		}
		if slices.Contains(strings.Split(c[3], ","), "hyperlinks") {
			continue
		}
		out = append(out, staleClient{name: c[0], pid: c[1], session: c[4]})
	}
	return out
}

// relinkClients re-attaches, in place, every client that attached before
// lattice set terminal-features[91]. tmux reads terminal features only when a
// client attaches, so a terminal still attached from an older build gets
// every OSC 8 link as plain text: the terminal's own URL detection then
// stops at the row's end and a wrapped URL opens cut off. detach-client -E
// execs a new client in the same process and terminal, so the user sees one
// redraw. Each pid is re-attached at most once.
func relinkClients(f *lattice.Lattice) int {
	out, err := f.T.Run("list-clients", "-F",
		"#{client_name}\t#{client_pid}\t#{client_termname}\t#{client_termfeatures}\t#{client_session}\t#{client_control_mode}")
	if err != nil || strings.TrimSpace(out) == "" {
		return 0
	}
	done, _ := f.T.Run("show-options", "-gqv", relinkedOption)
	stale := staleLinkClients(out, done)
	if len(stale) == 0 {
		return 0
	}
	sock, _ := f.T.Run("display-message", "-p", "#{socket_path}")
	sock = strings.TrimSpace(sock)
	tm, err := exec.LookPath("tmux")
	if sock == "" || err != nil {
		return 0
	}
	n := 0
	for _, c := range stale {
		cmd := "exec env -u TMUX -u TMUX_PANE " + tools.Quote(tm) + " -u -S " + tools.Quote(sock) +
			" attach-session -t " + tools.Quote("="+c.session)
		if _, err := f.T.Run("detach-client", "-t", c.name, "-E", cmd); err != nil {
			continue
		}
		done = strings.TrimSpace(done + " " + c.pid)
		n++
	}
	f.T.Run("set-option", "-g", relinkedOption, done)
	return n
}

// legacyHooks and legacyKeys are what the lattice up window
// (removed) set on the server. A server started by an older build still has
// them, and its hooks would run `lattice wall`, which is gone, so configure
// takes them off. M-g is not among them: it is the way back to the grid now.
var (
	legacyHooks = []string{"client-resized", "client-attached", "pane-focus-in"}
	legacyKeys  = []string{"M-n", "M-x", "M-X", "M-s", "M-S", "M-c", "M-o", "M-R", "M-P", "M-r", "M-?", "M-w",
		"M-1", "M-2", "M-4", "M-6", "M-9", "M-m"}
)

// tmuxCommands returns the tmux commands configure runs. Pure, so tests can
// check them without tmux.
func tmuxCommands(_ *lattice.Lattice) [][]string {
	set := [][]string{
		{"set-option", "-g", "mouse", "on"},
		{"set-option", "-s", "escape-time", "10"},
		// Synchronized output: tmux paints each update in one go, so
		// VTE/Ptyxis (whose TERM tmux does not know has it) stops showing
		// half-drawn frames. Terminals without it ignore the mode. A fixed
		// index, not -a, so running it again changes nothing.
		{"set-option", "-s", "terminal-features[90]", "xterm*:sync"},
		// OSC 8 hyperlinks: without this tmux keeps the link in the pane
		// but sends the outer terminal plain text, so a URL wrapped across
		// rows is clickable only up to the line break. tmux applies it
		// only at attach; relinkClients re-attaches older clients.
		{"set-option", "-s", "terminal-features[91]", hyperlinkTerms + ":hyperlinks"},
		{"set-option", "-s", "focus-events", "on"},
		{"set-option", "-g", "pane-border-status", "top"},
		{"set-option", "-g", "pane-border-lines", "heavy"},
		{"set-option", "-g", "pane-border-style", "fg=" + theme.Surface1},
		{"set-option", "-g", "pane-active-border-style", "fg=" + theme.Text},
		// A grid pane is named on its border; an agent's pane shows its
		// status glyph, name and status in its status colour. A grid
		// pane's title ends in "…" where the pane is too narrow for it
		// (gridTitleFit).
		{"set-option", "-g", "pane-border-format",
			" #{?#{==:#{@role},grid},#[fg=" + theme.Text + "]#[bold]#{@lattice_grid_name}#[default]#[fg=" + theme.Muted + "] · " + gridTitleFit + "#[default]," +
				"#[fg=#{?@lattice_color,#{@lattice_color},default}]#{@lattice_glyph} #{@lattice_agent} #[fg=" + theme.Muted + "]#{@lattice_status}#[default]} "},
		{"set-option", "-g", "window-style", "fg=" + theme.Overlay2 + ",bg=" + theme.Base},
		{"set-option", "-g", "window-active-style", "fg=" + theme.Text + ",bg=" + theme.Base},
		{"set-option", "-g", "status-style", "fg=" + theme.Text + ",bg=" + theme.Mantle},
		{"set-option", "-g", "message-style", "fg=" + theme.Text + ",bg=" + theme.Surface0},
		{"set-option", "-g", "message-command-style", "fg=" + theme.Text + ",bg=" + theme.Surface0},
		{"set-option", "-g", "mode-style", "fg=" + theme.Base + ",bg=" + theme.Select},
		{"set-option", "-g", "copy-mode-match-style", "fg=" + theme.Base + ",bg=" + theme.Waiting},
		{"set-option", "-g", "copy-mode-current-match-style", "fg=" + theme.Base + ",bg=" + theme.WaitingAlt},
		{"set-option", "-g", "status-left", "#[fg=" + theme.Crust + ",bg=" + theme.Supervisor + ",bold] " + logo.Plain(logo.Line, false)[0] + " #[default] "},
		{"set-option", "-g", "status-left-length", "100"},
		{"set-option", "-g", "window-status-separator", ""},
		{"set-option", "-g", "window-status-format", "#[fg=" + theme.Overlay1 + "] #I #W "},
		{"set-option", "-g", "window-status-current-format", "#[fg=" + theme.Crust + ",bg=" + theme.Select + ",bold] #I #W #[default]"},
		{"bind-key", "-n", "M-Left", "select-pane", "-L"},
		{"bind-key", "-n", "M-Right", "select-pane", "-R"},
		{"bind-key", "-n", "M-Up", "select-pane", "-U"},
		{"bind-key", "-n", "M-Down", "select-pane", "-D"},
		{"bind-key", "-n", "M-z", "resize-pane", "-Z"},
		// tmux's own click on a window name (the old window opened what's new there).
		{"bind-key", "-n", "MouseDown1Status", "switch-client", "-t", "="},
	}
	for _, h := range legacyHooks {
		set = append(set, []string{"set-hook", "-gu", h})
	}
	for _, k := range legacyKeys {
		set = append(set, []string{"unbind-key", "-n", k})
	}
	set = append(set, mouseSelectBindings()...)
	set = append(set, gridBackCommands()...)
	set = append(set, gridMenuStyle()...)
	if cc := hostCopyCommand(); cc != "" {
		set = append(set, []string{"set-option", "-s", "copy-command", cc})
	}
	return set
}

// mouseSelectBindings makes a left-button drag select text for the clipboard
// in every agent pane. tmux's defaults hand the drag to the pane's
// program whenever it asked for the mouse (`#{mouse_any_flag}`), and Claude
// and the dashboard both turn mouse reporting on, so a drag-select produced
// nothing to copy. Dropping the mouse_any_flag test gives the drag to tmux;
// clicks and the wheel still reach the program.
func mouseSelectBindings() [][]string {
	// Selecting in copy-mode already works, so there the drag keeps going to
	// the mode (send-keys -M); the copy-mode table's MouseDragEnd1Pane runs
	// copy-pipe-and-cancel, which pipes through copy-command.
	keep := "if-shell -F '#{pane_in_mode}' 'send-keys -M' "
	// run-shell -d 0.3 leaves the highlight on screen long enough to see.
	grab := func(selection string) string {
		return keep + "'copy-mode -H ; send-keys -X " + selection +
			" ; run-shell -d 0.3 ; send-keys -X copy-pipe-and-cancel'"
	}
	return [][]string{
		{"bind-key", "-n", "MouseDrag1Pane", keep + "'copy-mode -M'"},
		{"bind-key", "-n", "DoubleClick1Pane", "select-pane -t = ; " + grab("select-word")},
		{"bind-key", "-n", "TripleClick1Pane", "select-pane -t = ; " + grab("select-line")},
	}
}

// gridTitleFit is a grid pane's title cut with "…" to what its border
// has room for: the pane's width less its name and the border's own
// dashes and blanks.
const gridTitleFit = "#{=/#{e|-:#{pane_width},#{e|+:#{n:@lattice_grid_name},10}}/…:@lattice_grid_title}"
