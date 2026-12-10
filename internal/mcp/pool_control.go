package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// Steering a running campaign: pause, resume and scale append a
// control event its runner applies at its next step; send with a campaign
// id leaves a note one unit's agent is told to read.

func poolPause(s *Server, a args) (string, error) {
	if a.Name == "" {
		return "", errors.New("name: the campaign id")
	}
	return campaign.Pause(s.F.Home, a.Name)
}

// poolResume allows a paused campaign's starts again when a runner drives
// it, else starts a runner (which also lifts a pause), as run with name
// alone does.
func poolResume(s *Server, a args) (string, error) {
	if a.Name == "" {
		return "", errors.New("name: the campaign id")
	}
	if _, _, err := campaign.Load(s.F.Home, a.Name); err != nil {
		return "", err
	}
	if campaign.RunnerAlive(s.F.Home, a.Name) {
		return campaign.Unpause(s.F.Home, a.Name)
	}
	return startCampaign(s, a.Name, "resume", a.Name)
}

func poolScale(s *Server, a args) (string, error) {
	if a.Name == "" || a.Text == "" {
		return "", errors.New(`name (the campaign id) and text ("80" for at most 80 at once, "+20", "-10", "0" for no ceiling) are required`)
	}
	return campaign.Scale(s.F.Home, a.Name, a.Text)
}

// steerUnit is send with name=campaign id and agent=unit: a note added to
// the unit's steer.md, in its worker pod or on this machine.
func steerUnit(s *Server, a args) (string, error) {
	spec, st, err := campaign.Current(s.F.Home, a.Name)
	if err != nil {
		return "", err
	}
	us, err := campaign.SteerTarget(spec, st, a.Agent)
	if err != nil {
		return "", err
	}
	note := campaign.SteerNote(a.Text, time.Now())
	if us.Box == campaign.LocalBox {
		path := campaign.SteerPath(campaign.LocalRoot(s.F.Home, a.Name), a.Name, a.Agent)
		return campaign.SteerSent(a.Agent, us.Agent), campaign.AppendSteer(path, note)
	}
	return withPool(s.F.Home, spec.Pool, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
		path := campaign.SteerPath(pool.Root, a.Name, a.Agent)
		c.Know(us.Agent, us.Box) // the log names the attempt's pod: the pool's index, which can miss it, is not asked
		return campaign.SteerSent(a.Agent, us.Agent), c.Note(ctx, us.Agent, path, note)
	})
}

// poolDismiss takes a finding of a running campaign off its agents' board,
// through the code `lattice campaign dismiss` runs. The hub is
// asked only once the campaign is known to be running.
func poolDismiss(s *Server, a args) (string, error) {
	if a.Name == "" || a.Agent == "" || strings.TrimSpace(a.Text) == "" {
		return "", errors.New("name (the campaign id), agent (the finding id) and text (why) are required")
	}
	return campaign.Dismiss(context.Background(), s.F.Home, a.Name, a.Agent, a.Text, poolFeed(s, a.Name), time.Now())
}

// poolRestore puts a dismissed finding back, through the code `lattice
// campaign restore` runs. Its reason (text) is optional.
func poolRestore(s *Server, a args) (string, error) {
	if a.Name == "" || a.Agent == "" {
		return "", errors.New("name (the campaign id) and agent (the finding id) are required")
	}
	return campaign.Restore(context.Background(), s.F.Home, a.Name, a.Agent, a.Text, poolFeed(s, a.Name), time.Now())
}

// poolFeed reads campaign id's records off its pool's hub, once asked.
func poolFeed(s *Server, id string) func(context.Context) ([]pool.Discovery, error) {
	return func(context.Context) ([]pool.Discovery, error) {
		spec, _, err := campaign.Current(s.F.Home, id)
		if err != nil {
			return nil, err
		}
		var ds []pool.Discovery
		_, err = withPool(s.F.Home, spec.Pool, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
			var err error
			ds, err = c.Feed(ctx, id, 0)
			return "", err
		})
		return ds, err
	}
}
