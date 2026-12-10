package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

func TestPodDiscoverAndRetract(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LATTICE_POOL_ROOT", root)
	t.Setenv("LATTICE_POOL", "p1")
	t.Setenv("LATTICE_CAMPAIGN", "")
	as := func(unit, agent string) {
		t.Helper()
		t.Setenv("LATTICE_UNIT", unit)
		t.Setenv("LATTICE_POOL_AGENT", agent)
	}
	discover := func(args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		err := runDiscover(args, &out)
		return strings.TrimSpace(out.String()), err
	}

	// discover prints the short id; records store the full one.
	fullOf := func(short string) string {
		t.Helper()
		recs, err := pod.Feed(root, "p1", 0)
		if err != nil {
			t.Fatal(err)
		}
		id, err := findings.Resolve(recs, short)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	as("u1", "a1")
	blocker, err := discover("--kind", "blocker", "need the key")
	if err != nil || blocker != "u1/1" {
		t.Fatalf("blocker: id %q, err %v; want the short id u1/1", blocker, err)
	}
	rec, err := pod.Record(root, "p1", fullOf(blocker))
	if err != nil || rec.Kind != "blocker" || !longID.MatchString(rec.ID) {
		t.Fatalf("stored record %+v, err %v (a record is named by its full id)", rec, err)
	}
	if _, err := discover("--kind", "nonsense", "x"); err == nil || !strings.Contains(err.Error(), "--kind") {
		t.Fatalf("unknown kind: err %v", err)
	}

	repl, err := discover("--replaces", blocker, "need the key, again")
	if err != nil {
		t.Fatalf("replace own: %v", err)
	}
	if repl != "u1/2" {
		t.Fatalf("replace printed %q, want u1/2", repl)
	}
	if r, _ := pod.Record(root, "p1", fullOf(repl)); r.Action != "replace" || r.Target != fullOf(blocker) {
		t.Fatalf("replace record %+v: it keeps the full id as Target", r)
	}

	as("", "a1")
	poolFinding, err := discover("pool-only finding")
	if err != nil {
		t.Fatal(err)
	}
	if err := podRetract([]string{poolFinding, "mine"}); err != nil {
		t.Fatalf("agent-only retract own: %v", err)
	}
	as("u1", "a1")
	v3, err := discover("--replaces", repl, "v3")
	if err != nil {
		t.Fatalf("replace a replace record: %v", err)
	}
	if err := podRetract([]string{v3, "drop v3"}); err != nil {
		t.Fatalf("retract a replace record: %v", err)
	}
	retraction := firstID(t, root, "retract", fullOf(v3))

	refusals := []struct {
		name, unit, agent string
		run               func() error
		want              string
	}{
		{"retract of another unit's", "u2", "a1", func() error { return podRetract([]string{blocker, "no"}) }, "retract: " + blocker + " is u1's, not yours"},
		{"retract of a missing id", "u1", "a1", func() error { return podRetract([]string{"nope", "x"}) }, "retract: no finding nope"},
		{"replace of another unit's", "u2", "a1", func() error { _, err := discover("--replaces", blocker, "h"); return err }, "discover --replaces: " + blocker + " is u1's, not yours"},
		{"replace of a missing id", "u1", "a1", func() error { _, err := discover("--replaces", "nope", "h"); return err }, "discover --replaces: no finding nope"},
		{"retract of a retract record", "u1", "a1", func() error { return podRetract([]string{retraction, "x"}) }, "is a change record"},
		{"replace of a retract record", "u1", "a1", func() error { _, err := discover("--replaces", retraction, "h"); return err }, "is a change record"},
		{"retract with a blank reason", "u1", "a1", func() error { return podRetract([]string{blocker, " ", ""}) }, podUsage},
		{"retract with an empty reason", "u1", "a1", func() error { return podRetract([]string{blocker, ""}) }, podUsage},
		{"empty caller identity", "", "", func() error { return podRetract([]string{fullOf(blocker), "x"}) }, "is u1's, not yours"},
		{"agent-only caller, another's finding", "", "a2", func() error { return podRetract([]string{poolFinding, "x"}) }, "is a1's, not yours"},
	}
	for _, tc := range refusals {
		as(tc.unit, tc.agent)
		if err := tc.run(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want %q", tc.name, err, tc.want)
		}
	}

	as("u1", "a1")
	if err := podRetract([]string{blocker, "was", "wrong"}); err != nil {
		t.Fatalf("retract own: %v", err)
	}
	recs, _ := pod.Feed(root, "p1", 1)
	if len(recs) != 1 || recs[0].Action != "retract" || recs[0].Target != fullOf(blocker) || recs[0].Reason != "was wrong" {
		t.Fatalf("feed after retract: %+v", recs)
	}
	// a full id is accepted where a short one is
	if err := podRetract([]string{fullOf(repl), "full id"}); err != nil {
		t.Fatalf("retract by full id: %v", err)
	}
}

// longID is a full id: a 19-digit time and the agent.
var longID = regexp.MustCompile(`\d{19}-`)

// firstID is the newest record in p1's feed with the action and target.
func firstID(t *testing.T, root, action, target string) string {
	t.Helper()
	recs, _ := pod.Feed(root, "p1", 0)
	for _, r := range recs {
		if r.Action == action && r.Target == target {
			return r.ID
		}
	}
	t.Fatalf("no %s record for %s", action, target)
	return ""
}

func TestReadKnownIDs(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		want     []string
	}{
		{"empty", "", nil},
		{"blank lines and spaces", "a-1\n\n  b-2 \nc-3", []string{"a-1", "b-2", "c-3"}},
		{"duplicates", "a\na\n", []string{"a"}},
	} {
		got, err := readKnownIDs(strings.NewReader(tc.in))
		if err != nil || len(got) != len(tc.want) {
			t.Errorf("%s: %v, %v; want %v", tc.name, got, err, tc.want)
		}
		for _, id := range tc.want {
			if !got[id] {
				t.Errorf("%s: %q missing from %v", tc.name, id, got)
			}
		}
	}
}

