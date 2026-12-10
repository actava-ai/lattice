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

// Steering a running campaign: pause, resume and scale append a
// control event to the campaign's log from this process, and the runner
// applies it at the top of its next step, as `stop` always has.

func campaignPause(_ context.Context, args []string) error {
	if len(args) != 1 {
		return oneID(args)
	}
	return printed(campaign.Pause(logx.Home(), args[0]))
}

func campaignScale(_ context.Context, args []string) error {
	switch {
	case len(args) < 2:
		return usageWhy("give the ceiling after the id: a number, or +n or -n to move it")
	case len(args) > 2:
		return extraArg(args[2])
	}
	return printed(campaign.Scale(logx.Home(), args[0], args[1]))
}

// printed prints a command's answer when it has no error.
func printed(out string, err error) error {
	if err == nil {
		fmt.Println(out)
	}
	return err
}

// unpause lets a paused campaign start attempts again before a new runner
// takes it up: resume on a campaign no runner drives means both.
func unpause(home, id string) error {
	_, st, err := campaign.Current(home, id)
	if err != nil || !st.Paused || campaign.Finished(st) {
		return err
	}
	_, err = campaign.Unpause(home, id)
	return err
}

func campaignSend(ctx context.Context, args []string) error {
	switch {
	case len(args) < 2:
		return usageWhy("name the unit after the id, then the text")
	case len(args) < 3:
		return usageWhy("give the text to send after the unit")
	}
	id, unit, text := args[0], args[1], strings.Join(args[2:], " ")
	home := logx.Home()
	spec, st, err := campaign.Current(home, id)
	if err != nil {
		return err
	}
	us, err := campaign.SteerTarget(spec, st, unit)
	if err != nil {
		return err
	}
	note := campaign.SteerNote(text, time.Now())
	if us.Box == campaign.LocalBox {
		err = campaign.AppendSteer(campaign.SteerPath(campaign.LocalRoot(home, id), id, unit), note)
	} else {
		err = withAgentWhy(noteInPod(ctx, id, us, campaign.SteerPath(pool.Root, id, unit), note))
	}
	if err != nil {
		return err
	}
	fmt.Println(campaign.SteerSent(unit, us.Agent))
	return nil
}

// noteInPod appends note to path in the worker pod of the unit's running
// attempt, which the campaign's log names: the pool's index is not asked.
func noteInPod(ctx context.Context, id string, us campaign.UnitState, path, note string) error {
	_, _, c, err := openCampaign(ctx, id)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := up(ctx, c); err != nil {
		return err
	}
	c.Know(us.Agent, us.Box)
	return c.Note(ctx, us.Agent, path, note)
}
