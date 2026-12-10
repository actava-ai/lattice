package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/lattice"
)

// homeSource is the dashboard lattice grid opens on:
// this session's campaigns as cells, running ones first, read from local
// files only, so an idle dashboard costs nothing on the pool's provider. ⏎ opens a
// campaign's own grid; a campaign that starts opens by itself. As lattice
// grid starts afresh, so does its dashboard: a campaign that ended before
// since is left out (lattice campaign ls lists it, lattice grid <id> opens it).
type homeSource struct {
	home string
	// since is when this session's dashboard started; zero shows every
	// campaign. named is the campaign lattice grid was given, shown however
	// old it is.
	since time.Time
	named string
	// f reads the local agents (grid_local.go); nil shows campaigns only.
	f  *lattice.Lattice
	mu sync.Mutex
	// local is the last read of the local agents, reading whether a read
	// is under way: a read waits on the board's lock behind every other
	// lattice process, seconds at times, and campaigns don't wait for it.
	local   []*board.Agent
	reading bool
	// first is a campaign to open at once (lattice grid <id>); running is
	// the newest running campaign at the last refresh, seen the one Follow
	// last handed out; checked is when running was last read.
	first, running, seen string
	checked              time.Time
	quota                quotaReader // r on the accounts page
	// earlier says the cells hold the campaigns from before this session
	// too (e); folds keeps each campaign's fold until its log changes.
	earlier bool
	folds   foldCache
}

// homeCampaign is one campaign as the dashboard sees it.
type homeCampaign struct {
	id   string
	sum  campaign.Summary
	st   *campaign.State
	at   time.Time // its log's last change: when it started, progressed or ended
	fold homeFold
	// earlier says it is from before this session.
	earlier bool
}

func (s *homeSource) Every() time.Duration { return 3 * time.Second }

// campaigns is every campaign on this machine, running first, then the
// newest; those from before this session say so.
func (s *homeSource) campaigns() []homeCampaign {
	ids, _ := campaign.List(s.home)
	var out []homeCampaign
	for _, id := range ids {
		f, ok := s.folds.fold(s.home, id)
		if !ok || f.st == nil {
			continue
		}
		c := homeCampaign{id: id, sum: campaign.Status(s.home, id, f.spec, f.st), st: f.st, at: f.logMod, fold: f}
		c.earlier = !s.inSession(c)
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b homeCampaign) int {
		if ar, br := a.sum.State == "running", b.sum.State == "running"; ar != br {
			if ar {
				return -1
			}
			return 1
		}
		return b.at.Compare(a.at)
	})
	return out
}

// inSession is whether c belongs on this session's dashboard: it is
// running, it was named, or its log changed since the session started.
func (s *homeSource) inSession(c homeCampaign) bool {
	return s.since.IsZero() || c.sum.State == "running" || c.id == s.named || !c.at.Before(s.since)
}

func (s *homeSource) Snapshot(context.Context) (gridview.Snapshot, error) {
	cs, earlier := splitEarlier(s.campaigns())
	snap := gridview.Snapshot{Taken: time.Now(), Title: s.title(), Noun: "campaign", RecentTitle: "Ended this session", TileH: homeTileH,
		AlertsTitle: "Stopped or failing"}
	local := s.localAgents()
	if c, ok := localHomeCell(local); ok {
		snap.Cells = append(snap.Cells, c) // first: they are the user's own, on this machine
	}
	tally := tallyAgents(local)
	for _, c := range cs {
		tally.addCampaign(c.sum)
		snap.Cells = append(snap.Cells, homeCampaignCell(c))
		switch {
		case c.sum.State == "running" && c.sum.Failed > 0:
			snap.Alerts = append(snap.Alerts, gridview.Item{Unit: c.id, State: gridview.Failed, At: c.at,
				Text: unitsFailed(c.sum.Failed) + " so far"})
		case c.sum.State == campaign.RunnerStopped:
			snap.Alerts = append(snap.Alerts, gridview.Item{Unit: c.id, State: gridview.Waiting, At: c.at,
				Text: campaign.RunnerStopped + ": " + campaign.ResumeHint(c.id)})
		case c.sum.State != "running" && len(snap.Recent) < 8:
			snap.Recent = append(snap.Recent, gridview.Item{Unit: c.id, State: homeCell(c.sum), At: c.at, Text: homeRecent(c)})
		}
	}
	snap.State, snap.Count = tally.pulse()
	// Always, not only while a campaign runs: before starting
	// one is when the user asks how much quota is left.
	snap.Accounts = s.accounts(cs, snap.Taken)
	snap.Home = s.homeOf(cs, earlier, snap.Taken)
	if snap.Home.EarlierShown {
		for _, c := range earlier {
			snap.Cells = append(snap.Cells, homeCampaignCell(c))
		}
	}
	s.mu.Lock()
	s.running, s.checked = newestRunning(cs), time.Now()
	s.mu.Unlock()
	return snap, nil
}

