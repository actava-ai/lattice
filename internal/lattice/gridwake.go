package lattice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/status"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/tmux"
	"github.com/actava-ai/lattice/internal/trust"
)

// A report wakes the grid's Claude (amended 2026-12-07). A grid's
// console admiral is external, but unlike Claude Desktop its
// Claude runs in a tmux pane on lattice's socket, so a report to its mailbox
// is announced there by the same queue, settle window and Enter guard as
// the main admiral's (wake.go). Quitting that Claude leaves the user's
// shell in the pane, and a wake line carries an agent's words, so nothing
// is pasted unless the pane's own command says Claude is running
// (supervisor.GridClaudeOption) and the prompt box reads as Claude's.

// gridProfile is the profile whose command a grid's left pane runs.
const gridProfile = "claude"

// What keeps a grid's pane from being typed into besides its prompt box
// (AdmiralView.Blocked).
const (
	blockedTmux   = "tmux did not answer"
	blockedShell  = "Claude has quit to the shell"
	blockedMode   = "the pane is in copy mode"
	blockedVisual = "Claude's vim mode is in visual"
	blockedNormal = "Claude's vim mode is not in insert"
)

// Claude Code's vim mode says so under the prompt box while it is in insert
// or visual; in normal mode it draws nothing.
const (
	vimInsert = "-- INSERT --"
	vimVisual = "-- VISUAL"
)

// wakeable reports whether a wake can be typed for box at all: any inbox
// but an external admiral's, and of those a grid's whose Claude pane is up
// with Claude in it. A report that comes after that Claude quit is not
// announced, now or later: that is logged once. When tmux does not answer,
// the wake is queued as usual: delivery reads the pane again before typing.
func (f *Lattice) wakeable(box string) bool {
	if !f.externalBox(box) {
		return true
	}
	p := f.gridPane(mail.AdmiralOf(box))
	if p.id != "" && p.gone {
		f.stalledWake(box, "report not announced: Claude has quit to the shell in the grid's pane; reports are announced again once the grid is reopened", "")
	}
	return p.unknown || p.id != "" && !p.gone
}

