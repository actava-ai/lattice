package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/campaign"
)

func TestParseRetry(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want campaign.RetryRequest
		why  string // what a refused call is told; its group adds the usage lines
	}{
		{args: []string{"c1", "g1-005"}, want: campaign.RetryRequest{Units: []string{"g1-005"}}},
		{args: []string{"c1", "--hollow", "--note", "write it", "--failed"}, want: campaign.RetryRequest{Hollow: true, Failed: true, Note: "write it"}},
		{args: []string{"c1", "a", "--force", "--note=x", "b"}, want: campaign.RetryRequest{Units: []string{"a", "b"}, Force: true, Note: "x"}},
		{args: []string{"c1"}, why: "say which units after the id"},
		{args: []string{"c1", "--note", "x"}, why: "say which units after the id"},
		{args: []string{"--hollow", "c1"}, why: "say which units after the id"},
		{args: []string{"c1", "--all"}, why: "unknown flag --all"},
		{args: []string{"c1", "--hollow", "--note"}, why: "--note needs its text"},
	} {
		id, got, err := parseRetry(tc.args)
		if tc.why != "" {
			if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), tc.why) {
				t.Errorf("%v: err = %v, want a usage error saying %q", tc.args, err, tc.why)
			}
			continue
		}
		if err != nil || id != "c1" || got.Hollow != tc.want.Hollow || got.Failed != tc.want.Failed || got.Force != tc.want.Force ||
			got.Note != tc.want.Note || !slices.Equal(got.Units, tc.want.Units) {
			t.Errorf("%v: %q %+v %v, want %+v", tc.args, id, got, err, tc.want)
		}
	}
}

const retryCampaign = `
[campaign]
pool = "p"
retries = "0"
[unit.g1]
count = "3"
goal = "work {i}"
`

// retryCampaignHome is campaign c1 with g1-001 failed and g1-002 ended
// without a result, after evs.
func retryCampaignHome(t *testing.T, evs ...campaign.Event) string {
	t.Helper()
	home := t.TempDir()
	dir := campaign.Dir(home, "c1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte(retryCampaign), 0o644); err != nil {
		t.Fatal(err)
	}
	log := append([]campaign.Event{
		{Ev: campaign.EvStarted, Unit: "g1-001", Attempt: 1}, {Ev: campaign.EvFailed, Unit: "g1-001", Attempt: 1},
		{Ev: campaign.EvStarted, Unit: "g1-002", Attempt: 1}, {Ev: campaign.EvDone, Unit: "g1-002", Attempt: 1, NoAnswer: true},
	}, evs...)
	if err := (campaign.Log{Path: filepath.Join(dir, "state.jsonl")}).Append(log...); err != nil {
		t.Fatal(err)
	}
	return home
}

// With no runner driving it, a retry queues the units, writes their notes
// and starts a runner; a stopped campaign is refused before any of that.
func TestCampaignRetryStartsARunner(t *testing.T) {
	home := retryCampaignHome(t)
	var ran []string
	deps := retryDeps{
		notes: func(context.Context, string) campaign.NoteFunc {
			return func(notes map[string]string) error { return campaign.WriteNotes(home, "c1", notes, nil) }
		},
		run: func(_ context.Context, id string) (string, error) {
			ran = append(ran, id)
			return "runner started", nil
		},
	}
	var out []string
	say := func(s string) { out = append(out, s) }
	if err := retryOutput(t.Context(), home, "c1", campaign.RetryRequest{Hollow: true, Failed: true}, deps, say); err != nil {
		t.Fatal(err)
	}
	want := "g1-001: queued again (attempt 2)\ng1-002: queued again (attempt 2)\nno runner drives campaign c1: starting one\nrunner started"
	if got := strings.Join(out, "\n"); got != want || !slices.Equal(ran, []string{"c1"}) {
		t.Errorf("output %q, ran %v; want %q", got, ran, want)
	}
	b, err := os.ReadFile(campaign.SteerPath(campaign.LocalRoot(home, "c1"), "c1", "g1-002"))
	if err != nil || !strings.Contains(string(b), campaign.HollowNote) {
		t.Errorf("hollow unit's steer.md = %q, %v", b, err)
	}

	stopped := retryCampaignHome(t, campaign.Event{Ev: campaign.EvStopped})
	ran = nil
	err = retryOutput(t.Context(), stopped, "c1", campaign.RetryRequest{Failed: true}, deps, say)
	if err == nil || !strings.Contains(err.Error(), "was stopped") || len(ran) > 0 {
		t.Errorf("stopped campaign: err %v, ran %v", err, ran)
	}
}

// A paused campaign with no runner is not started: resume does that.
func TestCampaignRetryLeavesAPausedCampaign(t *testing.T) {
	home := retryCampaignHome(t, campaign.Event{Ev: campaign.EvPaused})
	deps := retryDeps{
		notes: func(context.Context, string) campaign.NoteFunc { return nil },
		run:   func(context.Context, string) (string, error) { t.Error("a runner was started"); return "", nil },
	}
	var out string
	if err := retryOutput(t.Context(), home, "c1", campaign.RetryRequest{Units: []string{"g1-001"}}, deps, func(s string) { out = s }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "is paused and no runner drives it") {
		t.Errorf("output %q", out)
	}
}

// t on a line of the grid's Failed list retries its units and says so in
// one line; a unit that moved on since the line was drawn is counted with
// why, and a runner that cannot be started is said after what was queued.
func TestRetryFromGridCountsAGroup(t *testing.T) {
	const pending = "unit g1-003 is pending: it runs when a slot is free"
	for _, tc := range []struct {
		name   string
		units  []string
		runErr error
		want   string
		err    string
		ran    int
	}{
		{name: "a group", units: []string{"g1-001", "g1-002"}, want: "2 units queued again", ran: 1},
		{name: "partly", units: []string{"g1-001", "g1-002", "g1-003"}, want: "2 units queued again, 1 could not be: " + pending, ran: 1},
		{name: "none can", units: []string{"g1-003", "g1-003"}, err: pending},
		{name: "no runner", units: []string{"g1-001", "g1-002"}, runErr: errors.New("no pool binary"),
			want: "2 units queued again", err: "2 units queued again, but no runner could be started for them: no pool binary", ran: 1},
		{name: "a unit alone", units: []string{"g1-001"}, ran: 1,
			want: "g1-001: queued again (attempt 2); no runner drives campaign c1: starting one; runner started"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := retryCampaignHome(t)
			ran := 0
			deps := retryDeps{
				notes: func(context.Context, string) campaign.NoteFunc {
					return func(notes map[string]string) error { return campaign.WriteNotes(home, "c1", notes, nil) }
				},
				run: func(context.Context, string) (string, error) { ran++; return "runner started", tc.runErr },
			}
			got, err := retryFromGrid(t.Context(), home, "c1", tc.units, "", deps)
			if got != tc.want || ran != tc.ran || (err == nil) != (tc.err == "") || err != nil && err.Error() != tc.err {
				t.Errorf("retryFromGrid = %q, %v (runner started %d times); want %q, %q, %d", got, err, ran, tc.want, tc.err, tc.ran)
			}
		})
	}
}
