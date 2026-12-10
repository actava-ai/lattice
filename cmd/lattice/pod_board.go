package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

func podBoard(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return runBoard(ctx, args, os.Stdout)
}

// runBoard prints the scope's findings board as the caller's peers setting
// lets it see it: LATTICE_PEERS says how much of its peers' work,
// LATTICE_UNIT who it is. A blocker and its own findings always show.
func runBoard(ctx context.Context, args []string, out io.Writer) error {
	fs := cmdFlags("pod board")
	all := fs.Bool("all", false, "also the findings that were replaced, retracted or dismissed, with why")
	hist := fs.String("history", "", "the replacements of finding ID and what withdrew them")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errors.New(podUsage)
	}
	root, scope := podVolume(), podScope()
	recs, err := pod.Feed(root, scope, 0)
	if err != nil {
		return fmt.Errorf("board: %w", err)
	}
	// The laptop replaces units.json whole; where the volume cannot rename,
	// a read can meet it mid-write and is tried again.
	unitsPath := filepath.Join(root, strings.TrimPrefix(pool.UnitsFile(scope), pool.Root))
	var units map[string]findings.Unit
	err = pool.ReadRetry(ctx, func() error {
		var err error
		units, err = campaign.ReadUnits(unitsPath)
		return err
	})
	if err != nil {
		return fmt.Errorf("board: %w", err)
	}
	peers, self := os.Getenv("LATTICE_PEERS"), podWho()
	fnd := findings.Fold(recs, units)
	shown := map[string]bool{} // finding id -> visible to the caller
	full := map[string]bool{}
	for _, f := range fnd {
		shown[f.ID], full[f.ID] = findings.Visible(f, peers, self, units)
	}
	if *hist != "" {
		return boardHistory(out, findings.History(recs, units, *hist), *hist, shown, full)
	}
	var b strings.Builder
	hidden := 0
	for _, f := range fnd {
		switch {
		case !shown[f.ID]:
		case f.Status != findings.Open && !*all:
			hidden++
		default:
			b.WriteString(boardLine(f, full[f.ID]) + "\n")
		}
	}
	switch {
	case b.Len() > 0:
	case hidden > 0:
		fmt.Fprintf(&b, "no open findings; %d withdrawn (--all lists them)\n", hidden)
	default:
		b.WriteString("no findings on the board yet\n")
	}
	_, err = io.WriteString(out, b.String())
	return err
}

// boardLine is f as findings.Line prints it, without its evidence path or the
// why of its withdrawal unless the caller may see it in full. An open
// blocker flagged high leads with ★, which replaces the ⚠ of a blocker, so
// its headline keeps the ⚠.
func boardLine(f findings.Finding, full bool) string {
	if !full {
		f.Evidence, f.Why = "", ""
	}
	if f.Kind == findings.KindBlocker && f.Status == findings.Open && f.Importance == pool.High {
		f.Headline = "⚠ " + f.Headline
	}
	return findings.Line(f)
}

// boardHistory prints a chain from History, leaving out the findings the
// caller cannot see and the change records aimed at them.
func boardHistory(out io.Writer, chain []findings.Finding, id string, shown, full map[string]bool) error {
	var b strings.Builder
	for _, f := range chain {
		if f.Headline == "" { // a retract or dismiss record
			if shown[f.Target] {
				why := ""
				if full[f.Target] {
					why = ": " + f.Why
				}
				fmt.Fprintf(&b, "  %s %s %s%s\n", f.Who(), f.At.Local().Format("15:04"), f.Status, why)
			}
			continue
		}
		if shown[f.ID] {
			b.WriteString(boardLine(f, full[f.ID]) + "\n")
		}
	}
	if b.Len() == 0 {
		fmt.Fprintf(&b, "no finding %s on the board\n", id)
	}
	_, err := io.WriteString(out, b.String())
	return err
}
