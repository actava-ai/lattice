package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
)

func TestLoadFeedRebuildsIDs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	old := []pool.Discovery{
		{At: time.Unix(5, 7), Agent: "a1", Headline: "x"},
		{At: time.Unix(6, 0), Agent: "a2", Headline: "y", ID: "kept"},
	}
	dir := campaign.Dir(home, "c1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(dir, campaign.FeedFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadFeed("c1")
	if len(got) != 2 {
		t.Fatalf("loadFeed = %+v", got)
	}
	if want := strings.TrimSuffix(pool.FeedName("a1", time.Unix(5, 7)), ".json"); got[0].ID != want {
		t.Errorf("ID = %q, want %q", got[0].ID, want)
	}
	if got[1].ID != "kept" {
		t.Errorf("existing ID overwritten: %q", got[1].ID)
	}
}

// A dismiss written after the last sync lives only in the laptop's box:
// the kept feed (saved or loaded) still carries it and the finding folds
// dismissed.
func TestKeptFeedCarriesTheLaptopsDismiss(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	at := time.Unix(100, 0).UTC()
	f := pool.Discovery{At: at, Agent: "a1", Headline: "x", Campaign: "c1"}
	f.ID = strings.TrimSuffix(pool.FeedName(f.Agent, f.At), ".json")
	d := pool.Discovery{At: at.Add(time.Second), Agent: laptopAgent, Campaign: "c1", Action: "dismiss", Target: f.ID, Reason: "wrong"}
	if _, err := pod.Discover(campaign.LocalRoot(home, "c1"), d); err != nil {
		t.Fatal(err)
	}
	dir := campaign.Dir(home, "c1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal([]pool.Discovery{f})
	if err := os.WriteFile(filepath.Join(dir, campaign.FeedFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadFeed("c1")
	if len(got) != 2 {
		t.Fatalf("loadFeed = %+v, want the finding and the dismiss", got)
	}
	for _, fd := range findings.Fold(got, nil) {
		if fd.ID == f.ID && fd.Status != findings.Dismissed {
			t.Errorf("status = %v, want dismissed", fd.Status)
		}
	}
	if again := withLaptopRecords("c1", got); len(again) != 2 {
		t.Errorf("merging twice duplicated: %d", len(again))
	}
}

// fakeHub stands in for a pool's hub: the statuses its pods report.
type fakeHub struct {
	sts    []pool.Status
	closed int
}

func (h *fakeHub) Index(context.Context) ([]pool.Status, error)                { return h.sts, nil }
func (h *fakeHub) Feed(context.Context, string, int) ([]pool.Discovery, error) { return nil, nil }
func (h *fakeHub) Registry() (poolctl.Registry, error)                         { return poolctl.Registry{}, nil }
func (h *fakeHub) Peek(context.Context, string) (string, error)                { return "screen", nil }
func (h *fakeHub) ReadFile(context.Context, string, int) (string, error)       { return "", nil }
func (h *fakeHub) Close()                                                      { h.closed++ }

const reconnectSpec = "[campaign]\npool = \"p\"\nretries = \"0\"\nunit_time = \"2h\"\n\n[unit.a]\ngoal = \"x\"\n\n[unit.b]\ngoal = \"y\"\n"

// endedView is the view of campaign c1, with spec and evs in its log, as
// it opens once the campaign has ended: no hub, and connect the way to
// one.
func endedView(t *testing.T, spec string, connect func(context.Context) (campaignHub, error), evs ...campaign.Event) (*campaignSource, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	writeSpecCampaign(t, home, "c1", spec, "")
	s, log, err := campaign.Load(home, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Append(evs...); err != nil {
		t.Fatal(err)
	}
	return &campaignSource{id: "c1", spec: s, log: log, ended: true, feed: loadFeed("c1"), connect: connect}, home
}

// reconnectSource is that view of a campaign where a ended without a
// result, b left an answer, and what came home holds no answer of a's.
func reconnectSource(t *testing.T, connect func(context.Context) (campaignHub, error)) (*campaignSource, string) {
	t.Helper()
	at := time.Now().UTC().Add(-3 * time.Hour)
	src, home := endedView(t, reconnectSpec, connect,
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: "c1-a-1", Box: "c1-w001"},
		campaign.Event{At: at, Ev: campaign.EvDone, Unit: "a", Attempt: 1, NoAnswer: true},
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "b", Attempt: 1, Agent: "c1-b-1", Box: "c1-w001"},
		campaign.Event{At: at, Ev: campaign.EvDone, Unit: "b", Attempt: 1},
	)
	writeFile(t, filepath.Join(campaign.ResultsDir(home, "c1"), "a", "progress.log"), "result: success\n")
	writeFile(t, filepath.Join(campaign.ResultsDir(home, "c1"), "b", "summary.md"), "# b\nbinding energy -9.1\n")
	return src, home
}

// retryA is what `t` on unit a and the runner it starts add to the log:
// a runs again, 41 minutes in.
func retryA(t *testing.T, src *campaignSource) {
	t.Helper()
	now := time.Now().UTC()
	if err := src.log.Append(
		campaign.Event{At: now.Add(-42 * time.Minute), Ev: campaign.EvRetry, Unit: "a"},
		campaign.Event{At: now.Add(-41*time.Minute - 30*time.Second), Ev: campaign.EvStarted, Unit: "a", Attempt: 2, Agent: "c1-a-2", Box: "c1-w002"},
	); err != nil {
		t.Fatal(err)
	}
}

func cellOf(t *testing.T, snap gridview.Snapshot, id string) gridview.Cell {
	t.Helper()
	for _, c := range snap.Cells {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no cell %s", id)
	return gridview.Cell{}
}

// A view opened on an ended campaign reads the disk and holds no hub.
// When a retry makes the campaign run again the view reconnects and reads
// live: the retried unit shows what its agent does, how long it has run
// and what runs under it. When that attempt ends with an answer the unit
// is done, though the results on disk are still the earlier attempt's.
func TestCampaignViewGoesLiveAgainAfterARetry(t *testing.T) {
	at := time.Now().UTC()
	hub := &fakeHub{sts: []pool.Status{{
		Name: "c1-a-2", State: pool.Idle, Line: pod.BetweenTurns, Since: at.Add(-time.Minute), Updated: at,
		Watched: true, Kids: 3, CPUPct: 340, GPUPct: 92, Top: "python train.py",
	}}}
	connects := 0
	src, _ := reconnectSource(t, func(context.Context) (campaignHub, error) { connects++; return hub, nil })
	snap, err := src.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if a := cellOf(t, snap, "a"); snap.State != "finished" || a.State != gridview.Hollow || connects != 0 {
		t.Fatalf("ended: state %q, a %q, %d connections; want finished, hollow and none", snap.State, a.State, connects)
	}

	retryA(t, src)
	if snap, err = src.Snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := cellOf(t, snap, "a")
	if snap.State != "running" || snap.Stale || connects != 1 {
		t.Fatalf("after the retry: state %q, stale %v, %d connections; want running, live, one", snap.State, snap.Stale, connects)
	}
	if a.State != gridview.Background || a.Line != "python train.py, 3 processes, 340% CPU, GPU 92%" || !a.Live {
		t.Errorf("a = %q %q live %v, want its background work as its pod reports it", a.State, a.Line, a.Live)
	}
	if a.Ran != "41m" || a.Limit != "2h" || a.Over || a.Use != "3 processes, 340% CPU, GPU 92%" {
		t.Errorf("a ran %q of %q (over %v), uses %q", a.Ran, a.Limit, a.Over, a.Use)
	}
	d, err := src.Detail(t.Context(), "a")
	if want := "41m of 2h. Under it now: python train.py, 3 processes, 340% CPU, GPU 92%"; err != nil || d.Now != want {
		t.Errorf("a's view says %q, %v; want %q", d.Now, err, want)
	}
	if _, err := src.Snapshot(t.Context()); err != nil || connects != 1 {
		t.Errorf("a live view connected again: %d connections, %v", connects, err)
	}

	if err := src.log.Append(campaign.Event{At: time.Now().UTC(), Ev: campaign.EvDone, Unit: "a", Attempt: 2}); err != nil {
		t.Fatal(err)
	}
	if snap, err = src.Snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a := cellOf(t, snap, "a"); snap.State != "finished" || a.State != gridview.Done || a.Ran != "" {
		t.Errorf("its retry left an answer: state %q, a %q (ran %q); want finished and done", snap.State, a.State, a.Ran)
	}
	src.close()
	if hub.closed != 1 {
		t.Errorf("the hub was closed %d times, want once", hub.closed)
	}
}

// When the view cannot reconnect it says so in one line under its title
// and keeps what the log says; it does not try again by itself, and r
// (Reconnect) makes the next refresh try.
func TestCampaignViewSaysItCouldNotReconnect(t *testing.T) {
	hub := &fakeHub{sts: []pool.Status{{Name: "c1-a-2", State: pool.Working, Line: "● Reading the data"}}}
	connects, down := 0, true
	src, _ := reconnectSource(t, func(context.Context) (campaignHub, error) {
		connects++
		if down {
			return nil, errors.New("modal: no route")
		}
		return hub, nil
	})
	retryA(t, src)
	for range 2 { // a refresh every few seconds must not dial each time
		snap, err := src.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if a := cellOf(t, snap, "a"); !snap.Stale || snap.State != "running" || a.State != gridview.Working || a.Line != "" || connects != 1 {
			t.Fatalf("out of reach: stale %v, state %q, a %q %q, %d connections", snap.Stale, snap.State, a.State, a.Line, connects)
		}
	}
	out, err := gridview.Frame(t.Context(), src, 140, 40, "")
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(ansi.Strip(out), "\n")
	if want := " this view could not reconnect: cells are as last read, r tries again"; rows[1] != want || strings.Contains(rows[0], "updated") {
		t.Errorf("header\n%q\n%q\nwant %q under the title and no age", rows[0], rows[1], want)
	}

	src.Reconnect() // r, the pool still out of reach
	if snap, err := src.Snapshot(t.Context()); err != nil || !snap.Stale || connects != 2 {
		t.Fatalf("r while down: stale %v, %d connections, %v", snap.Stale, connects, err)
	}
	down = false
	src.Reconnect()
	snap, err := src.Snapshot(t.Context())
	if a := cellOf(t, snap, "a"); err != nil || snap.Stale || connects != 3 || a.Line != "● Reading the data" {
		t.Errorf("r once it is back: stale %v, %d connections, a %q, %v", snap.Stale, connects, a.Line, err)
	}
}

// A view that was open while its campaign ended holds a hub from before
// the end, which may have been stopped since: when the campaign runs
// again it opens a new one and closes the old.
func TestCampaignViewReopensItsHubAfterTheEnd(t *testing.T) {
	old, fresh := &fakeHub{}, &fakeHub{sts: []pool.Status{{Name: "c1-a-2", State: pool.Working, Line: "● Reading the data"}}}
	connects := 0
	src, _ := reconnectSource(t, func(context.Context) (campaignHub, error) { connects++; return fresh, nil })
	src.c, src.ended = old, false // as it was while the campaign ran
	if snap, err := src.Snapshot(t.Context()); err != nil || snap.State != "finished" || connects != 0 {
		t.Fatalf("ended: state %q, %d connections, %v", snap.State, connects, err)
	}
	retryA(t, src)
	snap, err := src.Snapshot(t.Context())
	if a := cellOf(t, snap, "a"); err != nil || connects != 1 || old.closed != 1 || fresh.closed != 0 || a.Line != "● Reading the data" {
		t.Errorf("running again: %d connections, old hub closed %d times, a %q, %v", connects, old.closed, a.Line, err)
	}
}

// In a campaign whose log never says whether a unit left an answer, the
// units without a result are known from what came home when it ended.
// When a retry of another unit makes it run again and the view goes
// live, they are still without a result: still □, still one line of the
// list, still counted on their card, as `retry --hollow` still sees them.
func TestCampaignViewKeepsNoResultUnitsWhenItGoesLive(t *testing.T) {
	const spec = "[campaign]\npool = \"p\"\nretries = \"0\"\n\n[unit.a]\ngoal = \"x\"\n\n[unit.b]\ngoal = \"y\"\n\n[unit.c]\ngoal = \"z\"\n"
	at := time.Now().UTC().Add(-3 * time.Hour)
	hub := &fakeHub{sts: []pool.Status{{Name: "c1-b-2", State: pool.Working, Line: "● Reading the data"}}}
	src, home := endedView(t, spec, func(context.Context) (campaignHub, error) { return hub, nil },
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: "c1-a-1"},
		campaign.Event{At: at, Ev: campaign.EvDone, Unit: "a", Attempt: 1},
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "b", Attempt: 1, Agent: "c1-b-1"},
		campaign.Event{At: at, Ev: campaign.EvFailed, Unit: "b", Attempt: 1, Note: "boom"},
		campaign.Event{At: at, Ev: campaign.EvStarted, Unit: "c", Attempt: 1, Agent: "c1-c-1"},
		campaign.Event{At: at, Ev: campaign.EvDone, Unit: "c", Attempt: 1},
	)
	for _, u := range []string{"a", "c"} {
		writeFile(t, filepath.Join(campaign.ResultsDir(home, "c1"), u, "progress.log"), "result: success\n")
	}
	check := func(when, state, title string) {
		t.Helper()
		snap, err := src.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if snap.State != state || snap.Stale || snap.AlertsTitle != title {
			t.Errorf("%s: state %q (stale %v), list %q; want %q, %q", when, snap.State, snap.Stale, snap.AlertsTitle, state, title)
		}
		for _, u := range []string{"a", "c"} {
			if c := cellOf(t, snap, u); c.State != gridview.Hollow {
				t.Errorf("%s: %s is %q, want it still without a result", when, u, c.State)
			}
		}
		line := slices.IndexFunc(snap.Alerts, func(it gridview.Item) bool { return it.State == gridview.Hollow })
		if line != len(snap.Alerts)-1 || line < 0 || !slices.Equal(snap.Alerts[line].Units, []string{"a", "c"}) {
			t.Errorf("%s: the list %+v lacks a last line for a and c", when, snap.Alerts)
		}
		card := slices.IndexFunc(snap.Stats, func(s gridview.Stat) bool { return s.Label == "No result" })
		if card < 0 || snap.Stats[card].Value != "2" {
			t.Errorf("%s: cards %+v, want No result with 2", when, snap.Stats)
		}
	}
	check("ended", "finished", "Failed or no result")
	now := time.Now().UTC()
	if err := src.log.Append(
		campaign.Event{At: now, Ev: campaign.EvRetry, Unit: "b"},
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "b", Attempt: 2, Agent: "c1-b-2"},
	); err != nil {
		t.Fatal(err)
	}
	check("live again", "running", "No result")
	d, err := src.Detail(t.Context(), "a")
	if want := "(no summary.md; it wrote progress.log)"; err != nil || strings.Join(d.Files, "\n") != want {
		t.Errorf("a's view says %q, %v; want %q", d.Files, err, want)
	}
}

