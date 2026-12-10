package main

import (
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/pool"
)

// Only an E2B Hobby pool gets an hour, counted from its hub's start when
// that is known, else from now; the campaign says so as it starts.
func TestHobbyDeadline(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 30, 0, 0, time.UTC)
	hub := now.Add(-20 * time.Minute)
	hobby := pool.Config{Provider: pool.ProviderE2B, E2BPlan: pool.E2BHobby}
	for _, tc := range []struct {
		name    string
		cfg     pool.Config
		known   bool
		ok      bool
		noStart time.Time
	}{
		{"hobby, hub known", hobby, true, true, hub.Add(55 * time.Minute)},
		{"hobby, hub unknown", hobby, false, true, now.Add(55 * time.Minute)},
		{"pro", pool.Config{Provider: pool.ProviderE2B, E2BPlan: pool.E2BPro}, true, false, time.Time{}},
		{"daytona", pool.Config{Provider: pool.ProviderDaytona}, true, false, time.Time{}},
		{"modal", pool.Config{Provider: pool.ProviderModal}, true, false, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, ok := hobbyDeadline(tc.cfg, hub, tc.known, now)
			if ok != tc.ok || !d.NoStarts.Equal(tc.noStart) {
				t.Fatalf("hobbyDeadline = %+v, %v; want no starts at %v, %v", d, ok, tc.noStart, tc.ok)
			}
			if ok && (!d.Cut.Equal(tc.noStart.Add(3*time.Minute)) || d.Why != "E2B Hobby hour") {
				t.Errorf("cut %v, why %q", d.Cut, d.Why)
			}
		})
	}
	var out strings.Builder
	r := &campaign.Runner{}
	startHour(r, hobby, time.Now(), true, &out)
	if r.Deadline.NoStarts.IsZero() || !strings.HasPrefix(out.String(), "E2B Hobby runs each sandbox for at most an hour: this campaign stops starting units at 55 minutes") {
		t.Errorf("deadline %+v, said %q", r.Deadline, out.String())
	}
}