// accounts is every account's state and quota, for the accounts line and
// page: cells counted over cs, which holds every
// running campaign.
func (s *homeSource) accounts(cs []homeCampaign, now time.Time) []accounts.Entry {
	use := accounts.Usage{Running: map[string]int{}, Braked: map[string]bool{}}
	for _, c := range cs {
		campaign.AddUsage(use, s.home, c.id, c.st)
	}
	return accountEntries(s.home, use, now)
}

// ReadQuota reads account name's quota again (r on the accounts page).
func (s *homeSource) ReadQuota(ctx context.Context, name string) error {
	return s.quota.read(ctx, s.home, name)
}

// localWait is how long a refresh waits for the local agents before it
// shows the last read of them.
const localWait = 300 * time.Millisecond

// localAgents is the local agents, read in the background: a read that
// takes longer than localWait shows on a later refresh.
func (s *homeSource) localAgents() []*board.Agent {
	if s.f == nil { // no lattice to read: what local holds, nothing but in a test
		return s.local
	}
	s.mu.Lock()
	if s.reading { // the last read is still waiting: show what it had
		defer s.mu.Unlock()
		return s.local
	}
	s.reading = true
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		as := localAgents(s.f)
		s.mu.Lock()
		s.local, s.reading = as, false
		s.mu.Unlock()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(localWait):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.local
}

// homeTileH is a home tile's height: its border, its head and two lines,
// all a campaign's cell says.
const homeTileH = 5

// title names what the dashboard shows: this session (from when it
// started, Home.Since says), or every campaign.
func (s *homeSource) title() string {
	if s.since.IsZero() {
		return "All campaigns"
	}
	return "This session"
}

// newestRunning is the first running campaign of cs, which campaigns sorts
// running first and newest first.
func newestRunning(cs []homeCampaign) string {
	if len(cs) > 0 && cs[0].sum.State == "running" {
		return cs[0].id
	}
	return ""
}

// addCampaign counts a campaign of the home view into t, as one thing: a
// running one with failed units is an error, one whose runner stopped is
// waiting on the user, and one that runs is working.
func (t *agentTally) addCampaign(sum campaign.Summary) {
	switch {
	case sum.State == "running" && sum.Failed > 0:
		t.errors++
	case sum.State == campaign.RunnerStopped:
		t.waiting++
	case sum.State == "running":
		t.working++
	}
}

// homeCell is a campaign's cell state. A running campaign is a working
// cell even with failed units: its units still run, and the failures show
// in its line and its name (homeCampaignCell).
func homeCell(sum campaign.Summary) string {
	switch {
	case sum.State == campaign.RunnerStopped:
		return gridview.Waiting
	case sum.State == "running":
		return gridview.Working
	case sum.State == "finished" && sum.Failed == 0 && sum.Skipped == 0:
		return gridview.Done
	case sum.State == "finished":
		return gridview.Recovered
	}
	return gridview.Skipped // stopped, or out of budget
}

// homeWord is the word a campaign's cell shows for its state. Two states
// never share a word, or the legend would say "■ 1 finished  ◆ 1 finished".
func homeWord(sum campaign.Summary) string {
	if homeCell(sum) == gridview.Recovered {
		if sum.Failed > 0 {
			return "finished, with failures"
		}
		return "finished, with skips"
	}
	return sum.State
}

