package pod

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

// writeFeed puts n records (ids 0000000000000000001-a, ...) and one
// unparsable file in scope's feed, and returns the ids oldest first.
func writeFeed(t *testing.T, root, scope string, n int) []string {
	t.Helper()
	dir := filepath.Join(root, relRoot(pool.FeedDir(scope)))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("%019d-a", i*10)
		b, _ := json.Marshal(pool.Discovery{Agent: "a", Campaign: scope, Headline: id})
		if err := os.WriteFile(filepath.Join(dir, id+".json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%019d-a.json", 5)), []byte("{half"), 0o644); err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestFeedParallelKeepsOrderAndLimit(t *testing.T) {
	root := t.TempDir()
	ids := writeFeed(t, root, "c", 150) // more than one GatherParallel batch
	for _, tc := range []struct {
		limit, want int
	}{{0, 150}, {1, 1}, {10, 10}, {GatherParallel, GatherParallel}, {GatherParallel + 1, GatherParallel + 1}, {1000, 150}} {
		got, err := Feed(root, "c", tc.limit)
		if err != nil || len(got) != tc.want {
			t.Fatalf("Feed limit %d: %d records, %v; want %d", tc.limit, len(got), err, tc.want)
		}
		for i, d := range got {
			if want := ids[len(ids)-1-i]; d.ID != want || d.Headline != want {
				t.Fatalf("limit %d: record %d is %q, want %q (newest first)", tc.limit, i, d.ID, want)
			}
		}
	}
	if got, err := Feed(root, "nope", 0); err != nil || got == nil || len(got) != 0 {
		t.Errorf("missing scope: %v, %v; want an empty list", got, err)
	}
}

func TestFeedUnknownIsExactIncludingLateArrivals(t *testing.T) {
	root := t.TempDir()
	ids := writeFeed(t, root, "c", 100)
	for _, tc := range []struct {
		name  string
		known []string
		limit int
		want  []string // newest first
	}{
		{"none known", nil, 0, append([]string(nil), reverse(ids)...)},
		{"all known", ids, 0, nil},
		{"newest known", ids[len(ids)-3:], 0, reverse(ids[:len(ids)-3])},
		// A record that sorts before every known one: it arrived late.
		{"oldest unknown", ids[1:], 0, ids[:1]},
		{"gap in the middle", append(append([]string(nil), ids[:40]...), ids[41:]...), 0, ids[40:41]},
		{"limit applies to the unknown", ids[:10], 2, reverse(ids[10:])[:2]},
	} {
		known := map[string]bool{}
		for _, id := range tc.known {
			known[id] = true
		}
		got, err := FeedUnknown(root, "c", tc.limit, known)
		if err != nil || len(got) != len(tc.want) {
			t.Fatalf("%s: %d records, %v; want %d", tc.name, len(got), err, len(tc.want))
		}
		for i, d := range got {
			if d.ID != tc.want[i] {
				t.Fatalf("%s: record %d is %q, want %q", tc.name, i, d.ID, tc.want[i])
			}
		}
	}
}

func reverse(s []string) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[len(s)-1-i] = v
	}
	return out
}

func TestFeedIgnoresNonRecordFiles(t *testing.T) {
	root := t.TempDir()
	ids := writeFeed(t, root, "c", 3)
	dir := filepath.Join(root, relRoot(pool.FeedDir("c")))
	b, _ := json.Marshal(pool.Discovery{Agent: "a", Headline: "half published"})
	for _, name := range []string{ids[2] + ".json.tmp", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, known := range []map[string]bool{nil, {ids[0]: true}} {
		got, err := FeedUnknown(root, "c", 0, known)
		if err != nil || len(got) != 3-len(known) {
			t.Fatalf("known %v: %d records, %v; want only the .json files", known, len(got), err)
		}
		for _, d := range got {
			if strings.Contains(d.ID, ".") || d.Headline == "half published" {
				t.Errorf("a non-record file came back: %+v", d)
			}
		}
	}
}

func TestAgentOfID(t *testing.T) {
	for _, tc := range []struct{ id, want string }{
		{"1764720000123456789-wsp-g1-3", "wsp-g1-3"},
		{"0000000000000000010-a", "a"},
		{"short", ""},
		{"1764720000123456789", ""},
		{"1764720000123456789x-a", ""},
	} {
		if got := AgentOfID(tc.id); got != tc.want {
			t.Errorf("AgentOfID(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}
}

// FeedWhere reads only the files keep accepts: a file it rejects is never
// opened, so an unreadable one among them is no matter.
func TestFeedWhereReadsOnlyAcceptedFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, relRoot(pool.FeedDir("c")))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, agent := range []string{"c-u1-1", "c-u2-1", "c-u1-2"} {
		b, _ := json.Marshal(pool.Discovery{Agent: agent, Campaign: "c", Headline: agent})
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%019d-%s.json", (i+1)*10, agent)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var asked []string
	got, err := FeedWhere(root, "c", func(id string) bool {
		asked = append(asked, id)
		return strings.HasPrefix(AgentOfID(id), "c-u1-")
	})
	if err != nil || len(got) != 2 || got[0].Agent != "c-u1-2" || got[1].Agent != "c-u1-1" {
		t.Fatalf("FeedWhere = %+v, %v; want u1's two, newest first", got, err)
	}
	if len(asked) != 3 {
		t.Errorf("keep asked %d times, want once per file", len(asked))
	}
	if none, err := FeedWhere(root, "nope", func(string) bool { return true }); err != nil || len(none) != 0 {
		t.Errorf("missing scope: %v, %v", none, err)
	}
}
