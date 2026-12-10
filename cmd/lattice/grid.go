package main

// lattice grid: the user's own Claude Code beside a
// live dashboard of their remote campaigns on Modal, Daytona or E2B, in a tmux session of
// its own on lattice's server. The left pane is plain `claude` in lattice's
// grid workspace, whose project config adds the lattice MCP server as a
// console admiral: the user's settings, tools, MCP servers, sessions
// (/resume, /clear) and keys work as they do outside lattice, and lattice types
// only the line that says reports came into it (internal/lattice
// gridwake.go). Each `lattice grid` opens a grid of its own
// (grid_instance.go). Like `claude`, it starts afresh: a new Claude session and a new
// dashboard; `lattice grid --resume` comes back to a grid as it was, as
// `claude -c` does. Quitting Claude leaves a shell
// there (claude -c, claude -r). The local lattice of lattice up is not touched.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/tmux"
	"github.com/actava-ai/lattice/internal/tools"
)

const (
	// gridSession is grid 1's tmux session and the prefix of the others'
	// (lattice-grid-<name>).
	gridSession = supervisor.GridSession
	// gridRole marks both panes; gridNameOpt tells them apart and names
	// them on the border with gridTitleOpt.
	gridRole     = supervisor.GridRole
	gridNameOpt  = supervisor.GridPaneOption
	gridTitleOpt = "@lattice_grid_title"
	consoleName  = supervisor.GridConsole
	dashName     = "dashboard"
	// gridAdmiral is grid 1's console admiral (the others' are
	// grid-<name>): the campaigns its Claude starts report to its mailbox.
	gridAdmiral = supervisor.GridAdmiral
	// gridFollow is the dashboard: every campaign, following the running one.
	gridFollow = "home"
)

const gridUsage = `usage: lattice grid [campaign-id | --pool NAME] [--name NAME | -n NAME] [--resume | -r] [--no-attach]
       lattice grid --list
  your own Claude Code beside a live dashboard of your remote campaigns on Modal, Daytona or E2B. The
  dashboard opens a campaign as it starts (Esc: all campaigns, Enter: open one); with an
  id it opens that campaign, with --pool a pool's agents. Each lattice grid opens a new
  grid (1, 2, ...): two terminals are two grids, each with its own Claude, dashboard and
  campaign reports, over the same campaigns. --name opens or reopens the grid of that
  name; --list shows the grids that are up. Like claude, it starts afresh: a new Claude
  session (/resume in it finds the old ones) and a new dashboard. --resume (-r) comes
  back to a grid as you left it: the one named, else the one used last. Quitting Claude
  leaves a shell (claude -c resumes). Lattice tells the grid's Claude when a campaign
  reports; once you have quit that Claude, reports are announced again only after you
  reopen the grid (lattice grid --name NAME)`

// gridExample is the example a misused lattice grid shows.
const gridExample = "lattice grid sweep --name second   (a second grid, open on campaign sweep)"

// gridWhy says what was wrong with the words lattice grid could not place.
func gridWhy(args []string) string {
	if args[len(args)-1] == "--pool" {
		return "--pool needs the pool's name"
	}
	return fmt.Sprintf("give one campaign id or --pool NAME, not %q", strings.Join(args, " "))
}

