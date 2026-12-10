package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/fake"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/status"
	"github.com/actava-ai/lattice/internal/team"
	"github.com/actava-ai/lattice/internal/termui"
	"github.com/actava-ai/lattice/internal/theme"
	"github.com/actava-ai/lattice/internal/tools"
)

// loadTheme applies [defaults] theme from config.toml, once, before anything
// renders. An unknown name stops lattice; a config file that does not
// parse is left to the command that needs it to report.
func loadTheme() error {
	p, err := prefs.Load()
	if err != nil {
		return nil //nolint:nilerr // a config that does not parse is reported by the command that needs it
	}
	return theme.Load(p.Theme())
}

// openLattice is lattice.Open; tests point it at a throwaway socket.
var openLattice = lattice.Open

func run(args []string) error {
	lastFlags = nil
	if err := loadTheme(); err != nil {
		return err
	}
	if len(args) == 0 {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errNoCommand // a script that runs plain lattice gets a hint, not a tmux session
		}
		args = []string{"grid"} // the main entry
	}
	cmd, rest := args[0], args[1:]
	switch {
	case cmd == "fakeagent":
		if code := fake.Main(rest, os.Stdin, os.Stdout, os.Stderr); code != 0 {
			os.Exit(code)
		}
		return nil
	case cmd == "help" || isHelpFlag(cmd):
		return cmdHelp(rest)
	case groupHelp(os.Stdout, cmd, rest):
		return nil
	case !knownCommand(cmd): // a typo opens nothing
		return unknownCommand(cmd)
	case helpFirst(rest):
		return showCmdHelp(cmd)
	}
	if h := statelessCmds[cmd]; h != nil {
		return flagOutcome(cmd, h(rest))
	}
	if h := extCmds[cmd]; h != nil {
		return h(rest)
	}
	if cmd == "grid" {
		if open, err := gridSetup(rest); err != nil || !open {
			return err
		}
	}
	return flagOutcome(cmd, runLatticeCmd(cmd, rest))
}

// knownCommand reports a command run can dispatch.
func knownCommand(cmd string) bool {
	return statelessCmds[cmd] != nil || extCmds[cmd] != nil || latticeCmds[cmd] != nil
}

// runLatticeCmd runs a command on an open lattice.
func runLatticeCmd(cmd string, rest []string) error {
	f, err := openLattice()
	if err != nil {
		return err
	}
	name := cmd
	if err := leaderScope(f, name, rest); err != nil {
		return err
	}
	if err := extBefore(f.Home, name); err != nil {
		return err
	}
	if h := latticeCmds[name]; h != nil {
		return h(f, rest)
	}
	return fmt.Errorf("unknown command %q", cmd) // run checked it; unknownCommand here would be an initialization cycle
}

// statelessCmds need no lattice state or tmux; run tries them before it opens
// the lattice.
var statelessCmds = map[string]func(args []string) error{
	"playbook":  cmdPlaybook,
	"rule":      cmdRule,
	"touching":  cmdTouching,
	"exec":      cmdExec,
	"adr":       cmdADR,
	"design":    cmdDesign,
	"stats":     cmdStats,
	"merge":     cmdMerge,
	"graph":     cmdGraph,
	"acp-host":  cmdACPHost,
	"pool":      cmdPool,
	"campaign":  cmdCampaign,
	"accounts":  cmdAccounts,
	"pod":       cmdPod,
	"version":   cmdVersion,
	"--version": cmdVersion,
	"doctor":    cmdDoctor,
	"setup":     cmdSetup,
}

// latticeCmds run on an open lattice, keyed by commandName.
var latticeCmds = map[string]func(f *lattice.Lattice, args []string) error{
	"spawn":     cmdSpawn,
	"adopt":     cmdAdopt,
	"sessions":  cmdSessions,
	"ls":        cmdLs,
	"spend":     cmdSpend,
	"worktrees": cmdWorktrees,
	"branches":  cmdBranches,
	"info":      cmdInfo,
	"send":      cmdSend,
	"peek":      cmdPeek,
	"close":     cmdClose,
	"kill":      cmdClose, // hidden alias
	"park":      cmdPark,
	"wake":      cmdWake,
	"takeover":  cmdTakeover,
	"team":      cmdTeam,
	"mcp":       cmdMCP,
	"connect":   cmdConnect,
	"mail":      cmdMail,
	"access":    cmdAccess,
	"report":    cmdReport,
	"reports":   cmdReports,
	"wait":      cmdWait,
	"models":    cmdModels,
	"config":    cmdConfig,
	"profiles":  cmdProfiles,
	"note":      cmdNote,
	"grid":      cmdGrid,
	"snap":      cmdSnap,
	"watch":     cmdWatch,
	"hook":      cmdHook,
}

func cmdInfo(f *lattice.Lattice, rest []string) error {
	if len(rest) != 1 {
		return fmt.Errorf("usage: lattice info <name>")
	}
	out, err := f.Info(rest[0])
	if err != nil {
		return err
	}
	if o := termui.New(os.Stdout); o.Rich {
		writeInfoRich(os.Stdout, o, out)
		return nil
	}
	fmt.Println(out)
	return nil
}