// homeCampaignCell is a campaign as a cell: a running one with failed units
// is a working cell with `· N ✖` in its line, its name in the Error colour
// and, in its tile, a progress bar over "37/47 · 1 ✖ · $71 of $150".
func homeCampaignCell(c homeCampaign) gridview.Cell {
	sum := c.sum
	cell := gridview.Cell{ID: c.id, State: homeCell(sum), Line: homeLine(sum), Word: homeWord(sum), Site: homeSite(c)}
	cell.Bar = &gridview.Progress{Planned: sum.Planned, Done: sum.Done, Failed: sum.Failed, Skipped: sum.Skipped, Running: sum.Running, Queued: sum.Pending}
	if sum.State == "running" {
		cell.Alert = sum.Failed > 0
		head := fmt.Sprintf("%d/%d", sum.Done, sum.Planned) + failedMark(sum) + " · "
		cell.Brief, cell.BriefShort = head+homeSpend(sum, true), head+homeSpend(sum, false)
	}
	return cell
}

// failedMark is " · N ✖" for a campaign with failed units, else "".
func failedMark(sum campaign.Summary) string {
	if sum.Failed == 0 {
		return ""
	}
	return fmt.Sprintf(" · %d ✖", sum.Failed)
}

// homeSpend is "$71 of $150" for a campaign with a budget, else "$71":
// whole dollars from ten up, as a tile has little room.
func homeSpend(sum campaign.Summary, withBudget bool) string {
	dollars := func(v float64) string {
		if v >= 10 {
			return fmt.Sprintf("$%.0f", v)
		}
		return gridview.Money(v)
	}
	if withBudget && sum.BudgetUSD > 0 {
		return dollars(sum.SpentUSD) + " of " + dollars(sum.BudgetUSD)
	}
	return dollars(sum.SpentUSD)
}

// counted is n of noun in words: "1 campaign", "3 campaigns".
func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return gridview.Count(n) + " " + noun + "s"
}

// unitsFailed is "1 unit failed", "3 units failed".
func unitsFailed(n int) string { return counted(n, "unit") + " failed" }

func homeLine(sum campaign.Summary) string {
	if sum.State == "running" {
		return fmt.Sprintf("%d working · %d/%d done", sum.Running, sum.Done, sum.Planned) + failedMark(sum) + " · " + gridview.Money(sum.SpentUSD)
	}
	// The state column already says how it ended.
	return fmt.Sprintf("%d/%d done · %s", sum.Done, sum.Planned, gridview.Money(sum.SpentUSD))
}

// homeRecent is an ended campaign's line: how it ended and its report's
// headline when it brought one home.
func homeRecent(c homeCampaign) string {
	line := fmt.Sprintf("%s %d/%d · %s", c.sum.State, c.sum.Done, c.sum.Planned, gridview.Money(c.sum.SpentUSD))
	if h := c.fold.headline; h != "" {
		line += " · " + h
	}
	return line
}

func (s *homeSource) Detail(context.Context, string) (gridview.Detail, error) {
	return gridview.Detail{}, errors.New("a campaign opens into its own grid")
}

func (s *homeSource) Peek(context.Context, string) (string, error) {
	return "", errors.New("no agent here: open a campaign")
}

func (s *homeSource) Attach(string) *exec.Cmd { return nil }

// Open is campaign id's own grid, or the local agents' view.
func (s *homeSource) Open(ctx context.Context, id string) (gridview.Source, func(), error) {
	if id == localCell {
		if s.f == nil {
			return nil, nil, errNoLocal
		}
		return &localSource{f: s.f}, func() {}, nil
	}
	src, done, err := openCampaignSource(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return src, done, nil
}

// Follow is the campaign to show by itself: the one lattice grid was given,
// then each campaign that starts running. A campaign that ends stays on
// screen until the user leaves it or another one starts. While a campaign
// is open the home view does not refresh, so Follow reads the campaigns
// itself once its last read is older than a refresh.
func (s *homeSource) Follow() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.checked) >= s.Every() {
		s.running, s.checked = newestRunning(s.campaigns()), time.Now()
	}
	if s.first != "" {
		id := s.first
		s.first, s.seen = "", s.running
		return id
	}
	if s.running == s.seen {
		return ""
	}
	s.seen = s.running
	return s.running
}
