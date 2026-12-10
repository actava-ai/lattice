package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/sessions"
	"github.com/actava-ai/lattice/internal/status"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/termui"
)

// The commands that start or look at one agent: spawn, adopt, sessions, peek.

func cmdSpawn(f *lattice.Lattice, args []string) error {
	fs := cmdFlags("spawn")
	isFake := fs.Bool("fake", false, "use the fake agent profile")
	wt := fs.Bool("worktree", false, "give the agent its own git worktree, whatever config.toml says")
	noWT := fs.Bool("no-worktree", false, "spawn straight into dir, with no worktree of its own")
	goal := fs.String("goal", "", "task card: the goal in one line")
	check := fs.String("check", "", "task card: done-check command, run in the agent's dir when it reports done")
	checkExit := fs.Int("check-exit", 0, "task card: exit code the done-check must return")
	result := fs.String("result", "", "task card: result file the agent writes, relative to its dir (default "+lattice.DefaultResult+", or result-<name>.md without a worktree of its own; result.md given explicitly is renamed the same way)")
	leader := fs.Bool("leader", false, "make it a leader: it may spawn a squad of its own and its agents report to it")
	interactive := fs.Bool("interactive", false, "the user talks to it directly: never auto-closed, reports progress until the user ends the session")
	effort := fs.String("effort", "", "worker playbook level: light, standard or pro (default: pro with a worktree, light without)")
	driver := fs.String("driver", "", "tmux or acp: how lattice runs the agent (default: driver in config.toml, else tmux)")
	model := fs.String("model", "", "model the agent runs: any id the profile's tool offers (lattice models <profile>; default: the profile's)")
	owner := fs.String("admiral", "", "admiral that owns the agent and gets its reports (default main)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *owner != "" && *owner != supervisor.Main && !supervisor.Exists(f.Home, *owner) {
		return fmt.Errorf("no admiral %q (lattice admiral ls)", *owner)
	}
	var o lattice.SpawnOpts
	o.Role = lattice.Role{Leader: *leader, Interactive: *interactive, Admiral: *owner}
	o.Effort = *effort
	o.Driver = *driver
	o.Model = *model
	o.Card = lattice.NormalizeCard(&board.Card{Goal: *goal, Check: *check, Want: *checkExit, Result: *result})
	var set []string
	// Read which flag was passed, not just its value, so --worktree=false and
	// --no-worktree=false mean what they say.
	fs.Visit(func(fl *flag.Flag) {
		switch fl.Name {
		case "worktree":
			set, o.Worktree = append(set, fl.Name), wt
		case "no-worktree":
			v := !*noWT
			set, o.Worktree = append(set, fl.Name), &v
		}
	})
	if len(set) > 1 {
		return fmt.Errorf("--worktree and --no-worktree are opposites; pass one")
	}
	a := fs.Args()
	var name, profile, dir, prompt string
	if *isFake {
		if len(a) < 1 {
			return fmt.Errorf("usage: lattice spawn --fake <name> [dir]")
		}
		name, profile = a[0], "fake"
		if len(a) > 1 {
			dir = a[1]
		}
	} else {
		if len(a) < 2 {
			return fmt.Errorf("usage: lattice spawn <name> <profile> [dir] [\"prompt\"]")
		}
		name, profile = a[0], a[1]
		if len(a) > 2 {
			dir = a[2]
		}
		if len(a) > 3 {
			prompt = strings.Join(a[3:], " ")
		}
	}
	// A leader that reaches for the CLI instead of lattice_squad_spawn used to
	// get a sibling: not in its squad, not in its team, reporting to the
	// admiral. Give it the squad member it meant.
	spawn := f.SpawnWith
	squadNote := ""
	me := f.Whoami("")
	if a, ok := f.Store.Load().Agents[me]; ok && me != "" && a.LeadBy != "" && *leader {
		// A top-level leader started from inside a squad would step
		// around max_depth.
		return fmt.Errorf("you are in %s's squad; your agents may not lead squads. Report to your leader instead", a.LeadBy)
	}
	if me != "" && f.IsLeader(me) {
		if *leader {
			return fmt.Errorf("you lead a squad; your agents may not lead squads of their own. Spawn with the lattice_squad_spawn tool")
		}
		spawn = func(o lattice.SpawnOpts, name, profile, dir, prompt string) (*board.Agent, error) {
			return f.SquadSpawn(me, o, name, profile, dir, prompt)
		}
		squadNote = "in your squad: it reports to you, not to the admiral. Spawn with the lattice_squad_spawn tool, not the CLI\n"
	}
	ag, err := spawnShown(name, func() (*board.Agent, error) { return spawn(o, name, profile, dir, prompt) })
	if err != nil {
		return err
	}
	if ag.Status == string(status.Queued) {
		fmt.Printf("queued %s (%s): %d ahead of it, %d busy, max_working %d\n", ag.Name, f.SpawnLabel(ag), f.QueueAhead(ag.Name), f.Busy(), f.MaxWorking())
		if ag.LastLine != "" {
			fmt.Println(ag.LastLine)
		}
		return nil
	}
	printSpawned(f, ag)
	fmt.Print(squadNote)
	if w := ag.Worktree; w != nil {
		fmt.Printf("worktree %s on branch %s (of %s)\n", w.Path, w.Branch, w.Repo)
	}
	if ag.Leader {
		fmt.Printf("leader: it has squad tools, and its agents' reports go to it\n")
	}
	if c := ag.Card; c != nil {
		fmt.Printf("task card: result file %s\n", c.Result)
		if c.Check != "" {
			fmt.Printf("done-check on report done: %s (want exit %d)\n", c.Check, c.Want)
		}
	}
	return nil
}

