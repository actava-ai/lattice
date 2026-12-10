package campaign

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pool"
)

func TestUnitsJSONHoldsLatestAttemptAndDone(t *testing.T) {
	st := &State{Units: map[string]UnitState{
		"a": {State: Done, Attempts: 2},
		"b": {State: Running, Attempts: 1},
	}}
	b, err := UnitsJSON(st)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "units.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadUnits(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]findings.Unit{"a": {Latest: 2, Done: true}, "b": {Latest: 1}}
	if len(got) != 2 || got["a"] != want["a"] || got["b"] != want["b"] {
		t.Errorf("units = %v, want %v", got, want)
	}
	var raw map[string]any
	if json.Unmarshal(b, &raw) != nil {
		t.Errorf("not a JSON object: %s", b)
	}
}

func TestReadUnitsMissingFileIsEmpty(t *testing.T) {
	got, err := ReadUnits(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("ReadUnits(missing) = %v, %v; want empty map, nil", got, err)
	}
}

// Every sync hands the pool the units file, whatever the campaign's lanes.
func TestSyncPublishesUnits(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, wave, fp, 4, 5)
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r.Now = func() time.Time { return clock }
	for range 8 {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(20 * time.Second)
	}
	if len(fp.published) < len(fp.syncs) || len(fp.syncs) == 0 {
		t.Fatalf("%d publishes for %d syncs, want at least one per sync", len(fp.published), len(fp.syncs))
	}
	var got map[string]findings.Unit
	if err := json.Unmarshal(fp.published[len(fp.published)-1], &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(r.State().Units) {
		t.Errorf("published %d units, state has %d", len(got), len(r.State().Units))
	}
}

// A unit that ends done is published in the Step that saw it end, not at
// the next sync, so a unit that combines it can start.
func TestStepPublishesChangedUnitsWithoutWaitingForSync(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, wave, fp, 4, 5)
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r.Now = func() time.Time { return clock }
	var prev int
	for range 6 {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(time.Second) // well under SyncEvery
		if n := len(fp.published); n > prev {
			prev = n
		}
	}
	if len(fp.syncs) > 1 {
		t.Fatalf("%d syncs: the clock moved too far for this test", len(fp.syncs))
	}
	last := fp.published[len(fp.published)-1]
	want, _ := UnitsJSON(r.State())
	if !strings.Contains(string(last), `"Done":true`) {
		t.Errorf("published %s, want a unit done", last)
	}
	if string(last) != string(want) || len(fp.published) < 2 {
		t.Errorf("published %d times, last %s; state is %s", len(fp.published), last, want)
	}
}

// A hub that is down is not retried at Step cadence: a Step's publish waits
// a tenth of a sync after a failure, and the sync's own is not held back.
func TestPublishBacksOffAfterFailure(t *testing.T) {
	fp := newFakePool()
	fp.pubErr = errors.New("hub down")
	fp.hold = map[string]bool{"fit-001": true} // the campaign stays unfinished, as in TestSyncRunsOnItsBeat
	r := newRunner(t, wave, fp, 4, 5)
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r.Now = func() time.Time { return clock }
	step := func(n int, every time.Duration) {
		for range n {
			if _, err := r.Step(t.Context()); err != nil {
				t.Fatal(err)
			}
			clock = clock.Add(every)
		}
	}
	step(5, time.Second) // the first Step publishes its units and the sync its own, both fail; the rest wait
	if n := len(fp.published); n != 2 || fp.pubRecords[0] || !fp.pubRecords[1] {
		t.Fatalf("%d publishes in the backoff window (records %v), want the first Step's and the sync's", n, fp.pubRecords)
	}
	clock = clock.Add(pool.SyncEvery / 10)
	step(1, time.Second) // window over: a Step tries again, for the units alone
	if n := len(fp.published); n != 3 || fp.pubRecords[2] {
		t.Fatalf("after the window: %d publishes (records %v), want a units-only retry", n, fp.pubRecords)
	}
	clock = clock.Add(pool.SyncEvery)
	step(1, time.Second) // the sync is due: it publishes whatever the backoff
	if last := len(fp.pubRecords) - 1; last < 3 || !fp.pubRecords[last] {
		t.Errorf("the sync's publish was suppressed: %v", fp.pubRecords)
	}
}

// A unit that combines others reloads its box on Assign: the Publish that
// shows its inputs Done comes before that Assign, in the same Step.
func TestPublishPrecedesTheCombiningUnitsAssign(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, diamond, fp, 4, 5)
	drive(t, r, 30)
	at := slices.Index(fp.order, "assign:synth:true")
	if at < 0 {
		t.Fatalf("synth never assigned with a reload: %v", fp.order)
	}
	var seen map[string]struct{ Done bool }
	for i := at - 1; i >= 0 && seen == nil; i-- {
		if fp.order[i] != "publish" {
			continue
		}
		var n int
		for j := range fp.pubAt {
			if fp.pubAt[j] == i {
				n = j
			}
		}
		if err := json.Unmarshal(fp.published[n], &seen); err != nil {
			t.Fatal(err)
		}
	}
	if !seen["fit"].Done || !seen["flaky"].Done {
		t.Errorf("last publish before synth's Assign: %v, want fit and flaky Done (order %v)", seen, fp.order)
	}
}

const retryUnit = `
[campaign]
pool = "p"
retries = "2"
[unit.u]
cmd = "true"
`

// A retry reloads its box, so it sees its earlier attempt's findings and a
// short id means what it meant (R34); a first attempt does not need to.
func TestRetryAssignReloads(t *testing.T) {
	fp := newFakePool()
	fp.failOnce["u"] = true
	r := newRunner(t, retryUnit, fp, 4, 2)
	drive(t, r, 30)
	first, retry := slices.Index(fp.order, "assign:u:false"), slices.Index(fp.order, "assign:u:true")
	if first < 0 || retry < first {
		t.Fatalf("want a first attempt without a reload, then a retry with one: %v", fp.order)
	}
}

// A retry after an attempt on the laptop is preceded by a forced publish,
// which carries the laptop's records to the volume.
func TestRetryAfterALocalAttemptPublishesFirst(t *testing.T) {
	fp := newFakePool()
	fp.failOnce["u"] = true
	fp.workers[LocalBox], fp.ready[LocalBox] = 1, time.Time{}
	r := newRunner(t, retryUnit, fp, 4, 0)
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r.Now, r.synced = func() time.Time { return clock }, clock // no sync is due: only the retry's own publish counts
	drive(t, r, 30)
	retry := slices.Index(fp.order, "assign:u:true")
	if retry < 0 {
		t.Fatalf("no retry assigned: %v", fp.order)
	}
	forced := false // the publish right before the retry's Assign
	for i, at := range fp.pubAt {
		if at == retry-1 && fp.pubRecords[i] {
			forced = true
		}
	}
	if !forced {
		t.Errorf("no forced publish between the attempts: order %v, records %v at %v", fp.order, fp.pubRecords, fp.pubAt)
	}
}
