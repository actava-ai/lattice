package campaign

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// layers is a campaign whose groups are one unit each, so its waves are
// its layers of needs: fetch, then fit and flaky, then synth.
const layers = `
[campaign]
pool = "p"
retries = "0"
[unit.fetch]
cmd = "true"
[unit.fit]
cmd = "true"
needs = ["fetch"]
[unit.flaky]
cmd = "true"
needs = ["fetch"]
[unit.synth]
cmd = "true"
needs = ["fit", "flaky"]
`

// In a campaign without groups each layer of needs ends with one digest:
// its counts, its spend, the wave's open findings (how many are high, the
// high one's headline first) and why its units failed. The findings are
// read once a wave's end, and the last wave's end is the campaign's.
func TestWaveDigestByNeedsLayerWithFindingsAndCauses(t *testing.T) {
	fp := newFakePool()
	fp.spend = 0.25
	fp.refuse = map[string]string{"flaky": "exit status 1"}
	r, _, reports := reported(t, layers, fp, 4, 1)
	at := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	found := func(unit, importance, headline string, minute int) pool.Discovery {
		return pool.Discovery{At: at.Add(time.Duration(minute) * time.Minute), Agent: AgentName("c", unit, 1), Pool: "p", Campaign: "c", Unit: unit, Importance: importance, Headline: headline}
	}
	reads := 0
	r.Findings = func(context.Context) ([]pool.Discovery, error) {
		reads++
		return []pool.Discovery{
			found("fetch", "normal", "fetched 3 files", 1),
			found("fit", "normal", "the fit converges", 2),
			found("fit", pool.High, "fit beats the baseline", 3),
			found("synth", "normal", "not this wave's", 4),
		}, nil
	}
	drive(t, r, 20)
	want := []string{
		"progress: wave 1 ended: 1 done, 0 failed\n" +
			"spend: $0.25 this wave, $0.25 in all; the campaign has 0 running and 3 queued\n" +
			"findings: 1 (0 high): fetched 3 files",
		"progress: wave 2 ended: 1 done, 1 failed\n" +
			"spend: $0.50 this wave, $0.75 in all; the campaign has 0 running and 1 queued\n" +
			"findings: 2 (1 high): ★ fit beats the baseline; the fit converges\n" +
			"failed: 1× exit status 1",
	}
	got := matching(*reports, "wave ")
	if len(got) != len(want) {
		t.Fatalf("%d digests, want %d (none for the last wave):\n%s", len(got), len(want), strings.Join(got, "\n--\n"))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("digest %d:\n%s\nwant:\n%s", i+1, got[i], want[i])
		}
	}
	if reads != len(want) {
		t.Errorf("the findings were read %d times, want once a digest (%d)", reads, len(want))
	}
}
