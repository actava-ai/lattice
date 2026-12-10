package main

import (
	"context"
	"fmt"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
)

func campaignFindings(ctx context.Context, args []string) error {
	text, err := findingsOutput(ctx, args)
	fmt.Print(text)
	return err
}

// findingsOutput is `lattice campaign findings <id> [--all]`: the
// folded findings of a running campaign (read from its hub) or an ended
// one (the feed it kept), through the same fold the grid uses.
func findingsOutput(ctx context.Context, args []string) (string, error) {
	fs := quietFlags("campaign findings")
	all := fs.Bool("all", false, "include superseded, retracted and dismissed findings")
	if len(args) == 0 {
		return "", oneID(args)
	}
	if err := parseFlags(fs, args[1:]); err != nil {
		return "", err
	}
	src, done, err := openSourceShown(ctx, args[0])
	if err != nil {
		return "", err
	}
	defer done()
	st, err := src.state()
	if err != nil {
		return "", err
	}
	if _, err := src.poll(ctx, st); err != nil {
		return "", err
	}
	fl := campaign.FoldFeed(st, src.feed)
	text := findings.Text(fl, *all, 0)
	if text == "" {
		if len(fl) > 0 {
			return fmt.Sprintf("no open findings (%d withdrawn; --all lists them)\n", len(fl)), nil
		}
		return "no findings yet\n", nil
	}
	return text, nil
}