func cmdGrid(f *lattice.Lattice, args []string) error {
	if len(args) >= 3 && args[0] == "--pane" {
		return gridPane(f, args[1], args[2])
	}
	oldGridHint()
	args, noAttach := cutFlag(args, "--no-attach")
	args, resume := cutFlag(args, "--resume")
	args, r := cutFlag(args, "-r")
	resume = resume || r
	args, list := cutFlag(args, "--list")
	if list {
		printGrids(f.T, f.Home)
		return nil
	}
	args, gname, err := cutValue(args, "--name", "-n")
	if err != nil {
		return fmt.Errorf("grid: %w\n%s\nexample: %s", err, gridUsage, gridExample)
	}
	kind, name := gridFollow, "-"
	switch {
	case len(args) == 2 && args[0] == "--pool":
		kind, name = "pool", args[1]
		p, err := prefs.Load()
		if err != nil {
			return err
		}
		if _, err := p.Pool(name); err != nil {
			return err
		}
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"):
		name = args[0]
		if _, _, err := campaign.Load(logx.Home(), name); err != nil {
			return err
		}
	case len(args) == 0:
	default:
		return flagMisuse("grid", gridUsage, gridExample, gridWhy(args), args)
	}
	g, err := pickGrid(gridsUp(f.T), gname, resume)
	if err != nil {
		return err
	}
	dir, err := gridWorkspace(f, g)
	if err != nil {
		return err
	}
	configure(f)    // keys, mouse and the border format that names the panes
	startWatcher(f) // keeps local agents' status, reports and wakes live
	dash := tools.ShellCommand([]string{f.Exe, "grid", "--pane", kind, name})
	// Afresh, as `claude` starts: both panes restart (the old conversation
	// stays in Claude's /resume). --resume keeps them, unless a campaign or
	// pool was named for the dashboard to show.
	restart := gridOpen{dash: !resume || len(args) > 0, console: !resume}
	if err := openGrid(f.T, g, consoleCmd(f), dash, dir, restart); err != nil {
		return err
	}
	if noAttach || !term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Printf("lattice grid %s is up. attach with: tmux -L %s attach -t %s\n", g.name, lattice.Socket, g.session())
		return nil
	}
	if os.Getenv("TMUX") != "" {
		return attachTmux("switch-client", "-t", g.session())
	}
	return attachTmux("attach-session", "-t", g.session())
}

// consoleCmd is the left pane: the user's claude (the command of lattice's
// claude profile, without the profile's arguments: this is the user's own
// session, not an agent's), then their shell, so quitting Claude is like
// quitting it in any terminal. CLAUDECODE goes, in case lattice's tmux
// server was started from inside Claude Code: Claude refuses to nest. It
// bypasses permissions, as the admiral and every campaign cell do (the
// user's choice, 2026-11-30); Shift+Tab still changes the mode in session.
//
// The command says on its own pane whether Claude is there
// (supervisor.GridClaudeOption): up before Claude starts, gone once it has
// exited, before the shell takes over. A report's wake line is pasted only
// while it says up, so never at the shell's prompt (amended).
func consoleCmd(f *lattice.Lattice) string {
	claude := "claude"
	if p, ok := f.Profiles["claude"]; ok && p.Command != "" {
		claude = p.Command
	}
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	socket := lattice.Socket
	if f.T != nil {
		socket = f.T.Socket
	}
	mark := func(state string) string {
		return tools.Quote(tmuxPath()) + " -L " + tools.Quote(socket) + ` set-option -p -t "$TMUX_PANE" ` + supervisor.GridClaudeOption + " " + state + " 2>/dev/null"
	}
	return mark(supervisor.GridClaudeUp) + "; env -u CLAUDECODE " + tools.Quote(claude) + " --permission-mode bypassPermissions; " +
		mark(supervisor.GridClaudeGone) + "; exec " + tools.Quote(sh) + " -l"
}

