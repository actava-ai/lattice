package main

// Grid instances: every `lattice grid` opens a grid of its own, so
// two terminals are two grids, each with its own tmux session, Claude
// workspace and console admiral (its mailbox), over the same lattice home.
// Grid 1 keeps the names the single grid had (session lattice-grid,
// workspace ~/.lattice/grid, admiral grid), so an existing grid, its Claude
// sessions and its campaign reports stay where they were.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/termui"
	"github.com/actava-ai/lattice/internal/tmux"
)

// gridFirst is the grid that has the names of the single grid of an older build.
const gridFirst = "1"

// gridNameRe: tmux session names take no '.' or ':', and grid-<name> must
// stay a valid admiral name (32 at most).
var gridNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,23}$`)

// gridInst is one grid, by name.
type gridInst struct{ name string }

func (g gridInst) first() bool { return g.name == gridFirst }

// session is the grid's tmux session on lattice's server.
func (g gridInst) session() string {
	if g.first() {
		return gridSession
	}
	return gridSession + "-" + g.name
}

// dir is the workspace its Claude runs in.
func (g gridInst) dir(home string) string {
	if g.first() {
		return filepath.Join(home, "grid")
	}
	return filepath.Join(home, "grid-"+g.name)
}

// admiral is its console admiral: the campaigns its Claude starts report
// to this mailbox.
func (g gridInst) admiral() string {
	if g.first() {
		return gridAdmiral
	}
	return gridAdmiral + "-" + g.name
}

// gridOf is the grid a tmux session belongs to, if it is one.
func gridOf(session string) (gridInst, bool) {
	if session == gridSession {
		return gridInst{gridFirst}, true
	}
	name, ok := strings.CutPrefix(session, gridSession+"-")
	if !ok || !gridNameRe.MatchString(name) {
		return gridInst{}, false
	}
	return gridInst{name}, true
}

// gridUp is a grid whose session is up, with when it was last used.
type gridUp struct {
	gridInst
	active time.Time
}

// gridsUp lists the grids whose sessions are up on t's server, most
// recently used first.
func gridsUp(t *tmux.Client) []gridUp {
	out, err := t.Run("list-sessions", "-F", "#{session_name}\t#{session_activity}")
	if err != nil {
		return nil // no server: no grid is up
	}
	var up []gridUp
	for line := range strings.SplitSeq(out, "\n") {
		name, at, _ := strings.Cut(line, "\t")
		g, ok := gridOf(name)
		if !ok {
			continue
		}
		sec, _ := strconv.ParseInt(at, 10, 64)
		up = append(up, gridUp{g, time.Unix(sec, 0)})
	}
	slices.SortStableFunc(up, func(a, b gridUp) int { return b.active.Compare(a.active) })
	return up
}

// gridAdmiralHere is the console admiral of the grid this command runs in,
// "" outside one: a campaign the grid's Claude starts from its shell reports
// to that grid, as one started with lattice_pool run does.
func gridAdmiralHere() string {
	t := tmux.New(lattice.Socket)
	return gridAdmiralOf(os.Getenv("TMUX_PANE"), os.Getenv("TMUX"), t.SocketPath, func(pane string) string {
		s, _ := t.Run("display-message", "-p", "-t", pane, "#{session_name}")
		return s
	})
}

// gridAdmiralOf is gridAdmiralHere with tmux stubbed: pane and tmuxEnv are
// $TMUX_PANE and $TMUX, socket lattice's socket path, session the session of
// a pane.
func gridAdmiralOf(pane, tmuxEnv string, socket func() string, session func(pane string) string) string {
	if pane == "" {
		return ""
	}
	if sock, _, _ := strings.Cut(tmuxEnv, ","); sock == "" || sock != socket() {
		return ""
	}
	g, ok := gridOf(strings.TrimSpace(session(pane)))
	if !ok {
		return ""
	}
	return g.admiral()
}

// gridClaudeHere is what the pane this command runs in says about its
// Claude (supervisor.GridClaudeOption): up for the Claude `lattice grid`
// started there, gone for one started by hand in the shell it left, "" in
// any other pane and outside lattice's tmux server.
func gridClaudeHere(f *lattice.Lattice) string {
	return gridClaudeOf(os.Getenv("TMUX_PANE"), os.Getenv("TMUX"), f.T.SocketPath, f.T.PaneOption)
}

// gridClaudeOf is gridClaudeHere with tmux stubbed, as gridAdmiralOf.
func gridClaudeOf(pane, tmuxEnv string, socket func() string, opt func(pane, key string) string) string {
	if pane == "" {
		return ""
	}
	if sock, _, _ := strings.Cut(tmuxEnv, ","); sock == "" || sock != socket() {
		return ""
	}
	return opt(pane, supervisor.GridClaudeOption)
}

// anyGridUp reports whether some grid's session is up.
func anyGridUp(t *tmux.Client) bool { return len(gridsUp(t)) > 0 }

// pickGrid is the grid `lattice grid` opens: the one named; with --resume
// and no name, the grid used last (grid 1 when none is up); otherwise a
// new one, the lowest number no grid that is up has.
func pickGrid(up []gridUp, name string, resume bool) (gridInst, error) {
	switch {
	case name != "":
		if !gridNameRe.MatchString(name) {
			return gridInst{}, fmt.Errorf("bad grid name %q: letters, digits, - and _, up to 24", name)
		}
		return gridInst{name}, nil
	case resume && len(up) > 0:
		return up[0].gridInst, nil
	case resume:
		return gridInst{gridFirst}, nil
	}
	for n := 1; ; n++ {
		g := gridInst{strconv.Itoa(n)}
		if !slices.ContainsFunc(up, func(u gridUp) bool { return u.name == g.name }) {
			return g, nil
		}
	}
}

// cutValue removes "flag value" (or "flag=value") from args for any of
// names and returns the value.
func cutValue(args []string, names ...string) ([]string, string, error) {
	var out []string
	val := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		hit := false
		for _, n := range names {
			if v, ok := strings.CutPrefix(a, n+"="); ok {
				val, hit = v, true
			} else if a == n {
				if i+1 >= len(args) {
					return nil, "", fmt.Errorf("%s needs a value", n)
				}
				val, hit = args[i+1], true
				i++
			}
		}
		if !hit {
			out = append(out, a)
		}
	}
	if val == "" && len(out) != len(args) {
		return nil, "", errors.New("empty grid name")
	}
	return out, val, nil
}

// printGrids is `lattice grid --list`.
func printGrids(t *tmux.Client, home string) {
	up := gridsUp(t)
	o := termui.New(os.Stdout)
	switch {
	case len(up) == 0 && o.Rich:
		fmt.Println("No grid is up. Open one: " + o.Accent("lattice grid"))
		return
	case len(up) == 0:
		fmt.Println("no grid is up. lattice grid opens one.")
		return
	case o.Rich:
		tb := termui.Table{Cols: []termui.Column{{Head: "grid"}, {Head: "session"}, {Head: "used", Right: true}, {Head: "workspace", Flex: true}}}
		for _, g := range up {
			tb.Rows = append(tb.Rows, []string{g.name, g.session(), time.Since(g.active).Round(time.Second).String() + " ago", homeTilde(g.dir(home))})
		}
		fmt.Print(o.Render(tb))
		fmt.Println("\n" + o.Dim("lattice grid --name NAME -r goes back to one as it is."))
		return
	}
	fmt.Printf("%-10s %-22s %-10s %s\n", "GRID", "SESSION", "USED", "WORKSPACE")
	for _, g := range up {
		fmt.Printf("%-10s %-22s %-10s %s\n", g.name, g.session(), time.Since(g.active).Round(time.Second).String()+" ago", homeTilde(g.dir(home)))
	}
	fmt.Println("\nlattice grid --name NAME -r goes back to one as it is.")
}