// A campaign that ended before kept its discoveries then: a view opened
// while it runs again knows its results came home.
func TestCampaignEndedOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	if endedOnce("c1") {
		t.Error("a campaign with nothing kept ended once")
	}
	writeFile(t, filepath.Join(campaign.Dir(home, "c1"), campaign.FeedFile), "[]")
	if !endedOnce("c1") {
		t.Error("a campaign that kept its discoveries did not end once")
	}
}

// A view closed while it reconnects keeps no hub open, and a refresh that
// chose to reconnect before a failure it then waited out does not dial
// again right after it.
func TestCampaignViewReconnectRaces(t *testing.T) {
	t.Run("closed while it dials", func(t *testing.T) {
		hub := &fakeHub{}
		var src *campaignSource
		src, _ = reconnectSource(t, func(context.Context) (campaignHub, error) { src.close(); return hub, nil })
		retryA(t, src)
		if _, err := src.Snapshot(t.Context()); err != nil {
			t.Fatal(err)
		}
		if c, _ := src.hub(); hub.closed != 1 || c != nil {
			t.Errorf("the hub dialled during close was closed %d times and kept %v; want once and none", hub.closed, c)
		}
	})
	t.Run("a failure waited out", func(t *testing.T) {
		connects := 0
		src, _ := reconnectSource(t, func(context.Context) (campaignHub, error) { connects++; return nil, errors.New("modal: no route") })
		retryA(t, src)
		if _, err := src.Snapshot(t.Context()); err != nil || connects != 1 {
			t.Fatalf("first refresh: %d dials, %v", connects, err)
		}
		if c := src.redial(t.Context(), 0); c != nil || connects != 1 { // it chose to dial before that failure
			t.Errorf("a refresh that waited out a failed dial dialled again: %d dials", connects)
		}
		if src.redial(t.Context(), 1); connects != 2 { // one that chose after it (r) dials
			t.Errorf("a refresh that chose to dial after the failure made %d dials, want 2", connects)
		}
	})
}
