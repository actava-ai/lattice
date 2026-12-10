package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/termui"
)

// campaignHub is what a campaign's view asks of its pool while the
// campaign runs: *poolctl.Ctl, or a test's stand-in.
type campaignHub interface {
	Index(ctx context.Context) ([]pool.Status, error)
	Feed(ctx context.Context, scope string, n int) ([]pool.Discovery, error)
	Registry() (poolctl.Registry, error)
	Peek(ctx context.Context, agent string) (string, error)
	ReadFile(ctx context.Context, path string, maxBytes int) (string, error)
	Close()
}

type campaignSource struct {
	id   string
	spec campaign.Spec
	log  campaign.Log
	cfg  pool.Config
	// connect opens the pool's hub; a test fakes it.
	connect func(ctx context.Context) (campaignHub, error)
	// now is the clock a snapshot is taken by; nil is the wall clock. A
	// test pins it, so an end time or an age never depends on when it runs.
	now func() time.Time
	// dial lets one refresh at a time reconnect; again says r asked for a
	// reconnect that failed to be tried once more.
	dial  sync.Mutex
	again atomic.Bool

	// mu guards what a refresh writes and a unit's view or a peek reads
	// from another goroutine.
	mu sync.Mutex
	// c is nil for a campaign that had ended when the view opened, until
	// it runs again.
	c    campaignHub
	feed []pool.Discovery       // replaced by a refresh, never edited
	live map[string]pool.Status // the running agents at the last refresh
	// ended: the campaign is over, or runs again where the view cannot
	// reach (lost), so the view reads only what is on disk. sawEnd: it
	// has ended at least once, so its results came home (resultsSay).
	ended, lost, sawEnd bool
	// fails counts the reconnects that failed; closed says the view was
	// closed, so a reconnect still under way must not leave a hub open.
	fails  int
	closed bool
}

// openSourceShown is openCampaignSource for a one-shot command a person
// waits on: a progress line while the pool's hub starts.
func openSourceShown(ctx context.Context, id string) (src *campaignSource, done func(), err error) {
	err = termui.Progress(ctx, os.Stderr, &termui.Task{Doing: "Opening campaign " + id, Done: "Opened campaign " + id}, func(ctx context.Context) error {
		var err error
		src, done, err = openCampaignSource(ctx, id)
		return err
	})
	return src, done, err
}

// openCampaignSource is the view's data for campaign id. A campaign that
// has ended is read from disk only (its log, the results and discoveries
// that came home), so looking at an old campaign starts no hub sandbox on
// Modal. done releases the Modal connection, if any.
func openCampaignSource(ctx context.Context, id string) (*campaignSource, func(), error) {
	spec, log, err := loadCampaign(id)
	if err != nil {
		return nil, nil, err
	}
	p, err := prefs.Load()
	if err != nil {
		return nil, nil, err
	}
	cfg, err := p.Pool(spec.Pool)
	if err != nil {
		return nil, nil, err
	}
	src := &campaignSource{id: id, spec: spec, log: log, cfg: cfg, sawEnd: endedOnce(id)}
	src.connect = func(ctx context.Context) (campaignHub, error) {
		c, err := poolctl.New(ctx, cfg, logx.Home())
		if err != nil {
			return nil, err
		}
		if _, err := upQuiet(ctx, c); err != nil { // the grid reconnects under the dashboard: no spinner
			c.Close()
			return nil, err
		}
		return c, nil
	}
	st, err := src.state()
	if err != nil {
		return nil, nil, err
	}
	if campaign.Summarize(spec, st).State != "running" {
		src.ended, src.feed = true, loadFeed(id)
		return src, src.close, nil
	}
	if src.c, err = src.connect(ctx); err != nil {
		return nil, nil, err
	}
	return src, src.close, nil
}

// close releases the hub the view holds now, if any, and has a reconnect
// still under way close the one it opens.
func (s *campaignSource) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.c != nil {
		s.c.Close()
		s.c = nil
	}
}

// hub is the pool's hub while the view reads it live, and whether the
// view reads only what is on disk.
func (s *campaignSource) hub() (c campaignHub, ended bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c, s.ended
}

// clock is the time now, by the source's clock.
func (s *campaignSource) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// workers is how many worker pods the campaign has, while the view reads
// its pool live.
func (s *campaignSource) workers() int {
	c, ended := s.hub()
	if c == nil || ended {
		return 0
	}
	reg, err := c.Registry()
	if err != nil {
		return 0 // no registry yet: none known
	}
	return len(reg.Workers(s.id))
}

// stale says the campaign runs again and the view could not reconnect.
func (s *campaignSource) stale() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lost
}

func (s *campaignSource) setFeed(ds []pool.Discovery) {
	s.mu.Lock()
	s.feed = ds
	s.mu.Unlock()
}

// feedCopy is the feed as of now: a refresh replaces it, never edits it.
func (s *campaignSource) feedCopy() []pool.Discovery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.feed
}

func (s *campaignSource) setLive(live map[string]pool.Status) {
	s.mu.Lock()
	s.live = live
	s.mu.Unlock()
}

// liveOf is agent's status at the last refresh, if it ran then.
func (s *campaignSource) liveOf(agent string) (pool.Status, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.live[agent]
	return st, ok
}

// Reconnect is r in a view that could not reconnect: the next refresh
// tries once more.
func (s *campaignSource) Reconnect() { s.again.Store(true) }

