package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

func TestPodBoard(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LATTICE_POOL_ROOT", root)
	t.Setenv("LATTICE_POOL", "p1")
	t.Setenv("LATTICE_CAMPAIGN", "c")
	units := filepath.Join(root, "runs", "c", "units.json")
	if err := os.MkdirAll(filepath.Dir(units), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(units, []byte(`{"u1":{"Latest":1,"Done":true},"u2":{"Latest":1},"me":{"Latest":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	ids := map[string]string{} // test name -> the id the feed file gives it
	put := func(name, unit string, mins int, mut func(*pool.Discovery)) {
		t.Helper()
		d := pool.Discovery{At: t0.Add(time.Duration(mins) * time.Minute), Agent: "c-" + unit + "-1", Campaign: "c", Unit: unit, Importance: "normal", Headline: "head " + name, Evidence: "/lattice/ev/" + name}
		if mut != nil {
			mut(&d)
		}
		path, err := pod.Discover(root, d)
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = strings.TrimSuffix(filepath.Base(path), ".json")
	}
	put("f1", "u1", 0, nil) // finished peer, later corrected
	put("f2", "u1", 1, func(d *pool.Discovery) { d.Action, d.Target, d.Headline = "replace", ids["f1"], "head f2 (fixed)" })
	put("f3", "u2", 2, nil) // running peer
	put("f4", "u2", 3, func(d *pool.Discovery) { d.Kind = "blocker" })
	put("f5", "me", 4, nil)
	put("f6", "u2", 4, func(d *pool.Discovery) { d.Kind, d.Importance = "blocker", "high" })
	put("r1", "u1", 5, func(d *pool.Discovery) {
		d.Action, d.Target, d.Reason, d.Headline = "retract", ids["f2"], "bad data", ""
	})
	put("x1", "u2", 6, func(d *pool.Discovery) {
		d.Action, d.Target, d.Reason, d.Headline = "retract", ids["f5"], "not mine", ""
	})

	recs, err := pod.Feed(root, "c", 0)
	if err != nil {
		t.Fatal(err)
	}
	short := map[string]string{} // test name -> the short id the board shows
	for name, id := range ids {
		short[name] = findings.ShortIDs(recs)[id]
	}
	board := func(peers string, args ...string) string {
		t.Helper()
		t.Setenv("LATTICE_UNIT", "me")
		t.Setenv("LATTICE_POOL_AGENT", "c-me-1")
		t.Setenv("LATTICE_PEERS", peers)
		var out bytes.Buffer
		if err := runBoard(t.Context(), args, &out); err != nil {
			t.Fatalf("board %v: %v", args, err)
		}
		if longID.MatchString(out.String()) {
			t.Errorf("board %v shows a full id:\n%s", args, out.String())
		}
		return out.String()
	}
	has := func(label, got string, want, notWant []string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: lacks %q:\n%s", label, w, got)
			}
		}
		for _, w := range notWant {
			if strings.Contains(got, w) {
				t.Errorf("%s: has %q:\n%s", label, w, got)
			}
		}
	}

	has("independent", board("independent"), []string{"head f4", "head f5", "(/lattice/ev/f4)"}, []string{"head f1", "head f2", "head f3"})
	// ★ replaces a blocker's ⚠, so a high blocker's headline carries it.
	has("high blocker", board("independent"), []string{"★ " + short["f6"], "⚠ head f6", "⚠ " + short["f4"] + " u2"}, []string{"⚠ head f4"})
	has("unset peers is independent", board(""), []string{"head f4", "head f5"}, []string{"head f2", "head f3"})
	// u1's f1 was replaced by f2, which u1 retracted: nothing of u1 is open.
	has("finished", board("finished"), []string{"head f4", "head f5"}, []string{"head f1", "head f2", "head f3"})
	has("headlines", board("headlines"), []string{"u2", "head f3"}, []string{"(/lattice/ev/f3)", "head f1"})
	has("read", board("read"), []string{"head f3 (/lattice/ev/f3)"}, []string{"head f1", "head f2"})
	has("--all", board("read", "--all"), []string{"head f1 (/lattice/ev/f1) — superseded: replaced by " + short["f2"], "head f2 (fixed) (/lattice/ev/f2) — retracted: bad data"}, nil)
	has("--all finished", board("finished", "--all"), []string{"head f1 (/lattice/ev/f1)", "retracted: bad data", "head f4"}, []string{"head f3"})
	has("--all headlines", board("headlines", "--all"), []string{"head f1 — superseded\n", "head f2 (fixed) — retracted\n"}, []string{"(/lattice/ev/f1)", "replaced by", "bad data"})
	has("--all independent", board("independent", "--all"), []string{"head f4", "head f5"}, []string{"head f1", "head f2", "head f3"})
	// An ignored retract (x1 by u2 on f5) never shows in the history.
	for _, id := range []string{"f1", "f2"} { // by short id, and by full id
		has("--history "+id, board("read", "--history", short[id]), []string{"head f1", "head f2", "retracted: bad data", "superseded"}, []string{"not mine"})
		has("--history full "+id, board("read", "--history", ids[id]), []string{"head f1", "head f2", "retracted: bad data", "superseded"}, []string{"not mine"})
	}
	has("--history headlines hides why", board("headlines", "--history", short["f1"]), []string{"head f1", "retracted"}, []string{"bad data", "replaced by", "(/lattice/ev/"})
	has("--history of f5", board("read", "--history", short["f5"]), []string{"head f5"}, []string{"not mine", "retracted"})
	has("--history respects visibility", board("independent", "--history", short["f1"]), []string{"no finding"}, []string{"head f1", "bad data"})
}

func TestPodBoardEmpty(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LATTICE_POOL_ROOT", root)
	t.Setenv("LATTICE_CAMPAIGN", "c")
	t.Setenv("LATTICE_POOL", "")
	t.Setenv("LATTICE_UNIT", "me")
	t.Setenv("LATTICE_PEERS", "read")
	var out bytes.Buffer
	if err := runBoard(t.Context(), nil, &out); err != nil || !strings.Contains(out.String(), "no findings on the board yet") {
		t.Fatalf("empty: %q, %v", out.String(), err)
	}
	d := pool.Discovery{At: time.Now(), Agent: "c-u-1", Campaign: "c", Unit: "u", Headline: "h"}
	path, err := pod.Discover(root, d)
	if err != nil {
		t.Fatal(err)
	}
	r := d
	r.Action, r.Target, r.Reason, r.Headline, r.At = "retract", strings.TrimSuffix(filepath.Base(path), ".json"), "oops", "", d.At.Add(time.Minute)
	if _, err := pod.Discover(root, r); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runBoard(t.Context(), nil, &out); err != nil || !strings.Contains(out.String(), "1 withdrawn") || !strings.Contains(out.String(), "--all") {
		t.Fatalf("only withdrawn: %q, %v", out.String(), err)
	}
}