func cmdSend(f *lattice.Lattice, rest []string) error {
	flags := map[string]bool{}
	for len(rest) > 0 && slices.Contains([]string{"--force", "--resume", "--now", "--queue"}, rest[0]) {
		flags[rest[0]] = true
		rest = rest[1:]
	}
	force, resume, now, queue := flags["--force"], flags["--resume"], flags["--now"], flags["--queue"]
	if now && len(rest) == 1 && !queue { // flush the held prompts only
		return f.SendNow(rest[0], "")
	}
	if len(rest) < 2 || (now && queue) {
		return fmt.Errorf("%s", sendUsage)
	}
	text := strings.Join(rest[1:], " ")
	if err := f.ClosedError(rest[0], "use lattice send --resume"); err != nil {
		if !resume {
			return err
		}
		_, held, err := f.Resume(rest[0], text)
		if err != nil {
			return err
		}
		if held {
			fmt.Println("resumed " + rest[0] + ": " + lattice.HeldNote(rest[0]))
		}
		return nil
	}
	if r, code := f.SendBlock(rest[0], true); r != "" && !force {
		f.Intervene(rest[0], board.KindSendRefused, code)
		return fmt.Errorf("not sent: %s; lattice send --force types it anyway", r)
	}
	d, err := f.Deliver(rest[0], text, now, queue)
	if err != nil || now {
		return err
	}
	note := lattice.DeliveryNote(rest[0], d)
	confirm(note, capital(note))
	return nil
}

const sendUsage = `usage: lattice send [--force] [--resume] [--now|--queue] <name> "text"`

func cmdClose(f *lattice.Lattice, rest []string) error {
	squad := false
	if n := len(rest); n > 0 && rest[n-1] == "--squad" {
		squad, rest = true, rest[:n-1]
	}
	if len(rest) != 1 {
		return fmt.Errorf("usage: lattice close <name> [--squad]")
	}
	if squad {
		bad := 0
		for _, r := range f.SquadCloseAll(rest[0]) {
			if r.OK {
				n := ""
				if r.Note != "" {
					n = ". " + r.Note
				}
				fmt.Println("closed " + r.Agent + n)
				continue
			}
			bad++
			fmt.Fprintln(os.Stderr, r.Agent+": "+r.Note)
		}
		if bad > 0 {
			return fmt.Errorf("%d squad agent(s) not closed", bad)
		}
	} else if note := lattice.SquadNote(rest[0], f.Squad(rest[0])); note != "" {
		fmt.Println(note)
	}
	if err := f.Close(rest[0]); err != nil {
		return err
	}
	confirm("", "Closed "+rest[0])
	return nil
}

func cmdPark(f *lattice.Lattice, rest []string) error {
	if len(rest) != 1 {
		return fmt.Errorf("usage: lattice park <name>")
	}
	if err := f.Park(rest[0], ""); err != nil {
		return err
	}
	note := fmt.Sprintf("parked %s · lattice wake %s resumes it", rest[0], rest[0])
	confirm(note, capital(note))
	return nil
}

func cmdWake(f *lattice.Lattice, rest []string) error {
	force := false
	if n := len(rest); n > 0 && rest[n-1] == "--force" {
		force, rest = true, rest[:n-1]
	}
	if len(rest) != 1 {
		return fmt.Errorf("usage: lattice wake <name> [--force]")
	}
	ag, err := f.Wake(rest[0], force)
	if err != nil {
		return err
	}
	confirm(fmt.Sprintf("woke %s (%s) session %s in %s pane %s", ag.Name, ag.Profile, ag.SessionID, ag.Dir, ag.PaneID),
		fmt.Sprintf("Woke %s (%s) in %s · pane %s", ag.Name, ag.Profile, homeTilde(ag.Dir), ag.PaneID))
	return nil
}

func cmdProfiles(f *lattice.Lattice, _ []string) error {
	for _, n := range tools.Names(f.Profiles) {
		p := f.Profiles[n]
		argv, _ := p.Argv(tools.Vars{Lattice: "lattice", Name: "<name>", ID: "<id>", PeerMCP: "<peer-mcp>", PeerMCPClaude: "<peer-mcp>"}, tools.Launch{})
		fmt.Printf("%-16s %s  (patterns=%s)\n", n, strings.Join(argv, " "), p.Patterns)
	}
	fmt.Printf("\nprofiles: built-in + %s + [profile.*] in %s\n", tools.Path(f.Home), prefs.Path())
	return nil
}

