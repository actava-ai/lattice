package poolctl

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

// fakeHub is a volume of records served the way `lattice pod feed` does.
type fakeHub struct {
	records []pool.Discovery // any order
	calls   [][]string       // argv of each call
	known   [][]string       // stdin ids of each call

	rejectKnown bool // an older binary: no --known
	flakyKnown  int  // fail this many --known calls with a generic error
	down        bool // every call fails
}

func (h *fakeHub) exec(_ context.Context, stdin io.Reader, argv ...string) ([]byte, error) {
	h.calls = append(h.calls, argv)
	if h.down || (h.rejectKnown && slices.Contains(argv, "--known")) {
		h.known = append(h.known, nil)
		return nil, fmt.Errorf("hub: lattice exited 1: usage (inside a pool sandbox):\n  lattice pod run")
	}
	if h.flakyKnown > 0 && slices.Contains(argv, "--known") {
		h.flakyKnown--
		h.known = append(h.known, nil)
		return nil, fmt.Errorf("modal: stream reset")
	}
	if argv[4] == "0" {
		return nil, fmt.Errorf("fake hub: an older binary rejects N = 0")
	}
	known := map[string]bool{}
	var ids []string
	if stdin != nil {
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			known[sc.Text()] = true
			ids = append(ids, sc.Text())
		}
	}
	h.known = append(h.known, ids)
	if slices.Contains(argv, "--known") != (stdin != nil) {
		return nil, fmt.Errorf("fake hub: --known without stdin or the reverse: %v", argv)
	}
	out := []pool.Discovery{}
	for _, d := range h.records {
		if !known[d.ID] {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b pool.Discovery) int { return strings.Compare(b.ID, a.ID) })
	return json.Marshal(out)
}

func rec(ids ...string) []pool.Discovery {
	var out []pool.Discovery
	for _, id := range ids {
		out = append(out, pool.Discovery{ID: id, Headline: id})
	}
	return out
}

func idsOf(ds []pool.Discovery) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID)
	}
	return out
}

func TestFeedCacheMergesAcrossCalls(t *testing.T) {
	h := &fakeHub{records: rec("03", "01")}
	c := &Ctl{hubBin: "/lattice", hubIn: h.exec}
	steps := []struct {
		add       []pool.Discovery
		wantKnown []string // what the call sends
		want      []string
	}{
		{nil, nil, []string{"03", "01"}},
		{nil, []string{"01", "03"}, []string{"03", "01"}},             // nothing new
		{rec("02"), []string{"01", "03"}, []string{"03", "02", "01"}}, // late arrival, sorts between
		{rec("04", "00"), []string{"01", "02", "03"}, []string{"04", "03", "02", "01", "00"}},
	}
	for i, s := range steps {
		h.records = append(h.records, s.add...)
		got, err := c.Feed(t.Context(), "camp", 0)
		if err != nil || !slices.Equal(idsOf(got), s.want) {
			t.Fatalf("step %d: %v, %v; want %v", i, idsOf(got), err, s.want)
		}
		if !slices.Equal(h.known[i], s.wantKnown) {
			t.Errorf("step %d sent known %v, want %v", i, h.known[i], s.wantKnown)
		}
	}
	// The result is a copy: changing it leaves the cache alone.
	got, _ := c.Feed(t.Context(), "camp", 0)
	got[0].Headline = "changed"
	again, _ := c.Feed(t.Context(), "camp", 0)
	if again[0].Headline == "changed" {
		t.Error("Feed returned the cache's own records")
	}
	// Another scope has its own cache.
	if _, err := c.Feed(t.Context(), "other", 0); err != nil || len(h.known[len(h.known)-1]) != 0 {
		t.Errorf("a new scope sent known ids %v, err %v", h.known[len(h.known)-1], err)
	}
}

func TestFeedLimitedReadBypassesCache(t *testing.T) {
	h := &fakeHub{records: rec("02", "01")}
	c := &Ctl{hubBin: "/lattice", hubIn: h.exec}
	if _, err := c.Feed(t.Context(), "camp", 5); err != nil {
		t.Fatal(err)
	}
	if got := h.calls[0]; slices.Contains(got, "--known") || got[len(got)-1] != "5" {
		t.Errorf("n>0 call = %v, want a plain `pod feed camp 5`", got)
	}
	if _, err := c.Feed(t.Context(), "camp", 0); err != nil || len(h.known[1]) != 0 {
		t.Errorf("the limited read filled the cache: known %v, err %v", h.known[1], err)
	}
}