// wakeQueued reports whether box has a wake queued or half typed. An
// external admiral's poll stops here when it has none, before any tmux call.
func (f *Lattice) wakeQueued(box string) bool {
	for _, p := range []string{f.wakePath(box), f.typedPath(box)} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// gridPaneState is how the pane of a grid's Claude stands. id is "" when
// there is no such pane. gone says the pane's command has recorded that
// Claude exited and the shell has the pane; a pane with no record at all
// was started by a lattice from before the record, and for it the screen
// alone decides, as it did (gridView). inMode says the pane is in a tmux
// mode (copy mode, which the grid's wheel binding enters, or a tree): keys
// sent to it go to the mode, not to Claude. unknown says tmux did not
// answer, so none of the others is known; tmux saying no server is running
// is an answer: no pane.
type gridPaneState struct {
	id                    string
	gone, inMode, unknown bool
}

// gridPane reads the pane of the Claude beside grid admiral name's dashboard.
func (f *Lattice) gridPane(name string) gridPaneState {
	if _, ok := supervisor.GridSessionOf(name); !ok {
		return gridPaneState{}
	}
	panes, err := f.T.ListPanes("")
	if err != nil {
		return gridPaneState{unknown: !tmux.NoServer(err)}
	}
	pane, err := supervisor.GridConsolePane(f.T, panes, name)
	if err != nil {
		return gridPaneState{unknown: !errors.Is(err, supervisor.ErrNoPane)}
	}
	out, err := f.T.Run("display-message", "-p", "-t", pane, "#{pane_in_mode}\t#{"+supervisor.GridClaudeOption+"}")
	if err != nil {
		return gridPaneState{unknown: true}
	}
	mode, record, _ := strings.Cut(out, "\t")
	return gridPaneState{id: pane, gone: strings.TrimSpace(record) == supervisor.GridClaudeGone, inMode: strings.TrimSpace(mode) != "0"}
}

// gridView reads the pane of a grid's Claude as admiralView reads an
// admiral's, with the claude profile's patterns. A pane whose command says
// Claude has gone, or that is in a tmux mode, is never read as a prompt,
// whatever is drawn on it: the capture shows the screen under the mode, the
// paste would reach Claude and Enter would not. The box counts only when a
// rule closes it (status.Set.InputFramed): a shell prompt that looks like
// Claude's "❯" is the last line on screen. With Claude's vim mode on, the
// box takes text only in insert (vimBlock).
func (f *Lattice) gridView(name string) AdmiralView {
	p := f.gridPane(name)
	switch {
	case p.unknown:
		return AdmiralView{Blocked: blockedTmux}
	case p.id == "":
		return AdmiralView{}
	case p.gone:
		return AdmiralView{Pane: p.id, Blocked: blockedShell}
	case p.inMode:
		return AdmiralView{Pane: p.id, Blocked: blockedMode}
	}
	pane := p.id
	text, err := f.T.Capture(pane, 0)
	if err != nil {
		return AdmiralView{Pane: pane}
	}
	set := gridProfile
	if p, ok := f.Profiles[gridProfile]; ok && p.Patterns != "" {
		set = p.Patterns
	}
	ps := f.Patterns[set]
	st, ok := ps.Detect(text)
	in, box := ps.InputBox(text)
	footer, framed := ps.InputFooter(text)
	// A box with text in it matches none of Claude's idle patterns when its
	// footer names a mode they do not know (bypass permissions): with the
	// box drawn and nothing saying busy, waiting or failed, Claude is at
	// its prompt. That is what lets a line lattice left in the box be
	// submitted later (resubmitTyped).
	idle := ok && st == status.Idle || !ok && box && framed
	v := AdmiralView{Pane: pane, Idle: idle, Box: box && framed, Input: in}
	if v.Idle && v.Box && v.Input == "" {
		if why := f.vimBlock(name, footer); why != "" {
			return AdmiralView{Pane: pane, Blocked: why}
		}
	}
	return v
}

// vimBlock says why Claude's vim mode keeps a line from being typed into
// an otherwise empty, idle box, "" when it does not. Visual never takes
// text. Normal mode draws nothing, so the screen cannot tell it from vim
// mode being off: when the user's Claude settings turn vim mode on, the box
// is typed into only while it shows insert.
func (f *Lattice) vimBlock(name string, footer []string) string {
	insert := false
	for _, l := range footer {
		if strings.Contains(l, vimVisual) {
			return blockedVisual
		}
		insert = insert || strings.Contains(l, vimInsert)
	}
	if !insert && f.claudeVim(filepath.Join(f.Home, name)) {
		return blockedNormal
	}
	return ""
}

// vimSeen remembers, per workspace, what Claude's settings files said and
// what they looked like then: the Enter guard reads the pane many times a
// second, and Claude's config file can be megabytes.
type vimSeen struct {
	mu   sync.Mutex
	seen map[string]vimAnswer
}

type vimAnswer struct {
	files string // each file's time and size when read
	on    bool
}

// claudeVim reports whether a Claude Code started in dir, a grid's
// workspace, has vim mode on, from Claude's own settings files
// (trust.ClaudeEditorMode). They are read again only when one has changed.
func (f *Lattice) claudeVim(dir string) bool {
	if f.ClaudeVim != nil {
		return f.ClaudeVim(dir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false // no home, no settings to read: Claude's default is not vim
	}
	var files strings.Builder
	for _, p := range trust.ClaudeEditorFiles(home, os.Getenv, dir) {
		if st, err := os.Stat(p); err == nil {
			fmt.Fprintf(&files, "%s %d %d\n", p, st.ModTime().UnixNano(), st.Size())
		}
	}
	f.vim.mu.Lock()
	defer f.vim.mu.Unlock()
	if a, ok := f.vim.seen[dir]; ok && a.files == files.String() {
		return a.on
	}
	if f.vim.seen == nil {
		f.vim.seen = map[string]vimAnswer{}
	}
	a := vimAnswer{files: files.String(), on: trust.ClaudeEditorMode(home, os.Getenv, dir) == "vim"}
	f.vim.seen[dir] = a
	return a.on
}

// gridWakeNames is how many senders a grid's wake line names.
const gridWakeNames = 5

// wakeLine is the line typed for a batch of queued wakes in box, "" when
// there is nothing to announce. A grid's Claude is the user's own, with
// every permission, and what is typed into it is a turn from the user: its
// line holds nothing a unit's agent wrote, and nothing the queue file says
// but which reports to look up.
func (f *Lattice) wakeLine(box string, es []wakeEntry) string {
	if !f.externalBox(box) {
		return wakeLineTo(box, es)
	}
	ids := map[string]bool{}
	for _, e := range es {
		ids[e.id] = true
	}
	var ms []mail.Msg
	for _, m := range f.Mail().Peek(box) {
		if ids[m.ID] {
			ms = append(ms, m)
		}
	}
	return gridWakeLine(ms)
}

// gridWakeLine is fixed words, a count, and who sent which states, taken
// from the unread reports themselves: "[lattice] 2 reports (campaign-sweep:
// progress, blocked): call lattice_reports". A sender is the name the
// mailbox filed the report under; a state is one of mail.ReportStates, and
// anything else reads "message", so a sender has at most five. "" for none.
func gridWakeLine(ms []mail.Msg) string {
	if len(ms) == 0 {
		return ""
	}
	var order []string
	states := map[string][]string{}
	for _, m := range ms {
		from := wakeWord(m.From)
		state, _, _ := strings.Cut(m.Text, ":")
		if !mail.ValidState(state) {
			state = "message"
		}
		if _, ok := states[from]; !ok {
			order = append(order, from)
		}
		if !slices.Contains(states[from], state) {
			states[from] = append(states[from], state)
		}
	}
	var parts []string
	for i, from := range order {
		if i == gridWakeNames {
			parts = append(parts, fmt.Sprintf("%d more", len(order)-i))
			break
		}
		parts = append(parts, from+": "+strings.Join(states[from], ", "))
	}
	what := "report"
	if len(ms) != 1 {
		what += "s"
	}
	return fmt.Sprintf("[lattice] %d %s (%s): call lattice_reports", len(ms), what, strings.Join(parts, "; "))
}

// wakeWord keeps of a sender's name only what a name is made of (letters,
// digits, "-", "_", "."), at most 40 of them.
func wakeWord(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() == 40 {
			break
		}
		if r == '-' || r == '_' || r == '.' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "?"
	}
	return b.String()
}

// wakeMoved queues a wake for each report copy handed to another admiral's
// box and delivers each box's queue once: the grids that got the main
// admiral's reports hear of them as of their own (relayMain).
func (f *Lattice) wakeMoved(moved []mail.Msg) {
	var boxes []string
	woken := map[string]bool{}
	for _, m := range moved {
		ok, seen := woken[m.To]
		if !seen {
			ok = f.wakeable(m.To)
			woken[m.To] = ok
			if ok {
				boxes = append(boxes, m.To)
			}
		}
		if !ok {
			continue
		}
		state, text, _ := strings.Cut(m.Text, ": ")
		f.queueWake(m.To, wakeEntry{id: m.ID, from: m.From, state: state, line: ReportLineTo(m.To, m.From, state, mail.FoldSummary(text))})
	}
	for _, box := range boxes {
		f.DeliverWakeTo(box)
	}
}