// reach is the hub to read live from, nil when the view reads only what
// is on disk: the campaign has ended, or runs again out of reach. A
// campaign that has ended and runs again (a retry restarted it) gets a
// new hub connection: the view may have opened with none, and one from
// before the end may point at a hub that was stopped since. When that
// fails the view says so and keeps what it has; only r tries again, so a
// refresh every few seconds does not start a connection each time.
func (s *campaignSource) reach(ctx context.Context, running bool) campaignHub {
	s.mu.Lock()
	if !running {
		s.ended, s.lost = true, false
	}
	s.sawEnd = s.sawEnd || s.ended
	c, ended, lost, fails := s.c, s.ended, s.lost, s.fails
	s.mu.Unlock()
	switch {
	case !running:
		return nil
	case !ended:
		return c
	case s.connect == nil: // a source given no pool to reach reads the disk
		return nil
	case lost && !s.again.Swap(false):
		return nil
	}
	return s.redial(ctx, fails)
}

// redial opens a new hub connection for a campaign that runs again, one
// refresh at a time. fails is how many dials had failed when the caller
// chose to dial: one that failed while it waited its turn answers for it
// too. A view closed meanwhile keeps no hub.
func (s *campaignSource) redial(ctx context.Context, fails int) campaignHub {
	s.dial.Lock()
	defer s.dial.Unlock()
	s.mu.Lock()
	c, ended, stop := s.c, s.ended, s.closed || s.fails != fails
	s.mu.Unlock()
	switch {
	case !ended: // another refresh reconnected meanwhile
		return c
	case stop:
		return nil
	}
	fresh, err := s.connect(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil:
		logx.For("campaign").Warn("reconnect the campaign's view", "campaign", s.id, "err", err)
		s.lost, s.fails = true, s.fails+1
		return nil
	case s.closed: // the view was closed while it dialled
		fresh.Close()
		return nil
	}
	if s.c != nil {
		s.c.Close()
	}
	s.c, s.ended, s.lost = fresh, false, false
	return fresh
}

// resultsSay says the results on this machine speak for whether done
// unit us left an answer. For a unit whose done event says (Checked) they
// only word its line, once the campaign has ended. For one no done event
// has judged they are all there is, as `lattice campaign retry --hollow`
// reads them, from the campaign's first end on: they came home then, and
// still stand while a retry makes the campaign run again. Before any end
// they do not say: results fetched while a unit ran may be half written.
func (s *campaignSource) resultsSay(us campaign.UnitState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if us.Checked {
		return s.ended && us.NoAnswer
	}
	return s.ended || s.sawEnd
}

// endedOnce says campaign id has ended before: it kept its discoveries
// then (campaign.FeedFile), and its results came home.
func endedOnce(id string) bool {
	_, err := os.Stat(filepath.Join(campaign.Dir(logx.Home(), id), campaign.FeedFile))
	return err == nil
}

// poll reads the live pods and the discovery feed from the hub while the
// campaign runs. Once it has ended the view stops asking: the last feed
// stays, replaced by the one the campaign kept when it ended.
func (s *campaignSource) poll(ctx context.Context, st *campaign.State) (map[string]pool.Status, error) {
	live := map[string]pool.Status{}
	c := s.reach(ctx, campaign.Summarize(s.spec, st).State == "running")
	if c == nil {
		if kept := loadFeed(s.id); len(kept) > 0 {
			s.setFeed(kept)
		}
		return live, nil
	}
	sts, err := c.Index(ctx)
	if err != nil {
		return nil, err
	}
	for _, x := range sts {
		live[x.Name] = x
	}
	if r, err := pod.Index(localRoot(s.id)); err == nil { // the laptop's box, when it has one
		for _, x := range r.Agents {
			live[x.Name] = x
		}
	}
	ds, err := c.Feed(ctx, s.id, feedSize)
	if err != nil {
		return nil, err
	}
	s.setFeed(ds)
	return live, nil
}

// saveFeed keeps campaign id's discoveries at its end (campaign.FeedFile).
func saveFeed(ctx context.Context, c *poolctl.Ctl, id string) error {
	ds, err := c.Feed(ctx, id, feedSize)
	if err != nil {
		return err
	}
	b, err := json.Marshal(withLaptopRecords(id, ds))
	if err != nil {
		return fmt.Errorf("feed: %w", err)
	}
	if err := os.WriteFile(filepath.Join(campaign.Dir(logx.Home(), id), campaign.FeedFile), b, 0o644); err != nil {
		return fmt.Errorf("feed: %w", err)
	}
	return nil
}

// loadFeed is the discoveries campaign id kept when it ended, with the
// laptop's own change records; none for a campaign from before lattice
// kept them.
func loadFeed(id string) []pool.Discovery {
	return withLaptopRecords(id, campaign.KeptFeed(logx.Home(), id))
}

// withLaptopRecords adds to ds the laptop's own change records (agent
// lattice: dismisses) that the volume's feed lacks, by ID. A dismiss made
// after the last sync, or in a campaign no runner drove, is only in the
// laptop's box.
func withLaptopRecords(id string, ds []pool.Discovery) []pool.Discovery {
	own, err := pod.Feed(campaign.LocalRoot(logx.Home(), id), id, 0)
	if err != nil || len(own) == 0 {
		return ds
	}
	have := make(map[string]bool, len(ds))
	for _, d := range ds {
		have[d.ID] = true
	}
	out := slices.Clone(ds)
	for _, d := range own {
		if d.Agent == laptopAgent && !have[d.ID] {
			out = append(out, d)
		}
	}
	if len(out) > len(ds) { // the feed is newest first
		slices.SortStableFunc(out, func(a, b pool.Discovery) int { return b.At.Compare(a.At) })
	}
	return out
}
