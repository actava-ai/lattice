package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// feedSize is how many discoveries a view reads each refresh: all of them,
// so a retraction is read with the finding it targets.
const feedSize = 0

// viewOpen is the --open cell of a --once frame.
var viewOpen string

// viewFlags takes --once WxH (print one frame and exit) and --open CELL
// (with that cell's detail open).
func viewFlags(args []string) (rest []string, w, h int, once bool, err error) {
	for i := 0; i < len(args); i++ {
		if args[i] == "--open" && i+1 < len(args) {
			viewOpen = args[i+1]
			i++
			continue
		}
		if args[i] != "--once" {
			rest = append(rest, args[i])
			continue
		}
		if i+1 >= len(args) {
			return nil, 0, 0, false, usageWhy("--once takes a size WxH, such as 120x40")
		}
		if _, err := fmt.Sscanf(args[i+1], "%dx%d", &w, &h); err != nil || w < 20 || h < 10 {
			return nil, 0, 0, false, usageWhy("--once takes a size WxH of at least 20x10, such as 120x40")
		}
		once = true
		i++
	}
	return rest, w, h, once, nil
}

func showView(ctx context.Context, src gridview.Source, w, h int, once bool) error {
	if !once {
		return gridview.Run(ctx, src, gridview.Options{}) // on its own: q quits
	}
	out, err := gridview.Frame(ctx, src, w, h, viewOpen)
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

func campaignView(ctx context.Context, args []string) error {
	args, w, h, once, err := viewFlags(args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return oneID(args)
	}
	src, done, err := openSourceShown(ctx, args[0])
	if err != nil {
		return err
	}
	defer done()
	return showView(ctx, src, w, h, once)
}

func poolView(ctx context.Context, c *poolctl.Ctl, args []string) error {
	w, h, once, err := poolViewArgs(args)
	if err != nil {
		return err
	}
	if _, err := up(ctx, c); err != nil {
		return err
	}
	return showView(ctx, &poolSource{c: c}, w, h, once)
}

// attachCmd runs `lattice pool attach` in this terminal.
func attachCmd(poolName, agent string) *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		self = "lattice"
	}
	return exec.Command(self, "pool", "attach", poolName, agent) //nolint:noctx // tea.ExecProcess owns the process for the user's session
}

func (s *campaignSource) Every() time.Duration {
	if len(s.spec.Units) > 1000 {
		return 8 * time.Second
	}
	return 3 * time.Second
}

func (s *campaignSource) state() (*campaign.State, error) {
	evs, err := s.log.Read()
	return campaign.Replay(s.spec, evs), err
}

func (s *campaignSource) Snapshot(ctx context.Context) (gridview.Snapshot, error) {
	evs, err := s.log.Read()
	if err != nil {
		return gridview.Snapshot{}, err
	}
	st := campaign.Replay(s.spec, evs)
	live, err := s.poll(ctx, st)
	if err != nil {
		return gridview.Snapshot{}, err
	}
	fs := campaign.FoldFeed(st, s.feedCopy())
	snap := gridview.Snapshot{Taken: s.clock()}
	sum := campaign.Summarize(s.spec, st)
	lat := s.latticeOf(st, live, fs, sum.State, snap.Taken)
	snap.Cells, snap.Bands = lat.cells, lat.bands
	hollow, codex := lat.hollow, lat.codex
	s.setLive(live)
	snap.State = sum.State
	// Paused or without a runner, its pods still run what they hold: the
	// strip shows them until the campaign ends.
	snap.Now = sum.State == "running"
	snap.Stale = s.stale()
	snap.Title = "Campaign " + s.id
	snap.Where = fmt.Sprintf("pool %s, %d worker pods", s.spec.Pool, s.workers())
	if codex > 0 {
		snap.Where += fmt.Sprintf(", %d units on Codex", codex)
	}
	snap.Report = s.reportTitle()
	if snap.Report == "" && sum.State != "running" {
		snap.NoReport = s.noReport(st)
	}
	snap.Alerts, snap.Recent = campaignItems(s.spec, st, fs, snap.Taken)
	snap.Alerts = append(snap.Alerts, hollowItems(hollow)...)
	snap.Accounts = accountEntries(logx.Home(), campaign.AccountUsage(logx.Home()), snap.Taken)
	snap.AlertsTitle = alertsTitle(len(snap.Alerts)-len(hollowItems(hollow)), len(hollow))
	if sum.State != "running" {
		snap.Where = "pool " + s.spec.Pool
		out := endedOutcome(sum, len(hollow), evs, len(snap.Recent), snap.Taken)
		snap.Summary, snap.Outcome = out.Text(), &out
	}
	unattended := sum.State == "running" && campaign.Unattended(logx.Home(), s.id, st)
	snap.Stats, snap.Progress = campaignStats(sum, len(hollow), st, evs, st.Paused || unattended, snap.Taken)
	switch {
	case sum.State != "running":
	case unattended:
		snap.State, snap.Hint = campaign.RunnerStopped, campaign.ResumeHint(s.id)
		if st.Paused {
			snap.Hint = "paused · " + snap.Hint
		}
	default:
		snap.StateNote, snap.StateHeld = stateNote(campaign.Dir(logx.Home(), s.id), st, sum.Running)
		snap.Rules = s.spec.WatchRules()
	}
	return snap, nil
}