func TestPodFeedKnownFlag(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		wantUse bool
	}{
		{"known with a bad value", []string{"c", "--known", "x"}, true},
		{"known last, no value", []string{"c", "--known"}, true},
		{"known first, no scope", []string{"--known", "-"}, true},
		{"known between scope and N", []string{"c", "--known", "-", "5"}, false},
		{"known after N", []string{"c", "5", "--known", "-"}, false},
		{"no known", []string{"c"}, false},
		{"bad N", []string{"c", "x", "--known", "-"}, true},
	} {
		in, err := os.Create(filepath.Join(t.TempDir(), "stdin"))
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdin
		os.Stdin = in
		err = podFeed(tc.args)
		os.Stdin = old
		in.Close()
		if gotUse := err != nil && err.Error() == podUsage; gotUse != tc.wantUse || (!tc.wantUse && err != nil) {
			t.Errorf("%s: err %v, want usage error %v", tc.name, err, tc.wantUse)
		}
	}
}

// A short id is resolved from its own unit's files, and a unit whose name
// starts with another's (u and u-b) is never taken for it.
func TestWhoRecordsReadsOnlyTheCallersUnit(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LATTICE_CAMPAIGN", "c")
	for _, unit := range []string{"u", "u-b", "v"} {
		if _, err := pod.Discover(root, pool.Discovery{At: time.Now().UTC(), Agent: "c-" + unit + "-1", Campaign: "c", Unit: unit, Headline: "from " + unit}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := whoRecords(root, "c", "u")
	if err != nil || len(got) != 1 || got[0].Unit != "u" {
		t.Fatalf("whoRecords(u) = %+v, %v; want u's one record", got, err)
	}
	t.Setenv("LATTICE_CAMPAIGN", "")
	if _, err := pod.Discover(root, pool.Discovery{At: time.Now().UTC(), Agent: "w1", Pool: "p", Headline: "pool"}); err != nil {
		t.Fatal(err)
	}
	if got, err := whoRecords(root, "p", "w1"); err != nil || len(got) != 1 {
		t.Fatalf("pool whoRecords = %+v, %v", got, err)
	}
}

// The record is written before its short id is read back: a read that
// cannot say it prints the full id and succeeds, so nobody files it twice.
func TestPrintShortFallsBackToTheFullID(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LATTICE_CAMPAIGN", "c")
	t.Setenv("LATTICE_UNIT", "u")
	t.Setenv("LATTICE_POOL_AGENT", "c-u-1")
	var out bytes.Buffer
	const id = "0000000000000000010-c-u-1" // in no feed
	if err := printShort(&out, root, "c", id); err != nil || strings.TrimSpace(out.String()) != id {
		t.Fatalf("printShort = %q, %v; want the full id and no error", out.String(), err)
	}
	// and the usual case: the short id
	path, err := pod.Discover(root, pool.Discovery{At: time.Now().UTC(), Agent: "c-u-1", Campaign: "c", Unit: "u", Headline: "h"})
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := printShort(&out, root, "c", strings.TrimSuffix(filepath.Base(path), ".json")); err != nil || strings.TrimSpace(out.String()) != "u/1" {
		t.Fatalf("printShort = %q, %v; want u/1", out.String(), err)
	}
}