// tmuxPath is tmux by its absolute path when lattice finds it: a pane's
// PATH need not hold the tmux lattice itself runs.
func tmuxPath() string {
	if p, err := exec.LookPath("tmux"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return "tmux"
}

// gridPanes finds the console and the dashboard of the grid session. A
// dashboard that died is restarted where it is: it keeps its pane on exit
// so whatever it printed last stays readable until then.
func gridPanes(t *tmux.Client, g gridInst) (console, dash string) {
	panes, _ := t.ListPanes("")
	for _, p := range panes {
		if p.Session != g.session() || p.Role != gridRole {
			continue
		}
		name := t.PaneOption(p.ID, gridNameOpt)
		if p.Dead {
			if name == dashName {
				if _, err := t.Run("respawn-pane", "-t", p.ID); err == nil {
					dash = p.ID
				}
			}
			continue
		}
		switch name {
		case consoleName:
			console = p.ID
		case dashName:
			dash = p.ID
		}
	}
	return console, dash
}

// gridOpen says which panes that are up openGrid starts afresh.
type gridOpen struct {
	dash    bool // the dashboard, on dash
	console bool // Claude, in a new session (lattice grid without --resume)
}

// openGrid makes the grid session whole: a Claude pane on the left and the
// dashboard on the right. Panes that are up stay as they are, Claude with
// its session, unless restart names them.
func openGrid(t *tmux.Client, g gridInst, console, dash, dir string, restart gridOpen) error {
	session := g.session()
	if !t.HasSession(session) {
		out, err := t.Run("new-session", "-d", "-s", session, "-n", "grid", "-x", "200", "-y", "50",
			"-c", dir, "-P", "-F", "#{pane_id}", console)
		if err != nil {
			return fmt.Errorf("grid: %w", err)
		}
		markGridPane(t, strings.TrimSpace(out), consoleName, "your Claude Code · "+homeTilde(dir)+" · lattice tools on")
	}
	cPane, dPane := gridPanes(t, g)
	if cPane != "" && restart.console {
		if _, err := t.Run("respawn-pane", "-k", "-c", dir, "-t", cPane, console); err != nil {
			return fmt.Errorf("grid: %w", err)
		}
	}
	if cPane == "" {
		target := session + ":"
		args := []string{"split-window", "-h", "-b", "-l", "55%", "-c", dir, "-P", "-F", "#{pane_id}"}
		if dPane != "" {
			target = dPane
		} else {
			args = []string{"new-window", "-n", "grid", "-c", dir, "-P", "-F", "#{pane_id}"}
		}
		out, err := t.Run(append(append(args, "-t", target), console)...)
		if err != nil {
			return fmt.Errorf("grid: %w", err)
		}
		cPane = strings.TrimSpace(out)
		markGridPane(t, cPane, consoleName, "your Claude Code · "+homeTilde(dir)+" · lattice tools on")
	}
	switch {
	case dPane == "":
		out, err := t.Run("split-window", "-d", "-h", "-l", "45%", "-t", cPane, "-P", "-F", "#{pane_id}", dash)
		if err != nil {
			return fmt.Errorf("grid: %w", err)
		}
		dPane = strings.TrimSpace(out)
		markGridPane(t, dPane, dashName, "this session: local agents and campaigns")
		t.SetPaneOption(dPane, "remain-on-exit", "on")
	case restart.dash:
		if _, err := t.Run("respawn-pane", "-k", "-t", dPane, dash); err != nil {
			return fmt.Errorf("grid: %w", err)
		}
	}
	t.Run("set-option", "-t", session, "status-left", " lattice grid "+g.name+" ")
	gridKeys(t, session)
	gridExit(t, g)
	t.Run("select-pane", "-t", cPane)
	return nil
}

// gridKeyTable is the grid session's own key table (tmux key-table): the
// lattice wall keys of the root table (Alt-s, Alt-x, Alt-n, Alt-P …) would act
// on the main lattice from here and take Alt keys from Claude Code, so the
// grid has only pane switching, zoom and the mouse; every other key goes
// to the pane. The prefix key works as anywhere.
const gridKeyTable = "latticegrid"

// gridBinds are the grid's key table. The mouse ones hand clicks and the
// wheel to the pane under the pointer, so the dashboard's own mouse
// gets them. A drag copies where the app takes no mouse
// and always in the dashboard, which takes presses only and would drop it.
var gridBinds = [][]string{
	{"M-Left", "select-pane", "-L"},
	{"M-Right", "select-pane", "-R"},
	{"M-Up", "select-pane", "-U"},
	{"M-Down", "select-pane", "-D"},
	{"M-z", "resize-pane", "-Z"},
	{"MouseDown1Pane", "select-pane", "-t", "=", "\\;", "send-keys", "-M"},
	{"MouseDrag1Border", "resize-pane", "-M"},
	{"MouseDrag1Pane", "if-shell", "-F", "#{||:#{pane_in_mode},#{&&:#{mouse_any_flag},#{!=:#{" + gridNameOpt + "}," + dashName + "}}}", "send-keys -M", "copy-mode -M"},
	{"WheelUpPane", "if-shell", "-F", "#{||:#{alternate_on},#{pane_in_mode},#{mouse_any_flag}}", "send-keys -M", "copy-mode -e"},
	{"WheelDownPane", "send-keys", "-M"},
}

func gridKeys(t *tmux.Client, session string) {
	for _, b := range gridBinds {
		t.Run(append([]string{"bind-key", "-T", gridKeyTable, b[0]}, b[1:]...)...)
	}
	t.Run("set-option", "-t", session, "key-table", gridKeyTable)
}

func markGridPane(t *tmux.Client, pane, name, title string) {
	t.SetPaneOption(pane, "@role", gridRole)
	t.SetPaneOption(pane, gridNameOpt, name)
	t.SetPaneOption(pane, gridTitleOpt, title)
}

func homeTilde(p string) string {
	if h, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, h+"/") {
		return "~" + p[len(h):]
	}
	return p
}

