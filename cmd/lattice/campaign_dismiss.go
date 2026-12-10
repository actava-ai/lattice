package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// feedFn reads a campaign's records.
type feedFn func(context.Context) ([]pool.Discovery, error)

func campaignDismiss(ctx context.Context, args []string) error {
	out, err := dismissOutput(ctx, args, hubFeed)
	fmt.Print(out)
	return err
}

// dismissOutput is `lattice campaign dismiss <id> <finding> "why"`:
// it takes a finding of a running campaign off its agents' board. hub
// gives the reader of campaign id's records, opened only once the campaign
// is known to be running.
func dismissOutput(ctx context.Context, args []string, hub func(id string) feedFn) (string, error) {
	switch {
	case len(args) < 2:
		return "", usageWhy("name the finding after the id, then say why")
	case strings.TrimSpace(strings.Join(args[2:], " ")) == "":
		return "", usageWhy("say why after the finding: the agents read the reason")
	}
	id, finding := args[0], args[1]
	text, err := campaign.Dismiss(ctx, logx.Home(), id, finding, strings.Join(args[2:], " "), hub(id), time.Now())
	if err != nil {
		return "", err
	}
	return text + "\n", nil
}

// hubFeed reads campaign id's records off its pool's hub.
func hubFeed(id string) feedFn {
	return func(ctx context.Context) ([]pool.Discovery, error) {
		_, _, c, err := openCampaign(ctx, id)
		if err != nil {
			return nil, err
		}
		defer c.Close()
		if _, err := up(ctx, c); err != nil {
			return nil, err
		}
		return c.Feed(ctx, id, 0)
	}
}

// Dismiss is x in the dashboard's Findings: the same code as the command,
// reading the records the view already holds.
func (s *campaignSource) Dismiss(ctx context.Context, id, reason string) (string, error) {
	feed := func(context.Context) ([]pool.Discovery, error) { return s.feedCopy(), nil }
	return campaign.Dismiss(ctx, logx.Home(), s.id, id, reason, feed, time.Now())
}

func campaignRestore(ctx context.Context, args []string) error {
	out, err := restoreOutput(ctx, args, hubFeed)
	fmt.Print(out)
	return err
}

// restoreOutput is `lattice campaign restore <id> <finding> [why...]`:
// it puts a dismissed finding of a running campaign back on its
// agents' board. The reason is optional.
func restoreOutput(ctx context.Context, args []string, hub func(id string) feedFn) (string, error) {
	if len(args) < 2 {
		return "", usageWhy("name the finding after the id")
	}
	id, finding := args[0], args[1]
	text, err := campaign.Restore(ctx, logx.Home(), id, finding, strings.Join(args[2:], " "), hub(id), time.Now())
	if err != nil {
		return "", err
	}
	return text + "\n", nil
}

// Restore is x on a dismissed finding in the dashboard's Findings.
func (s *campaignSource) Restore(ctx context.Context, id, reason string) (string, error) {
	feed := func(context.Context) ([]pool.Discovery, error) { return s.feedCopy(), nil }
	return campaign.Restore(ctx, logx.Home(), s.id, id, reason, feed, time.Now())
}