// highUnits are the units with an open finding flagged high: a stale or
// withdrawn one flags no cell.
func highUnits(fs []findings.Finding) map[string]bool {
	high := map[string]bool{}
	for _, f := range fs {
		if f.Status == findings.Open && f.Importance == pool.High {
			high[f.Unit] = true
		}
	}
	return high
}

// unitLines is each unit's representative finding's headline, for its
// cell's line: its newest open one flagged high, else its newest open one,
// as the Results table picks it; change records and stale
// findings never show there.
func unitLines(fs []findings.Finding) map[string]string {
	lines, at, high := map[string]string{}, map[string]time.Time{}, map[string]bool{}
	for _, f := range fs {
		if f.Status != findings.Open {
			continue
		}
		h := f.Importance == pool.High
		t, ok := at[f.Unit]
		if !ok || h && !high[f.Unit] || h == high[f.Unit] && f.At.After(t) {
			lines[f.Unit], at[f.Unit], high[f.Unit] = f.Headline, f.At, h
		}
	}
	return lines
}

// campaignItems is a campaign's Failed list, its units out of attempts a
// line a cause, most first, and its findings, open ones
// flagged high first, ★, while it runs as after it ends. One
// that no longer stands (from an earlier attempt, retracted, dismissed)
// follows them, dimmed, with why. A unit waiting on an answer is
// not listed: at a campaign's scale no one gives it one, and its cell
// shows ●.
func campaignItems(spec campaign.Spec, st *campaign.State, fs []findings.Finding, now time.Time) (failed, recent []gridview.Item) {
	for _, f := range fs {
		us := st.Units[f.Unit]
		it := gridview.Item{ID: f.Short, Kind: f.Kind, Unit: f.Unit, At: f.At, Text: f.Headline, State: gridview.Done, Local: us.Box == campaign.LocalBox, Evidence: f.Evidence, UnitNow: unitNow(us)}
		if f.Status != findings.Open {
			it.Status, it.Why = f.Status, f.Why
		} else if f.Importance == pool.High {
			it.State = gridview.Found
		}
		recent = append(recent, it)
	}
	for _, g := range campaign.FailedGroups(spec, st, now) {
		us := st.Units[g.Units[0]]
		it := gridview.Item{Unit: g.Units[0], State: gridview.Failed, Text: g.Cause, Units: g.Units, Group: g.Key, Local: us.Box == campaign.LocalBox}
		if len(g.Units) == 1 { // a unit alone says its whole note
			it.Text, it.Units = fmt.Sprintf("failed after %d attempts: %s", us.Attempts, us.Note), nil
		}
		failed = append(failed, it)
	}
	return failed, recent
}

