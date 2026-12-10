package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// Every Ctl of this binary tells of the dead worker pods it drops: the
// runner, a grid view, `lattice pool ls` and the MCP server each index the
// pool, and whichever sees a pod dead twice first is the one that drops it.
func init() { poolctl.PodGone = reportPodsGone }

// reportPodsGone tells the owner of each campaign whose worker pods the
// pool just dropped because their sandboxes had ended: one
// report a campaign, naming the pods.
func reportPodsGone(gone map[string]poolctl.Box) {
	byCampaign := map[string][]string{}
	for box, b := range gone {
		if b.Campaign != "" {
			byCampaign[b.Campaign] = append(byCampaign[b.Campaign], box)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(byCampaign)) {
		boxes := byCampaign[id]
		slices.Sort(boxes)
		reportToOwner(id, "progress", podsGoneText(id, boxes, notRetrying(id)))
	}
}

// notRetrying is why nothing runs campaign id's lost units again by
// itself, "" when its runner does: a running campaign with a runner
// retries them; a paused one, one no runner drives and one that has ended
// start no attempt.
func notRetrying(id string) string {
	home := logx.Home()
	spec, st, err := campaign.Current(home, id)
	if err != nil {
		return "The campaign cannot be read"
	}
	switch sum := campaign.Status(home, id, spec, st); {
	case sum.Paused:
		return "The campaign is paused"
	case sum.State == campaign.RunnerStopped:
		return "No runner drives the campaign"
	case sum.State != "running":
		return "The campaign has ended"
	}
	return ""
}

// podsGoneText is the report of campaign id's dropped worker pods; idle is
// why their units do not run again by themselves, "" when they do.
func podsGoneText(id string, boxes []string, idle string) string {
	pods, they, their, more := "worker pod "+boxes[0]+"'s sandbox", "it", "its", "another pod"
	if len(boxes) > 1 {
		pods, they, their, more = fmt.Sprintf("the sandboxes of %d worker pods (%s)", len(boxes), strings.Join(boxes, ", ")), "them", "their", "other pods"
	}
	if idle == "" {
		return fmt.Sprintf("campaign %s: %s ended; lattice dropped %s, %s units run again and %s can start", id, pods, they, their, more)
	}
	return fmt.Sprintf("campaign %s: %s ended and lattice dropped %s. %s, so nothing runs %s units again until it is resumed: lattice campaign resume %s", id, pods, they, idle, their, id)
}

// StopAgent ends one attempt in a worker pod, leaving the pod's other
// agents running.
func (p *campaignPool) StopAgent(ctx context.Context, box, agent string) error {
	reg, err := p.c.Registry()
	if err != nil {
		return err
	}
	b, ok := reg.Boxes[box]
	if !ok {
		return nil // the box is gone, and the attempt with it
	}
	return p.c.StopAgent(ctx, b.ID, agent)
}

// StopAgent ends an attempt on the laptop's box or in a worker pod.
func (p *lanePool) StopAgent(ctx context.Context, box, agent string) error {
	if box == campaign.LocalBox {
		p.local.procs.Kill(ctx, agent)
		return nil
	}
	return p.remote.StopAgent(ctx, box, agent)
}