// gridPane is the dashboard's process. In a grid q asks, as Alt-q does,
// whether to close it (gridQuit), so the view ends by itself only
// when it fails; it then starts again on all campaigns, so the pane beside
// Claude is never blank.
func gridPane(f *lattice.Lattice, kind, name string) error {
	ctx := signalContext()
	since := time.Now() // the session's start: a restart keeps it
	opts := gridview.Options{OnQuit: gridQuit(f.T)}
	return keepView(ctx, 2*time.Second, kind, name, func(kind, name string) error {
		return gridDashboard(ctx, f, kind, name, since, opts)
	})
}

// maxViewPause caps keepView's pause, which doubles with each failure in a
// row, so a view that always fails writes to the log at most once a minute.
const maxViewPause = time.Minute

// keepView runs the dashboard until it ends without an error or ctx ends,
// starting it again after pause (so a crash cannot spin) when it fails.
// The pause doubles with each failure in a row, up to maxViewPause.
func keepView(ctx context.Context, pause time.Duration, kind, name string, run func(kind, name string) error) error {
	for {
		err := run(kind, name)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return nil //nolint:nilerr // the pane is closing, which ended its view: not a failure
		}
		fmt.Fprintf(os.Stderr, "\n  lattice grid: %v\n  Starting the dashboard again…\n", err)
		logx.For("grid").Error("dashboard failed; restarting", "err", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
		pause = min(2*pause, maxViewPause)
		kind, name = gridFollow, "-"
	}
}

// gridDashboard runs the dashboard's view once: a pool's agents, or the
// session's campaigns (following one, or the one named).
func gridDashboard(ctx context.Context, f *lattice.Lattice, kind, name string, since time.Time, opts gridview.Options) error {
	if kind == "pool" {
		c, err := openPool(ctx, name)
		if err != nil {
			return fmt.Errorf("pool %s: %w", name, err)
		}
		defer c.Close()
		if _, err := upQuiet(ctx, c); err != nil { // the dashboard's pane draws no spinner
			return fmt.Errorf("pool %s: %w", name, err)
		}
		return gridview.Run(ctx, &poolSource{c: c}, opts)
	}
	src := &homeSource{home: logx.Home(), f: f, since: since}
	if kind == "campaign" || (kind == gridFollow && name != "-" && name != "") {
		src.first, src.named = name, name
	}
	return gridview.Run(ctx, src, opts)
}

// signalContext ends when the pane is closed or interrupted.
func signalContext() context.Context {
	ctx, _ := signal.NotifyContext(context.Background(), syscall.SIGHUP, syscall.SIGTERM, os.Interrupt)
	return ctx
}