// unitNow is a unit's state as a finding's detail says it: "done, attempt
// 1", "retrying", "queued".
func unitNow(us campaign.UnitState) string {
	switch {
	case us.State == campaign.Pending && us.Fails > 0:
		return "retrying"
	case us.State == campaign.Pending || us.State == "":
		return "queued"
	case us.Attempts == 0:
		return us.State
	}
	return fmt.Sprintf("%s, attempt %d", us.State, us.Attempts)
}

// cellLines is the most units whose answers a refresh reads for their
// cells' lines; past it a cell is too small to show one.
const cellLines = 1000

// unitLine is a unit's latest update for its cell: the agent's last screen
// line while it runs, else its representative finding, its answer's
// headline or why it failed.
func (s *campaignSource) unitLine(id string, us campaign.UnitState, live map[string]pool.Status, found map[string]string) string {
	switch us.State {
	case campaign.Running:
		return runningLine(live[us.Agent])
	case campaign.Failed, campaign.Skipped:
		return us.Note
	case campaign.Done:
		// Its result: its representative finding, else its answer's
		// headline.
		if f := found[id]; f != "" {
			return f
		}
		dir := filepath.Join(campaign.ResultsDir(logx.Home(), s.id), id)
		if len(s.spec.Units) <= cellLines {
			if h := campaign.Headline(dir); h != "" {
				return h
			}
		}
		if len(s.spec.Units) <= cellLines && s.resultsSay(us) && campaign.CameHomeEmpty(dir) {
			return noSummary // every unit leaves one, so say it is missing
		}
		return live[us.Agent].Line
	}
	if us.Fails > 0 {
		return "retrying: " + us.Note
	}
	return ""
}

// queuedWhy is what a queued unit of a running campaign waits for: its
// needs not yet met (as the scheduler counts them), a resume, an account
// after one turned it away, else a slot. The runner records
// no other reason (a box's memory), so the view does not guess one.
func queuedWhy(spec campaign.Spec, st *campaign.State, u campaign.Unit, ids map[string]bool, now time.Time) string {
	left := campaign.NeedsLeft(spec, st, u)
	us := st.Units[u.ID]
	switch {
	case len(left) > 0 && len(u.Needs) == 1:
		return "needs " + u.Needs[0]
	case len(left) > 0:
		return fmt.Sprintf("needs %d of %d units", len(left), len(u.Needs))
	case st.Paused:
		return "paused, no new starts"
	case us.Refused > 0:
		return "turned away: " + campaign.Cause(us, ids, now) + ", waits for an account"
	}
	return "waiting for a slot"
}

func (s *campaignSource) Peek(ctx context.Context, agent string) (string, error) {
	if b, err := os.ReadFile(localScreen(s.id, agent)); err == nil {
		return tailLines(string(b), 60), nil // a unit on this laptop: its output is its screen
	}
	c, _ := s.hub()
	if c == nil {
		return "", errors.New("the campaign has ended: its agents are gone")
	}
	return c.Peek(ctx, agent)
}
func (s *campaignSource) Attach(agent string) *exec.Cmd { return attachCmd(s.spec.Pool, agent) }

type poolSource struct {
	c    *poolctl.Ctl
	sts  []pool.Status
	feed []pool.Discovery
}

func (s *poolSource) Every() time.Duration { return 3 * time.Second }

var poolCell = map[string]string{
	pool.Starting: gridview.Working, pool.Working: gridview.Working, pool.Idle: gridview.Idle,
	pool.Waiting: gridview.Waiting, pool.Error: gridview.Failed, pool.Done: gridview.Done,
	pool.Failed: gridview.Failed, pool.Lost: gridview.Failed,
}

func (s *poolSource) Snapshot(ctx context.Context) (gridview.Snapshot, error) {
	sts, err := s.c.Index(ctx)
	if err != nil {
		return gridview.Snapshot{}, err
	}
	if _, err := s.c.RouteMail(ctx); err != nil {
		return gridview.Snapshot{}, err
	}
	name := s.c.Cfg.Name
	if s.feed, err = s.c.Feed(ctx, name, feedSize); err != nil {
		return gridview.Snapshot{}, err
	}
	s.sts = sts
	return poolSnapshot(name, sts, s.feed), nil
}

