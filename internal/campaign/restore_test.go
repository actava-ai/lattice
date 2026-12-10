package campaign

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

func TestRestore(t *testing.T) {
	now := time.Now().UTC()
	agent := AgentName("c", "a", 1)
	res := pool.Discovery{ID: "f1", Campaign: "c", Unit: "a", Agent: agent, Headline: "wrong result", At: now.Add(-time.Hour)}
	dis := pool.Discovery{ID: "d1", Campaign: "c", Agent: "lattice", Action: "dismiss", Target: "f1", Reason: "wrong", At: now.Add(-time.Minute)}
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
		want    string
		wantErr string
	}{
		{name: "no runner", id: "f1", reason: "it was fine", feed: feed(res, dis),
			want: "restored a/1; no runner drives campaign c, so its agents see it once it resumes (lattice campaign resume c)"},
		{name: "runner alive, short id, no reason", runner: true, id: "a/1", feed: feed(res, dis),
			want: "restored a/1; it is back on the board within a minute"},
		{name: "ended", done: true, id: "f1", feed: feed(res, dis), wantErr: "campaign c has ended; its data is in ~/.lattice/campaigns/c/"},
		{name: "not dismissed", id: "a/1", feed: feed(res), wantErr: "restore: a/1 is not dismissed"},
		{name: "already restored", id: "a/1", feed: feed(res, dis, pool.Discovery{ID: "r1", Campaign: "c", Agent: "lattice", Action: "restore", Target: "f1", At: now.Add(-time.Second)}),
			wantErr: "restore: a/1 is not dismissed"},
		{name: "unknown", id: "a/9", feed: feed(res, dis), wantErr: "restore: no finding a/9"},
		{name: "change record", id: "d1", feed: feed(res, dis), wantErr: "restore: d1 is a change record, not a finding"},
		{name: "feed fails", id: "f1", feed: func(context.Context) ([]pool.Discovery, error) { return nil, errors.New("hub down") }, wantErr: "hub down"},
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
			text, err := Restore(t.Context(), home, "c", tc.id, tc.reason, tc.feed, now)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				if es, _ := os.ReadDir(filepath.Join(LocalRoot(home, "c"), "feed", "c")); len(es) != 0 {
					t.Errorf("a refusal wrote %d files", len(es))
				}
				return
			}
			if err != nil || text != tc.want {
				t.Fatalf("text = %q, err = %v; want %q", text, err, tc.want)
			}
			rec := dismissRecord(t, home)
			if rec.Agent != "lattice" || rec.Action != "restore" || rec.Target != "f1" || rec.Reason != tc.reason {
				t.Errorf("record = %+v", rec)
			}
			got := findings.Fold([]pool.Discovery{res, dis, rec}, nil)
			if len(got) == 0 || got[0].Status != findings.Open {
				t.Errorf("fold = %+v, want open", got)
			}
		})
	}
}

// A restore of a finding only the laptop's box has finds it there.
func TestRestoreFindsALocalRecord(t *testing.T) {
	home := dismissHome(t, false)
	root := LocalRoot(home, "c")
	now := time.Now().UTC()
	path, err := pod.Discover(root, pool.Discovery{Campaign: "c", Pool: "p", Unit: "a", Agent: AgentName("c", "a", 1), Headline: "local", At: now.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSuffix(filepath.Base(path), ".json")
	if _, err := pod.Discover(root, pool.Discovery{Campaign: "c", Pool: "p", Agent: "lattice", Action: "dismiss", Target: id, Reason: "x", At: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	none := func(context.Context) ([]pool.Discovery, error) { return nil, nil }
	if _, err := Restore(t.Context(), home, "c", "a/1", "", none, now); err != nil {
		t.Fatal(err)
	}
}

// A dismiss waits in the laptop's box until the runner's next sync, so a
// restore sees it there: the hub's feed has the finding alone. A restore
// that is only in the box counts too, and a second one is refused.
func TestRestoreSeesUnsyncedRecords(t *testing.T) {
	home := dismissHome(t, false)
	now := time.Now().UTC()
	res := pool.Discovery{ID: "f1", Campaign: "c", Unit: "a", Agent: AgentName("c", "a", 1), Headline: "wrong", At: now.Add(-time.Hour)}
	hub := func(context.Context) ([]pool.Discovery, error) { return []pool.Discovery{res}, nil }
	if _, err := Restore(t.Context(), home, "c", "a/1", "", hub, now); err == nil || !strings.Contains(err.Error(), "not dismissed") {
		t.Fatalf("restore before any dismiss: %v", err)
	}
	if _, err := Dismiss(t.Context(), home, "c", "a/1", "why", hub, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(t.Context(), home, "c", "a/1", "", hub, now); err != nil {
		t.Fatalf("restore of an unsynced dismiss: %v", err)
	}
	if _, err := Restore(t.Context(), home, "c", "a/1", "", hub, now.Add(time.Second)); err == nil || !strings.Contains(err.Error(), "a/1 is not dismissed") {
		t.Errorf("second restore: %v", err)
	}
}

// Dismiss takes every open repeat and restore gives back every dismissed
// one, and each reply says how many.
func TestDismissAndRestoreTakeRepeats(t *testing.T) {
	home := dismissHome(t, false)
	now := time.Now().UTC()
	agent := AgentName("c", "a", 1)
	mk := func(id, head string, ago time.Duration) pool.Discovery {
		return pool.Discovery{ID: id, Campaign: "c", Unit: "a", Agent: agent, Headline: head, At: now.Add(-ago)}
	}
	ds := []pool.Discovery{mk("f1", "same", 3*time.Hour), mk("f2", "same", 2*time.Hour), mk("f3", "same", time.Hour), mk("f4", "other", time.Hour)}
	feed := func(context.Context) ([]pool.Discovery, error) { return ds, nil }
	text, err := Dismiss(t.Context(), home, "c", "a/1", "why", feed, now.Add(-time.Minute))
	if err != nil || !strings.HasPrefix(text, "dismissed a/1 (and 2 repeats); ") {
		t.Fatalf("dismiss: %q, %v", text, err)
	}
	text, err = Restore(t.Context(), home, "c", "a/2", "", feed, now)
	if err != nil || !strings.HasPrefix(text, "restored a/2 (and 2 repeats); ") {
		t.Fatalf("restore: %q, %v", text, err)
	}
	recs, _ := pod.Feed(LocalRoot(home, "c"), "c", 0)
	for _, f := range findings.Fold(append(slices.Clone(ds), recs...), nil) {
		if f.Status != findings.Open {
			t.Errorf("%s is %s after the restore", f.ID, f.Status)
		}
	}
	if text, _ := Dismiss(t.Context(), home, "c", "a/4", "why", feed, now.Add(time.Second)); !strings.HasPrefix(text, "dismissed a/4; ") {
		t.Errorf("no repeats: %q", text)
	}
}
