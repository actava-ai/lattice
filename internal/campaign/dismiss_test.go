package campaign

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// dismissHome is a lattice home with campaign c whose unit a runs (or, with
// done, has ended).
func dismissHome(t *testing.T, done bool) string {
	t.Helper()
	user := t.TempDir()
	t.Setenv("HOME", user)
	home := filepath.Join(user, ".lattice")
	dir := Dir(home, "c")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	evs := []Event{{At: now, Ev: EvStarted, Unit: "a", Attempt: 1, Agent: AgentName("c", "a", 1), Box: "c-w001"}}
	if done {
		evs = append(evs, Event{At: now, Ev: EvDone, Unit: "a", Attempt: 1})
	}
	if err := (Log{Path: filepath.Join(dir, "state.jsonl")}).Append(evs...); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestDismiss(t *testing.T) {
	now := time.Now().UTC()
	res := pool.Discovery{ID: "f1", Campaign: "c", Unit: "a", Agent: AgentName("c", "a", 1), Headline: "wrong result", At: now.Add(-time.Hour)}
	chg := pool.Discovery{ID: "r1", Campaign: "c", Unit: "a", Agent: AgentName("c", "a", 1), Action: "retract", Target: "f1", Reason: "x", At: now.Add(-time.Minute)}
	feed := func(ds ...pool.Discovery) func(context.Context) ([]pool.Discovery, error) {
		return func(context.Context) ([]pool.Discovery, error) { return ds, nil }
	}
	tests := []struct {
		name    string
		done    bool
		runner  bool
		id      string
		reason  string
		feed    func(context.Context) ([]pool.Discovery, error)
		wantErr string
	}{
		{name: "running", id: "f1", reason: "wrong pod image", feed: feed(res)},
		{name: "runner alive", runner: true, id: "f1", reason: "wrong pod image", feed: feed(res)},
		{name: "by short id", runner: true, id: "a/1", reason: "wrong pod image", feed: feed(res)},
		{name: "ended", done: true, id: "f1", reason: "why", feed: feed(res), wantErr: "campaign c has ended; its data is in ~/.lattice/campaigns/c/"},
		{name: "unknown", id: "nope", reason: "why", feed: feed(res), wantErr: "dismiss: no finding nope"},
		{name: "unknown short id", id: "a/7", reason: "why", feed: feed(res), wantErr: "dismiss: no finding a/7"},
		{name: "change record", id: "r1", reason: "why", feed: feed(res, chg), wantErr: "dismiss: r1 is a change record, not a finding"},
		{name: "empty reason", id: "f1", reason: "  ", feed: feed(res), wantErr: "reason"},
		{name: "feed fails", id: "f1", reason: "why", feed: func(context.Context) ([]pool.Discovery, error) { return nil, errors.New("hub down") }, wantErr: "hub down"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := dismissHome(t, tc.done)
			if tc.runner {
				release, err := HoldRunner(home, "c")
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}
			text, err := Dismiss(t.Context(), home, "c", tc.id, tc.reason, tc.feed, now)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				if es, _ := os.ReadDir(filepath.Join(LocalRoot(home, "c"), "feed", "c")); len(es) != 0 {
					t.Errorf("a refusal wrote %d files", len(es))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := "dismissed a/1; no runner drives campaign c"
			if tc.runner {
				if text != "dismissed a/1; it leaves the board within a minute" {
					t.Errorf("text = %q", text)
				}
			} else if !strings.HasPrefix(text, want) || !strings.Contains(text, "lattice campaign resume c") {
				t.Errorf("text = %q, want %q... (no runner holds the lock)", text, want)
			}
			rec := dismissRecord(t, home)
			if rec.Agent != "lattice" || rec.Action != "dismiss" || rec.Target != "f1" || rec.Reason != "wrong pod image" || rec.Campaign != "c" {
				t.Errorf("record = %+v", rec)
			}
			got := findings.Fold([]pool.Discovery{res, rec}, nil)
			if len(got) == 0 || got[0].Status != findings.Dismissed || got[0].Why != "wrong pod image" {
				t.Errorf("fold = %+v", got)
			}
		})
	}
}

// A finding only the laptop's box has (a local unit's, not yet on the hub's
// feed) can be dismissed too.
func TestDismissFindsALocalRecord(t *testing.T) {
	home := dismissHome(t, false)
	local := pool.Discovery{Campaign: "c", Pool: "p", Unit: "a", Agent: AgentName("c", "a", 1), Headline: "local finding", At: time.Now().UTC().Add(-time.Hour)}
	path, err := pod.Discover(LocalRoot(home, "c"), local)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSuffix(filepath.Base(path), ".json")
	none := func(context.Context) ([]pool.Discovery, error) { return nil, nil }
	if _, err := Dismiss(t.Context(), home, "c", id, "why", none, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func dismissRecord(t *testing.T, home string) pool.Discovery {
	t.Helper()
	dir := filepath.Join(LocalRoot(home, "c"), "feed", "c")
	es, err := os.ReadDir(dir)
	if err != nil || len(es) != 1 {
		t.Fatalf("feed dir %s: %v %v", dir, es, err)
	}
	id := strings.TrimSuffix(es[0].Name(), ".json")
	d, err := pod.Record(LocalRoot(home, "c"), "c", id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The dashboard lists a repeat once, so a dismiss takes every open copy of
// the finding (same unit, same headline) and no other (R29).
func TestDismissTakesEveryOpenRepeat(t *testing.T) {
	home := dismissHome(t, false)
	now := time.Now().UTC()
	agent := AgentName("c", "a", 1)
	mk := func(id, head string, ago time.Duration) pool.Discovery {
		return pool.Discovery{ID: id, Campaign: "c", Unit: "a", Agent: agent, Headline: head, At: now.Add(-ago)}
	}
	other := mk("g1", "other claim", 3*time.Hour)
	other.Unit, other.Agent = "b", AgentName("c", "b", 1) // same headline, another unit: kept
	other.Headline = "wrong result"
	ds := []pool.Discovery{mk("f1", "wrong result", time.Hour), mk("f2", "wrong result", 2*time.Hour), mk("f3", "different", time.Hour), other,
		{ID: "r1", Campaign: "c", Unit: "a", Agent: agent, Action: "retract", Target: "f4", Reason: "x", At: now}, mk("f4", "wrong result", 4*time.Hour)}
	feed := func(context.Context) ([]pool.Discovery, error) { return ds, nil }
	if _, err := Dismiss(t.Context(), home, "c", "f1", "why", feed, now); err != nil {
		t.Fatal(err)
	}
	recs, err := pod.Feed(LocalRoot(home, "c"), "c", 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range recs {
		got[r.Target] = true
	}
	if len(recs) != 2 || !got["f1"] || !got["f2"] {
		t.Errorf("dismiss records target %v (%d), want f1 and f2 only (f4 is already retracted)", got, len(recs))
	}
}
