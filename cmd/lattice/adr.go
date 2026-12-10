package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/actava-ai/lattice/internal/adr"
	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/sessions"
)

// currentAgent names the agent whose pane this runs in, read from the board
// alone so "lattice adr" needs no tmux. "" when it is not an agent pane.
func currentAgent() string {
	pane := os.Getenv("TMUX_PANE")
	if pane == "" {
		return ""
	}
	for name, a := range board.NewStore(logx.Home()).Load().Agents {
		if a.PaneID == pane {
			return name
		}
	}
	return ""
}

// cmdADR runs "lattice adr claim|ls|release". It needs no tmux and no board, so
// an agent can take a number from any shell.
func cmdADR(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: lattice adr claim [--for AGENT] | lattice adr ls [--json] | lattice adr release N")
	}
	sub, rest := args[0], args[1:]
	fs := cmdFlags("adr " + sub)
	dir := fs.String("C", ".", "directory inside the repo whose ADR file (DESIGN.md, or [adr] in .lattice/repo.toml) holds the ADRs")
	// Each subcommand takes only its own flags, so "adr release 51 --for x"
	// fails instead of quietly ignoring half of what was typed.
	forAgent, asJSON := new(string), new(bool)
	switch sub {
	case "claim":
		forAgent = fs.String("for", "", "the agent the number is for (default: this pane's agent)")
	case "ls", "list":
		asJSON = fs.Bool("json", false, "JSON output")
	}
	pos, err := parseInterleaved(fs, rest)
	if err != nil {
		return err
	}
	s := adr.NewStore(logx.Home())
	switch sub {
	case "claim":
		if len(pos) != 0 {
			return fmt.Errorf("usage: lattice adr claim [--for AGENT] [-C dir]")
		}
		onMain, err := adr.OnMain(*dir)
		if err != nil {
			return err
		}
		who := *forAgent
		if who == "" {
			who = currentAgent()
		}
		n, err := s.Claim(who, onMain)
		if err != nil {
			return err
		}
		fmt.Println(n)
		return nil
	case "ls", "list":
		if len(pos) != 0 {
			return fmt.Errorf("usage: lattice adr ls [--json] [-C dir]")
		}
		onMain, err := adr.OnMain(*dir)
		if err != nil {
			return err
		}
		cs, err := s.List(onMain)
		if err != nil {
			return err
		}
		if *asJSON {
			e := json.NewEncoder(os.Stdout)
			e.SetIndent("", "  ")
			return e.Encode(cs)
		}
		if len(cs) == 0 {
			fmt.Println("no live ADR claims")
			return nil
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, "ADR\tFOR\tAGE")
		for _, c := range cs {
			who := c.For
			if who == "" {
				who = "-"
			}
			fmt.Fprintf(w, "%d\t%s\t%s\n", c.N, who, sessions.Age(time.Since(c.Created)))
		}
		return w.Flush()
	case "release":
		if len(pos) != 1 {
			return fmt.Errorf("usage: lattice adr release N")
		}
		n, err := strconv.Atoi(pos[0])
		if err != nil {
			return fmt.Errorf("bad ADR number %q", pos[0])
		}
		if err := s.Release(n); err != nil {
			return err
		}
		fmt.Printf("released ADR-%d\n", n)
		return nil
	}
	return fmt.Errorf("unknown adr command %q: claim, ls or release", sub)
}