// poolSnapshot is a pool's agents as a snapshot: one cell per agent.
func poolSnapshot(name string, sts []pool.Status, feed []pool.Discovery) gridview.Snapshot {
	boxes := map[string]bool{}
	snap := gridview.Snapshot{Taken: time.Now(), State: "running", Noun: "agent", Findings: true}
	for _, st := range sts {
		boxes[st.Sandbox] = true
		snap.Cells = append(snap.Cells, gridview.Cell{ID: st.Name, State: poolCell[st.State], Line: st.Line, Agent: st.Name, Live: !st.Finished()})
	}
	snap.Alerts, snap.Recent = poolItems(sts, feed)
	snap.AlertsTitle = "Failed or stuck"
	snap.Title = fmt.Sprintf("Pool %s · %d sandboxes", name, len(boxes))
	snap.Stats = poolCards(pool.Summarize(name, sts))
	return snap
}

// poolCards are a pool's cards; those that stand for cell states filter
// the map when clicked, as a campaign's do.
func poolCards(sum pool.Summary) []gridview.Stat {
	return []gridview.Stat{
		{Label: "Agents", Value: gridview.Count(sum.Agents), States: gridview.Order}, // every state: it clears a filter
		{Label: "Working", Value: gridview.Count(sum.States[pool.Working] + sum.States[pool.Starting]), States: []string{gridview.Working}},
		{Label: "Waiting", Value: gridview.Count(sum.States[pool.Waiting]), States: []string{gridview.Waiting}},
		{Label: "Done", Value: gridview.Count(sum.States[pool.Done]), States: []string{gridview.Done}},
		{Label: "Spend", Value: gridview.Money(sum.SpendUSD)},
	}
}

// poolItems is a pool's agents in error, failed or lost, and its findings,
// those flagged high first, ★. A waiting agent is not listed: its
// cell shows ●.
func poolItems(sts []pool.Status, feed []pool.Discovery) (stuck, recent []gridview.Item) {
	for _, st := range sts {
		switch st.State {
		case pool.Error, pool.Failed, pool.Lost:
			stuck = append(stuck, gridview.Item{Unit: st.Name, State: poolCell[st.State], At: st.Since, Text: st.State + ": " + st.Line})
		}
	}
	for _, f := range findings.Fold(feed, nil) { // open first, flagged ★ leading; withdrawn ones listed as such
		it := gridview.Item{ID: f.Short, Kind: f.Kind, Unit: f.Agent, At: f.At, Text: f.Headline, State: gridview.Done, Evidence: f.Evidence}
		if f.Status != findings.Open {
			it.Status, it.Why = f.Status, f.Why
		} else if f.Importance == pool.High {
			it.State = gridview.Found
		}
		recent = append(recent, it)
	}
	return stuck, recent
}

func (s *poolSource) Detail(_ context.Context, id string) (gridview.Detail, error) {
	for _, st := range s.sts {
		if st.Name == id {
			return gridview.Detail{
				Agent: id, Live: !st.Finished(),
				Lines: []string{fmt.Sprintf("%s for %s · sandbox %s · $%.3f", st.State, time.Since(st.Since).Round(time.Second), st.Sandbox, st.SpendUSD), "last line: " + st.Line},
			}, nil
		}
	}
	return gridview.Detail{}, fmt.Errorf("no agent %s", id)
}

func (s *poolSource) Peek(ctx context.Context, agent string) (string, error) {
	return s.c.Peek(ctx, agent)
}
func (s *poolSource) Attach(agent string) *exec.Cmd { return attachCmd(s.c.Cfg.Name, agent) }

// orDash is s, or "-" when it is empty.
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// isCodex says whether goal unit u runs on Codex.
func isCodex(u campaign.Unit) bool { return u.Goal != "" && u.Tool == campaign.ToolCodex }

// orModel is " · model m", or "" for the tool's default.
func orModel(m string) string {
	if m == "" {
		return ""
	}
	return " · model " + m
}