func TestFeedCacheFallsBackPastTheCap(t *testing.T) {
	old := maxKnownBytes
	maxKnownBytes = 100
	t.Cleanup(func() { maxKnownBytes = old })
	var all []pool.Discovery
	for i := range 20 { // 20 ids of 25 bytes: past the cap
		all = append(all, pool.Discovery{ID: fmt.Sprintf("%019d-agent", i), Headline: "x"})
	}
	h := &fakeHub{records: all}
	c := &Ctl{hubBin: "/lattice", hubIn: h.exec}
	if got, err := c.Feed(t.Context(), "camp", 0); err != nil || len(got) != 20 {
		t.Fatalf("first read: %d, %v", len(got), err)
	}
	h.records = append(h.records, pool.Discovery{ID: "9999999999999999999-z", Headline: "new"})
	got, err := c.Feed(t.Context(), "camp", 0)
	if err != nil || len(got) != 21 || got[0].ID != "9999999999999999999-z" {
		t.Fatalf("second read: %d records, %v", len(got), err)
	}
	if len(h.known[1]) != 0 || slices.Contains(h.calls[1], "--known") {
		t.Errorf("past the cap the call must be a full read, got known %d, argv %v", len(h.known[1]), h.calls[1])
	}
	if c.feeds.noKnown {
		t.Error("the cap fallback must not disable --known")
	}
}

func TestFeedOlderHubBinaryWithoutKnown(t *testing.T) {
	h := &fakeHub{records: rec("02", "01"), rejectKnown: true}
	c := &Ctl{hubBin: "/lattice", hubIn: h.exec}
	steps := [][]string{{"02", "01"}, {"03", "02", "01"}, {"04", "03", "02", "01"}}
	for i, want := range steps {
		if i > 0 {
			h.records = append(h.records, rec(want[0])...)
		}
		got, err := c.Feed(t.Context(), "camp", 0)
		if err != nil || !slices.Equal(idsOf(got), want) {
			t.Fatalf("step %d: %v, %v; want %v", i, idsOf(got), err, want)
		}
	}
	if !c.feeds.noKnown {
		t.Error("the usage text means an old binary: noKnown must be set")
	}
	sent := 0
	for _, argv := range h.calls {
		if slices.Contains(argv, "--known") {
			sent++
		}
	}
	if sent != 1 { // the one that found out
		t.Errorf("--known sent %d times, want once", sent)
	}
}

func TestFeedNeverSendsZero(t *testing.T) {
	h := &fakeHub{records: rec("01")}
	c := &Ctl{hubBin: "/lattice", hubIn: h.exec}
	for range 2 {
		if _, err := c.Feed(t.Context(), "camp", 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, argv := range h.calls {
		if argv[4] == "0" {
			t.Errorf("sent N = 0: %v", argv)
		}
	}
}

func TestFeedErrorKeepsCache(t *testing.T) {
	h := &fakeHub{records: rec("02", "01")}
	c := &Ctl{hubBin: "/lattice", hubIn: h.exec}
	if _, err := c.Feed(t.Context(), "camp", 0); err != nil {
		t.Fatal(err)
	}
	h.down = true
	if _, err := c.Feed(t.Context(), "camp", 0); err == nil {
		t.Fatal("want the hub error")
	}
	h.down = false
	h.records = rec("03", "02", "01")
	got, err := c.Feed(t.Context(), "camp", 0)
	if err != nil || !slices.Equal(idsOf(got), []string{"03", "02", "01"}) {
		t.Errorf("after an error: %v, %v", idsOf(got), err)
	}
	if last := h.known[len(h.known)-1]; !slices.Equal(last, []string{"01", "02"}) {
		t.Errorf("known sent after the error = %v, want the pre-error set", last)
	}
	if c.feeds.noKnown {
		t.Error("an outage must not disable --known")
	}
}

func TestFeedTransientKnownErrorKeepsAskingForKnown(t *testing.T) {
	h := &fakeHub{records: rec("02", "01")}
	c := &Ctl{hubBin: "/lattice", hubIn: h.exec}
	if _, err := c.Feed(t.Context(), "camp", 0); err != nil {
		t.Fatal(err)
	}
	h.flakyKnown = 1
	h.records = rec("03", "02", "01")
	got, err := c.Feed(t.Context(), "camp", 0) // --known fails, the full read works
	if err != nil || !slices.Equal(idsOf(got), []string{"03", "02", "01"}) {
		t.Fatalf("after a transient error: %v, %v", idsOf(got), err)
	}
	if c.feeds.noKnown {
		t.Fatal("a transient error must not switch to full reads for good")
	}
	h.records = rec("04", "03", "02", "01")
	before := len(h.calls)
	got, err = c.Feed(t.Context(), "camp", 0)
	if err != nil || len(got) != 4 || !slices.Contains(h.calls[before], "--known") {
		t.Errorf("next call: %v, %v, argv %v; want --known again", idsOf(got), err, h.calls[before:])
	}
}
