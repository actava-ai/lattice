package pod

// A pod on a relay pool: its /lattice is local disk, shared
// through the hub's store. Where a pod on a Modal Volume commits, this one
// pushes: each tick it walks the folders it writes (its status files, the
// feed, mail, and its units' folders) and pushes what changed, its status
// last, so a cell's end never shows before its files. It pulls before its
// first agent starts, every relayPullEvery while a running unit reads its
// peers' work as it goes, and when the laptop runs `lattice pod sync` in it
// (before a unit with needs, for mail, on its rounds). Agents need no
// store credentials: their `lattice pod mail` and `discover` write local
// files, and the tick pushes them.

import (
	"context"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// relayPullEvery is how often a pod pulls while a unit with peers = "read"
// runs in it; peersRead is that setting (campaign.PeersRead).
const (
	relayPullEvery = 10 * time.Second
	peersRead      = "read"
	relayLastPush  = 30 * time.Second // the push as the pod ends, after ctx is done
)

// relayPulls are the folders every pod pulls: units' folders and
// units.json, the feed, and the laptop's data; relayPrefixes adds its own
// agents' inboxes. Not bin/: a pod fetches only its own binary, through the
// store's /v1/file, not every version there.
var relayPulls = []string{"runs", "feed", "data"}

// relayState is a relay pod's sync and when it last pulled.
type relayState struct {
	r      *Relay
	pulled time.Time
}

// relayed says whether the pod shares /lattice through a store.
func (p *Pod) relayed() bool { return p.Spec.Traits().Relay && p.Spec.Store != nil }

// relayStart sets up the sync and pulls before any agent starts, so the
// pod's units find their inputs; a store not reachable yet is logged, and
// the next pull tries again.
func (p *Pod) relayStart(ctx context.Context) {
	if !p.relayed() {
		return
	}
	p.relay = &relayState{r: &Relay{Store: *p.Spec.Store, Root: p.Root, Local: p.Local, Owner: p.Owner, Log: p.Log, Now: p.Now}}
	p.relayPull(ctx, p.Spec.Agents)
}

// relayTick pushes what changed and pulls when one is due.
func (p *Pod) relayTick(ctx context.Context) {
	if p.relay == nil {
		return
	}
	if n, err := p.relay.r.Push(ctx, p.relayWalk()); err != nil {
		p.Log.Warn("push to the store", "err", err)
	} else if n > 0 {
		p.Log.Debug("pushed to the store", "files", n)
	}
	if p.Now().Sub(p.relay.pulled) >= relayPullEvery && p.readsPeers() {
		p.relayPull(ctx, nil)
	}
}

// relayEnd is the last push as the pod ends: ctx may be done already.
func (p *Pod) relayEnd(ctx context.Context) {
	if p.relay == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), relayLastPush)
	defer cancel()
	p.relayTick(ctx)
}

// relayBeforeStart pulls before assigned agents start, so a unit finds its
// last attempt's files, a steer note the laptop left on the hub, its needs,
// and mail sent to it before it arrived.
func (p *Pod) relayBeforeStart(ctx context.Context, agents []pool.Agent) {
	if p.relay == nil {
		return
	}
	p.relayPull(ctx, agents)
}

// relayPull pulls what every pod pulls and the inboxes of this pod's
// agents and of arriving, the agents about to start.
func (p *Pod) relayPull(ctx context.Context, arriving []pool.Agent) {
	p.relay.pulled = p.Now()
	if _, err := p.relay.r.Pull(ctx, p.relayPrefixes(arriving)); err != nil {
		p.Log.Warn("pull from the store", "err", err)
	}
}

// readsPeers says whether a running unit here reads its peers' work as
// it goes.
func (p *Pod) readsPeers() bool {
	return slices.ContainsFunc(p.agents, func(tr *tracked) bool {
		return tr.spec.Unit != "" && tr.spec.Peers == peersRead && !tr.queued && !tr.st.Finished()
	})
}

// relayPrefixes is relayPulls and the inbox of each agent here or arriving.
func (p *Pod) relayPrefixes(arriving []pool.Agent) []string {
	out := slices.Clone(relayPulls)
	add := func(name string) {
		if dir := path.Clean(filepath.ToSlash(relRoot(pool.MailDir(name)))); !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	for _, tr := range p.agents {
		add(tr.spec.Name)
	}
	for _, a := range arriving {
		add(a.Name)
	}
	return out
}

// relayWalk is what the pod writes, relative to Root: its status files,
// the feed and mail (others' files there are pulled and unchanged, so
// not pushed), and its units' folders.
func (p *Pod) relayWalk() []string {
	walk := []string{"pods", "feed", "mail"}
	seen := map[string]bool{}
	for _, tr := range p.agents {
		if tr.spec.Unit == "" {
			continue
		}
		dir := path.Clean(filepath.ToSlash(relRoot(pool.UnitDir(tr.spec.Campaign, tr.spec.Unit))))
		if !seen[dir] {
			seen[dir] = true
			walk = append(walk, dir)
		}
	}
	return walk
}