func cmdAdopt(f *lattice.Lattice, args []string) error {
	fs := cmdFlags("adopt")
	name := fs.String("name", "", "agent name (default: base name of dir)")
	dir := fs.String("dir", "", "working dir (default: the session's)")
	force := fs.Bool("force", false, "skip the session-exists and in-use checks")
	driver := fs.String("driver", "", "tmux or acp: how lattice runs the agent (default as for spawn)")
	a, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(a) == 0 {
		return fmt.Errorf("usage: lattice adopt [--name N] [--dir D] [--force] [--driver tmux|acp] [profile] <id | words...>")
	}
	ag, err := f.AdoptArgs(lattice.AdoptOpts{Name: *name, Dir: *dir, Force: *force, Driver: *driver}, a)
	if err != nil {
		return err
	}
	fmt.Printf("adopted %s (%s) session %s in %s pane %s%s\n", ag.Name, ag.Profile, ag.SessionID, ag.Dir, ag.PaneID, dirNote(f, ag.Dir))
	return nil
}

func cmdSessions(f *lattice.Lattice, args []string) error {
	fs := cmdFlags("sessions")
	all := fs.Bool("all", false, "include sessions with no prompt and ones on the board")
	asJSON := fs.Bool("json", false, "JSON output")
	n := fs.Int("n", 20, "max sessions (0 = all)")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	ss, err := f.Sessions(sessions.Opts{Words: words, All: *all, Limit: *n})
	if err != nil {
		return err
	}
	if *asJSON {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		if ss == nil {
			ss = []sessions.Session{}
		}
		return e.Encode(ss)
	}
	home, _ := os.UserHomeDir()
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "AGE\tPROFILE\tDIR\tTITLE\tID\tFLAGS")
	for _, s := range ss {
		d := s.Dir
		if home != "" && (d == home || strings.HasPrefix(d, home+"/")) {
			d = "~" + d[len(home):]
		}
		if r := []rune(d); len(r) > 40 {
			d = "…" + string(r[len(r)-39:])
		}
		var flags []string
		if s.InUse {
			flags = append(flags, "in use")
		}
		if s.OnBoard {
			flags = append(flags, "on board")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", sessions.Age(time.Since(s.Updated)), s.Profile, d, sessions.OneLine(s.Title, 60), sessions.Short(s.ID), strings.Join(flags, ", "))
	}
	return w.Flush()
}

// parseInterleaved parses flags that may come before, between or after positionals.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos, args = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
}

func cmdPeek(f *lattice.Lattice, args []string) error {
	fs := cmdFlags("peek")
	fs.Bool("raw", true, "raw pane text (summaries come in slice 7)")
	n := fs.Int("n", 0, "lines of history")
	sum := fs.Bool("summary", false, "about 5 lines from a cheap model instead of the pane text")
	var name string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if name == "" && fs.NArg() > 0 {
		name = fs.Arg(0)
	}
	if name == "" {
		return fmt.Errorf("usage: lattice peek <name> [--raw] [-n N] | lattice peek --summary <name>")
	}
	if *sum {
		return cmdPeekSummary(f, name)
	}
	out, err := f.Peek(name, *n)
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

// dirNote tells the user when lattice did not start the agent where it was
// asked to: a home-directory spawn goes to a scratch dir of its own.
func dirNote(f *lattice.Lattice, dir string) string {
	if !f.InScratch(dir) {
		return ""
	}
	return "\n  " + lattice.RedirectNote()
}

// spawnShown runs a spawn under a progress line, which says
// Queued when the working cap held the agent back.
func spawnShown(name string, spawn func() (*board.Agent, error)) (*board.Agent, error) {
	var ag *board.Agent
	task := &termui.Task{Doing: "Spawning " + name, Done: "Spawned " + name}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := termui.Progress(ctx, os.Stderr, task, func(context.Context) error {
		var err error
		if ag, err = spawn(); err == nil && ag.Status == string(status.Queued) {
			task.Done = "Queued " + name
		}
		return err
	})
	return ag, err
}

// printSpawned says where a spawned agent runs: under the progress line
// on a terminal, the old line in a pipe.
func printSpawned(f *lattice.Lattice, ag *board.Agent) {
	o := termui.New(os.Stdout)
	if !o.Rich {
		fmt.Printf("spawned %s (%s) in %s pane %s%s\n", ag.Name, f.SpawnLabel(ag), ag.Dir, ag.PaneID, dirNote(f, ag.Dir))
		return
	}
	for _, l := range termui.Wrap(f.SpawnLabel(ag)+o.Sep()+homeTilde(ag.Dir)+o.Sep()+"pane "+ag.PaneID, o.Width-2) {
		fmt.Println("  " + o.Dim(l))
	}
	if note := dirNote(f, ag.Dir); note != "" {
		fmt.Println(strings.TrimPrefix(note, "\n"))
	}
}