// leaderScope keeps the CLI run from inside a leader's pane to that
// leader's own squad, the same scope its lattice_squad_* tools have: it may
// close, send to, park and wake its members and nobody else, and it may not
// type into a member's prompt. Outside an agent pane, or
// in a plain agent's, nothing changes.
func leaderScope(f *lattice.Lattice, cmd string, rest []string) error {
	switch cmd {
	case "close", "kill", "send", "park", "wake", "takeover":
	default:
		return nil
	}
	me := f.Whoami("")
	if me == "" || !f.IsLeader(me) {
		return nil
	}
	// The target is the first non-flag argument: none of these commands
	// has a flag that takes a value. One that does must be skipped here.
	target := ""
	for _, a := range rest {
		if !strings.HasPrefix(a, "-") {
			target = a
			break
		}
	}
	if target == "" {
		return nil // the command's own usage error says what is missing
	}
	m, err := f.SquadMember(me, target)
	if err != nil {
		return fmt.Errorf("you lead a squad, so lattice %s acts only on your own agents: %w", cmd, err)
	}
	if cmd == "send" && m.Status == string(status.Waiting) {
		return fmt.Errorf("%s is on a prompt; report it to the admiral, you may not answer prompts", target)
	}
	return nil
}

func cmdLs(f *lattice.Lattice, args []string) error {
	// `lattice ls` drains the queue and runs the memory guard too, so neither
	// waits for the overview TUI. The launch runs in this
	// process: a goroutine would die with it.
	f.DrainQueue, f.DrainSync = true, true
	as, err := f.Refresh()
	if err != nil {
		return err
	}
	return writeLs(os.Stdout, as, f.Teams.ByAgent(), len(args) > 0 && args[0] == "--json")
}

// lsAgent adds the schema and team fields to the JSON of an agent without
// touching board.Agent. `lattice ls --json` stays a bare array, which scripts
// already parse, so the schema number rides on each element.
type lsAgent struct {
	*board.Agent
	Team      string `json:"team,omitempty"`
	TeamColor string `json:"team_color,omitempty"`
}

// MarshalJSON splices the extra fields onto the agent's own JSON. board.Agent
// marshals itself, and an embedded type's marshaller would otherwise
// be promoted and swallow them.
func (l lsAgent) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(l.Agent)
	if err != nil {
		return nil, err
	}
	if len(b) < 2 || b[0] != '{' || b[len(b)-1] != '}' {
		return b, nil
	}
	var extra []byte
	where := ""
	if l.Where == "" {
		where = l.WhereName() // "local"; a remote agent's own "where" is already in b
	}
	for _, kv := range [][2]string{{"team", l.Team}, {"team_color", l.TeamColor}, {"where", where}} {
		if kv[1] == "" {
			continue
		}
		v, err := json.Marshal(kv[1])
		if err != nil {
			return nil, err
		}
		extra = append(append(extra, `,"`+kv[0]+`":`...), v...)
	}
	out := fmt.Appendf(nil, `{"schema":%d`, board.Schema)
	if len(b) > 2 {
		out = append(append(out, ','), b[1:len(b)-1]...)
	}
	return append(append(out, extra...), '}'), nil
}

// writeLs prints the agent table. The TEAM column appears only when a listed
// agent has a team, so the output without teams is unchanged.
func writeLs(out io.Writer, as []*board.Agent, teams map[string]team.Info, asJSON bool) error {
	if asJSON {
		e := json.NewEncoder(out)
		e.SetIndent("", "  ")
		ls := make([]lsAgent, len(as))
		for i, a := range as {
			ls[i] = lsAgent{Agent: a, Team: teams[a.Name].Team, TeamColor: teams[a.Name].Color}
		}
		return e.Encode(ls)
	}
	if o := termui.New(out); o.Rich {
		return writeLsRich(out, o, as, teams)
	}
	withTeam, withWhere := false, false
	for _, a := range as {
		if teams[a.Name].Team != "" {
			withTeam = true
		}
		if a.Where != "" {
			withWhere = true
		}
	}
	where := func(a *board.Agent) string { return "" }
	if withWhere {
		where = func(a *board.Agent) string { return "\t" + a.WhereName() }
	}
	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 0, 2, 2, ' ', 0)
	if withTeam {
		fmt.Fprint(w, "NAME\tTEAM\tPROFILE\tDRIVER")
	} else {
		fmt.Fprint(w, "NAME\tPROFILE\tDRIVER")
	}
	if withWhere {
		fmt.Fprint(w, "\tWHERE")
	}
	fmt.Fprintln(w, "\tSTATUS\tFOR\tPANE\tLAST LINE")
	colors := []string{""}
	for _, a := range as {
		ll := a.LastLine
		if len(ll) > 60 {
			ll = ll[:60]
		}
		name := a.Name
		if withTeam {
			ti := teams[a.Name]
			cell := ""
			if ti.Team != "" {
				cell = teamMark + " " + ti.Team
			}
			name += "\t" + cell
			colors = append(colors, ti.Color)
		}
		fmt.Fprintf(w, "%s\t%s\t%s%s\t%s\t%s\t%s\t%s\n", name, a.Profile, a.DriverName(), where(a), a.Status, time.Since(a.StatusSince).Round(time.Second), a.PaneID, ll)
	}
	w.Flush()
	table := buf.String()
	if withTeam {
		table = colourMarks(table, strings.Index(table, "TEAM"), colors)
	}
	_, err := io.WriteString(out, table)
	return err
}
