package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// poolRetry runs a campaign's failed unit, or one that ended without a
// result, once more, through the code `lattice campaign retry`
// runs: agent is a unit, "hollow" or "failed", text an optional note. With
// no runner driving the campaign it starts one, as resume does.
func poolRetry(s *Server, a args) (string, error) {
	if a.Name == "" || strings.TrimSpace(a.Agent) == "" {
		return "", errors.New(`name (the campaign id) and agent (a unit, "hollow" or "failed") are required`)
	}
	spec, _, err := campaign.Load(s.F.Home, a.Name)
	if err != nil {
		return "", err
	}
	req := campaign.RetryUnitsArg(a.Agent)
	req.Note = a.Text
	notes := func(notes map[string]string) error {
		_, err := withPool(s.F.Home, spec.Pool, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
			return "", campaign.WriteNotes(s.F.Home, a.Name, notes, func(path, note string) error {
				return c.AppendOnVolume(ctx, path, note)
			})
		})
		return err
	}
	return retryText(s, a.Name, req, notes)
}

// retryText queues the units and starts a runner when none takes them up;
// notes is how their notes are written.
func retryText(s *Server, id string, req campaign.RetryRequest, notes campaign.NoteFunc) (string, error) {
	text, start, err := campaign.RetryLines(s.F.Home, id, req, notes, time.Now())
	if err != nil || !start {
		return text, err
	}
	started, err := startCampaign(s, id, "resume", id)
	return text + "\n" + started, err
}
