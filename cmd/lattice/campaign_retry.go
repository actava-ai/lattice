package main

// `lattice campaign retry`: run a failed unit, or one that
// ended without a result, once more. The retry is an event in the
// campaign's log; a runner takes it up at its next step, and when none
// drives the campaign one is started: here in the foreground, as resume
// does, from the grid in the background.

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/mcp"
)

// retryDeps is what a retry does beyond the log: write its notes where
// the units' next attempts read them, and take the units up when no
// runner drives the campaign. Tests fake both.
type retryDeps struct {
	notes func(ctx context.Context, id string) campaign.NoteFunc
	run   func(ctx context.Context, id string) (string, error)
}

func campaignRetry(ctx context.Context, args []string) error {
	id, req, err := parseRetry(args)
	if err != nil {
		return err
	}
	deps := retryDeps{notes: retryNotes, run: func(ctx context.Context, id string) (string, error) {
		return "", drive(ctx, id, 5*time.Second)
	}}
	return retryOutput(ctx, logx.Home(), id, req, deps, func(text string) { fmt.Println(text) })
}

// retryOutput queues the units, says so through say, and starts a runner
// when the campaign needs one.
func retryOutput(ctx context.Context, home, id string, req campaign.RetryRequest, deps retryDeps, say func(string)) error {
	text, start, err := campaign.RetryLines(home, id, req, deps.notes(ctx, id), time.Now())
	if err != nil {
		return err
	}
	say(text)
	if !start {
		return nil
	}
	text, err = deps.run(ctx, id)
	if text != "" {
		say(text)
	}
	return err
}

// parseRetry reads `retry <id> (<unit>... | --hollow | --failed) [--note
// "text"] [--force]`; units and flags may come in any order.
func parseRetry(args []string) (string, campaign.RetryRequest, error) {
	var req campaign.RetryRequest
	which := usageWhy("say which units after the id: their names, --hollow or --failed")
	if len(args) < 2 || strings.HasPrefix(args[0], "-") {
		return "", req, which
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--hollow":
			req.Hollow = true
		case a == "--failed":
			req.Failed = true
		case a == "--force":
			req.Force = true
		case a == "--note" && i+1 < len(args):
			i++
			req.Note = args[i]
		case strings.HasPrefix(a, "--note="):
			req.Note = strings.TrimPrefix(a, "--note=")
		case a == "--note":
			return "", req, usageWhy("--note needs its text")
		case strings.HasPrefix(a, "-"):
			return "", req, usageWhy("unknown flag " + a)
		default:
			req.Units = append(req.Units, a)
		}
	}
	if len(req.Units) == 0 && !req.Hollow && !req.Failed {
		return "", req, which
	}
	return args[0], req, nil
}

// retryNotes writes a retry's notes on this laptop and, through the
// campaign's pool, in the units' folders on the volume.
func retryNotes(ctx context.Context, id string) campaign.NoteFunc {
	return func(notes map[string]string) error {
		_, _, c, err := openCampaign(ctx, id)
		if err != nil {
			return err
		}
		defer c.Close()
		if _, err := up(ctx, c); err != nil {
			return err
		}
		return campaign.WriteNotes(logx.Home(), id, notes, func(path, note string) error {
			return c.AppendOnVolume(ctx, path, note)
		})
	}
}

// Retry is t in the dashboard on a failed unit or one that ended without
// a result, or on a line of the Failed list that stands for several: the
// same code as the command, with a runner, when one is needed, started in
// the background as lattice_pool resume starts one.
func (s *campaignSource) Retry(ctx context.Context, units []string, note string) (string, error) {
	return retryFromGrid(ctx, logx.Home(), s.id, units, note, retryDeps{notes: retryNotes, run: backgroundRunner})
}

// retryFromGrid retries units and says what it did in one line: a unit
// alone as the command says it, several as one count ("70 units queued
// again"), those that could not run again counted with why.
func retryFromGrid(ctx context.Context, home, id string, units []string, note string, deps retryDeps) (string, error) {
	if len(units) == 1 {
		var lines []string
		err := retryOutput(ctx, home, id, campaign.RetryRequest{Units: units, Note: note}, deps, func(text string) {
			lines = append(lines, strings.ReplaceAll(text, "\n", "; "))
		})
		return strings.Join(lines, "; "), err
	}
	line, start, err := campaign.RetryGroup(home, id, units, note, deps.notes(ctx, id), time.Now())
	if err != nil || !start {
		return line, err
	}
	if _, err := deps.run(ctx, id); err != nil {
		return line, fmt.Errorf("%s, but no runner could be started for them: %w", line, err)
	}
	return line, nil
}

// backgroundRunner starts campaign id's runner detached from this process.
func backgroundRunner(_ context.Context, id string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("start a runner: %w", err)
	}
	return mcp.StartCampaign(logx.Home(), exe, id, "resume", id)
}
