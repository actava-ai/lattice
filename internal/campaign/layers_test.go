package campaign

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// bandView is a band as a test compares it: its name, its unit count, its
// bond and what else it needs.
type bandView struct {
	name  string
	n     int
	bond  string
	also  []string
	depth int
}

func viewOf(bs []Band) []bandView {
	out := make([]bandView, 0, len(bs))
	for _, b := range bs {
		out = append(out, bandView{b.Name, len(b.Units), b.Bond, b.Also, b.Depth})
	}
	return out
}

func TestLayers(t *testing.T) {
	head := "[campaign]\npool = \"p\"\n"
	for _, tc := range []struct {
		name, file string
		want       []bandView
	}{
		{"one group, no needs", head + "[unit.run]\ncount = \"50\"\ngoal = \"g\"\n",
			[]bandView{{"run", 50, "", nil, 0}}},
		{"fan-in", head + "[unit.research]\ncount = \"9\"\ngoal = \"g\"\n[unit.synthesis]\ngoal = \"s\"\nneeds = [\"research\"]\n",
			[]bandView{{"research", 9, "", nil, 0}, {"synthesis", 1, "synthesis needs all 9 research", nil, 1}}},
		{"chain", head + "[unit.a]\ncmd = \"a\"\n[unit.b]\ncmd = \"b\"\nneeds = [\"a\"]\n[unit.c]\ncmd = \"c\"\nneeds = [\"b\"]\n",
			[]bandView{{"a", 1, "", nil, 0}, {"b", 1, "b needs a", nil, 1}, {"c", 1, "c needs b", nil, 2}}},
		{"all-to-all pipeline", head + "[unit.fetch]\ncount = \"200\"\ncmd = \"f\"\n[unit.analyse]\ncount = \"200\"\ngoal = \"a\"\nneeds = [\"fetch\"]\n[unit.rank]\ngoal = \"r\"\nneeds = [\"analyse\"]\n",
			[]bandView{{"fetch", 200, "", nil, 0}, {"analyse", 200, "every analyse needs all 200 fetch", nil, 1}, {"rank", 1, "rank needs all 200 analyse", nil, 2}}},
		{"one to many", head + "[unit.prep]\ncmd = \"p\"\n[unit.assay]\ncount = \"500\"\ngoal = \"a\"\nneeds = [\"prep\"]\n",
			[]bandView{{"prep", 1, "", nil, 0}, {"assay", 500, "every assay needs prep", nil, 1}}},
		{"a need on single IDs", head + "[unit.fit]\ncount = \"12\"\ngoal = \"f\"\n[unit.report]\ncount = \"3\"\ngoal = \"r\"\nneeds = [\"fit-001\", \"fit-002\", \"fit-003\", \"fit-004\", \"fit-005\"]\n",
			[]bandView{{"fit", 12, "", nil, 0}, {"report", 3, "every report needs 5 of 12 fit", nil, 1}}},
		{"a need that skips a layer", head + "[unit.prep]\ncmd = \"p\"\n[unit.assay]\ncount = \"4\"\ngoal = \"a\"\nneeds = [\"prep\"]\n[unit.rank]\ngoal = \"r\"\nneeds = [\"assay\", \"prep\"]\n",
			[]bandView{{"prep", 1, "", nil, 0}, {"assay", 4, "every assay needs prep", nil, 1}, {"rank", 1, "rank needs all 4 assay", []string{"prep"}, 2}}},
		{"merged units that need the same", head + "[unit.data]\ncount = \"3\"\ncmd = \"d\"\n[unit.alpha]\ngoal = \"a\"\nneeds = [\"data\"]\n[unit.beta]\ngoal = \"b\"\nneeds = [\"data\"]\n",
			[]bandView{{"data", 3, "", nil, 0}, {"layer 2", 2, "every unit of layer 2 needs all 3 data", nil, 1}}},
		{"one-unit groups merge", head + "[unit.data]\ncount = \"3\"\ncmd = \"d\"\n[unit.alpha]\ngoal = \"a\"\nneeds = [\"data\"]\n[unit.beta]\ngoal = \"b\"\nneeds = [\"data\"]\n[unit.gamma]\ngoal = \"c\"\nneeds = [\"data-001\"]\n[unit.sum]\ngoal = \"s\"\nneeds = [\"alpha\", \"beta\"]\n",
			[]bandView{{"data", 3, "", nil, 0}, {"layer 2", 3, "units of layer 2 need data (3 between them)", nil, 1}, {"sum", 1, "sum needs 2 of 3 in layer 2", nil, 2}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := viewOf(Layers(mustParse(t, tc.file)))
			if !slices.EqualFunc(got, tc.want, func(a, b bandView) bool {
				return a.name == b.name && a.n == b.n && a.bond == b.bond && slices.Equal(a.also, b.also) && a.depth == b.depth
			}) {
				t.Errorf("bands\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

// Merged one-unit groups that need different things say how many of them
// need the band above.
func TestLayersPartOfAMergedBand(t *testing.T) {
	s := mustParse(t, "[campaign]\npool = \"p\"\n[unit.data]\ncount = \"2\"\ncmd = \"d\"\n[unit.x]\ncmd = \"x\"\n[unit.alpha]\ngoal = \"a\"\nneeds = [\"data\"]\n[unit.beta]\ngoal = \"b\"\nneeds = [\"data\", \"x\"]\n[unit.gamma]\ngoal = \"c\"\nneeds = [\"x\"]\n")
	bs := Layers(s)
	if len(bs) != 3 || bs[2].Name != "layer 2" || bs[2].Bond != "2 of layer 2 need x" || !slices.Equal(bs[2].Also, []string{"data"}) {
		t.Errorf("bands = %+v", viewOf(bs))
	}
}

// Bonds join groups, so a 5000-unit screen is laid out in a moment.
func TestLayersOfFiveThousandUnits(t *testing.T) {
	s := mustParse(t, "[campaign]\npool = \"p\"\n[unit.prep]\ncmd = \"p\"\n[unit.assay]\ncount = \"5000\"\ngoal = \"a\"\nneeds = [\"prep\"]\n[unit.rank]\ngoal = \"r\"\nneeds = [\"assay\"]\n")
	start := time.Now()
	bs := Layers(s)
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("Layers took %v", took)
	}
	if len(bs) != 3 || len(bs[1].Units) != 5000 || bs[2].Bond != "rank needs all 5000 assay" {
		t.Errorf("bands = %+v", viewOf(bs))
	}
}

// items gives each unit its item, so the map can name it.
func TestParseKeepsTheItem(t *testing.T) {
	s := mustParse(t, "[campaign]\npool = \"p\"\n[unit.migrate]\nitems = [\"auth\", \"ledger\"]\ngoal = \"upgrade {item}\"\n[unit.verify]\ngoal = \"v\"\nneeds = [\"migrate\"]\n")
	var got []string
	for _, u := range s.Units {
		got = append(got, u.ID+"="+u.Item)
	}
	if want := []string{"migrate-001=auth", "migrate-002=ledger", "verify="}; !slices.Equal(got, want) {
		t.Errorf("items = %v, want %v", got, want)
	}
}

// Replay keeps when a unit's latest attempt ended, done or failed, and
// forgets it when another attempt starts.
func TestReplayEnded(t *testing.T) {
	s := mustParse(t, "[campaign]\npool = \"p\"\nretries = \"1\"\n[unit.a]\ncmd = \"a\"\n[unit.b]\ncmd = \"b\"\n")
	t0 := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	for _, tc := range []struct {
		name string
		evs  []Event
		want map[string]time.Time
	}{
		{"done", []Event{{At: at(0), Ev: EvStarted, Unit: "a", Attempt: 1}, {At: at(4), Ev: EvDone, Unit: "a"}}, map[string]time.Time{"a": at(4), "b": {}}},
		{"failed", []Event{{At: at(0), Ev: EvStarted, Unit: "b", Attempt: 1}, {At: at(2), Ev: EvFailed, Unit: "b"}}, map[string]time.Time{"b": at(2)}},
		{"running again", []Event{{At: at(0), Ev: EvStarted, Unit: "b", Attempt: 1}, {At: at(2), Ev: EvFailed, Unit: "b"}, {At: at(3), Ev: EvStarted, Unit: "b", Attempt: 2}}, map[string]time.Time{"b": {}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := Replay(s, tc.evs)
			for u, want := range tc.want {
				if got := st.Units[u].Ended; !got.Equal(want) {
					t.Errorf("%s ended %v, want %v", u, got, want)
				}
			}
		})
	}
}

func TestReportTitle(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"a heading", "Written 2026-12-09 by the synthesis unit.\n\n# ANT: next-week forecast\n\nbody\n", "ANT: next-week forecast"},
		{"no heading", "All 9 units agree.\n", "All 9 units agree."},
		{"the withdrawn findings are no title", "# unit synthesis\n\n=== summary.md ===\nAll 9 units agree.\n\n\n# Findings withdrawn\n\n- research-002: wrong\n", "All 9 units agree."},
		{"nothing before the withdrawn findings", "# Findings withdrawn\n\n## a heading under it\n", ""},
		{"as WriteReport writes it", "# unit synthesis\n\n=== summary.md ===\nWritten 2026-12-09.\n\n## ANT: next-week forecast\n", "ANT: next-week forecast"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ReportFile), []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := ReportTitle(dir); got != tc.want {
				t.Errorf("ReportTitle = %q, want %q", got, tc.want)
			}
		})
	}
	if got := ReportTitle(t.TempDir()); got != "" {
		t.Errorf("no report: %q", got)
	}
}

// A unit that failed, was retried and then ended done keeps when its first
// attempt started, and ends when its last did.
func TestReplayKeepsTheFirstStart(t *testing.T) {
	s := mustParse(t, "[campaign]\npool = \"p\"\nretries = \"0\"\n[unit.a]\ncmd = \"a\"\n")
	t0 := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	st := Replay(s, []Event{
		{At: at(0), Ev: EvStarted, Unit: "a", Attempt: 1},
		{At: at(2), Ev: EvFailed, Unit: "a", Attempt: 1},
		{At: at(3), Ev: EvRetry, Unit: "a"},
		{At: at(5), Ev: EvStarted, Unit: "a", Attempt: 2},
		{At: at(9), Ev: EvDone, Unit: "a", Attempt: 2},
	})
	us := st.Units["a"]
	if us.State != Done || !us.First.Equal(at(0)) || !us.Started.Equal(at(5)) || !us.Ended.Equal(at(9)) {
		t.Errorf("unit %+v: want done, first start 09:00, latest 09:05, ended 09:09", us)
	}
}
