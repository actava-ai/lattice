package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/pool"
)

func writeFile(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func endedSource(t *testing.T) (*campaignSource, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	writeCampaign(t, home, "c1", "", 0)
	spec, log, err := campaign.Load(home, "c1")
	if err != nil {
		t.Fatal(err)
	}
	return &campaignSource{id: "c1", spec: spec, log: log, ended: true}, home
}

// An ended campaign's unit shows its whole step log and its summary from
// the results it brought home, and says when it has no step log.
func TestSourceDetailReadsTheWholeStepLogFromTheResults(t *testing.T) {
	src, home := endedSource(t)
	results := campaign.ResultsDir(home, "c1")
	var log strings.Builder
	for i := range 300 { // more than the 12 lines the view used to show
		log.WriteString("step " + strings.Repeat("x", i%7) + "\n")
	}
	log.WriteString("result: the answer is 42\n")
	writeFile(t, filepath.Join(results, "a", "progress.log"), "first step\n"+log.String())
	writeFile(t, filepath.Join(results, "a", "summary.md"), "# The answer\n42")
	d, err := src.Detail(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if !d.Steps || !strings.HasPrefix(d.Log, "first step\n") || !strings.Contains(d.Log, "result: the answer is 42") || d.LogAge == "" {
		t.Errorf("step log %d bytes, age %q: want all of it", len(d.Log), d.LogAge)
	}
	if !slices.Contains(d.Files, "42") || strings.Contains(strings.Join(d.Files, "\n"), "result:") {
		t.Errorf("summary %q: want summary.md only", d.Files)
	}
	if err := os.Remove(filepath.Join(results, "a", "progress.log")); err != nil {
		t.Fatal(err)
	}
	if d, _ = src.Detail(t.Context(), "a"); d.Log != "" || !d.Steps {
		t.Errorf("no step log: Log %q, Steps %v; want none, shown as none", d.Log, d.Steps)
	}
}

// A finding's evidence is read where it is on this laptop (the results,
// a local unit's folder), never outside them; elsewhere it is "".
func TestSourceEvidence(t *testing.T) {
	src, home := endedSource(t)
	writeFile(t, filepath.Join(campaign.ResultsDir(home, "c1"), "a", "ev.md"), "the numbers")
	writeFile(t, filepath.Join(localRoot("c1"), "runs", "c1", "units", "a", "local.md"), "local numbers")
	writeFile(t, filepath.Join(home, "secret"), "no")
	for _, tc := range []struct{ evidence, want string }{
		{pool.UnitDir("c1", "a") + "/ev.md", "the numbers"},
		{"ev.md", "the numbers"},
		{pool.UnitDir("c1", "a") + "/local.md", "local numbers"},
		{"local.md", "local numbers"},
		{pool.UnitDir("c1", "a") + "/gone.md", ""},
		{"../../../../secret", ""},
		{"/lattice/../../secret", ""},
	} {
		got, err := src.Evidence(t.Context(), gridview.Item{Unit: "a", Evidence: tc.evidence})
		if err != nil || got != tc.want {
			t.Errorf("Evidence(%q) = %q, %v; want %q", tc.evidence, got, err, tc.want)
		}
	}
}

// The grid's tmux mouse bindings hand clicks and the wheel to the pane, so
// the dashboard's mouse works across the split, and a drag in the
// dashboard to copy-mode. They stay as they are.
func TestGridMouseBindingsUnchanged(t *testing.T) {
	want := map[string]string{
		"MouseDown1Pane":   "select-pane -t = \\; send-keys -M",
		"MouseDrag1Border": "resize-pane -M",
		"MouseDrag1Pane":   "if-shell -F #{||:#{pane_in_mode},#{&&:#{mouse_any_flag},#{!=:#{@lattice_grid_name},dashboard}}} send-keys -M copy-mode -M",
		"WheelUpPane":      "if-shell -F #{||:#{alternate_on},#{pane_in_mode},#{mouse_any_flag}} send-keys -M copy-mode -e",
		"WheelDownPane":    "send-keys -M",
	}
	got := map[string]string{}
	for _, b := range gridBinds {
		if strings.HasPrefix(b[0], "Mouse") || strings.HasPrefix(b[0], "Wheel") {
			got[b[0]] = strings.Join(b[1:], " ")
		}
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("mouse bindings %v, want %v", got, want)
	}
}

// While the campaign runs, a running unit's step log never comes from the
// results (`lattice campaign results` can bring them home mid-run).
func TestSourceRunningUnitSkipsTheResults(t *testing.T) {
	src, home := endedSource(t)
	src.ended = false
	writeFile(t, filepath.Join(campaign.ResultsDir(home, "c1"), "a", "progress.log"), "old copy\n")
	writeFile(t, filepath.Join(localRoot("c1"), "runs", "c1", "units", "a", "progress.log"), "live step\n")
	log, age, err := src.stepLog(t.Context(), "a", false)
	if err != nil || !strings.Contains(log, "live step") || !strings.HasSuffix(age, "s old") {
		t.Errorf("running unit: log %q, age %q, err %v; want the live copy", log, age, err)
	}
	if log, _, _ := src.stepLog(t.Context(), "a", true); !strings.Contains(log, "old copy") {
		t.Errorf("stopped unit: log %q, want the results' copy", log)
	}
}

// A step log over the read cap shows its end, from a whole line.
func TestSourceReadsTheEndOfALongStepLog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "progress.log")
	var b strings.Builder
	for i := range 2000 {
		b.WriteString("step " + strings.Repeat("y", i%50) + "\n")
	}
	b.WriteString("result: last\n")
	writeFile(t, p, b.String())
	text, _, err := readLocal(p, 4<<10, true)
	if err != nil || !strings.HasSuffix(text, "result: last\n") || !strings.HasPrefix(text, "… (the start is cut") || !strings.Contains(text, ")\nstep ") {
		t.Errorf("end of a long log: err %v, %q…%q", err, text[:min(80, len(text))], text[max(0, len(text)-20):])
	}
}

// A unit's only high finding, from an earlier attempt, no longer stands:
// the unit view lists it dimmed with why and never draws ★.
func TestSourceDetailDoesNotStarASupersededFinding(t *testing.T) {
	src, _ := endedSource(t)
	if err := src.log.Append(campaign.Event{At: time.Now(), Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: campaign.AgentName("c1", "a", 1)}, campaign.Event{At: time.Now(), Ev: campaign.EvFailed, Unit: "a", Attempt: 1}, campaign.Event{At: time.Now(), Ev: campaign.EvStarted, Unit: "a", Attempt: 2, Agent: campaign.AgentName("c1", "a", 2)}, campaign.Event{At: time.Now(), Ev: campaign.EvDone, Unit: "a", Attempt: 2}); err != nil {
		t.Fatal(err)
	}
	src.feed = []pool.Discovery{
		{ID: "old", Campaign: "c1", Unit: "a", Agent: campaign.AgentName("c1", "a", 1), Headline: "old star", Importance: pool.High, At: time.Now().Add(-time.Hour)},
		{ID: "r", Campaign: "c1", Unit: "a", Agent: campaign.AgentName("c1", "a", 1), Action: "retract", Target: "zzz", Reason: "x", At: time.Now()},
	}
	d, err := src.Detail(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 1 {
		t.Fatalf("items = %+v, want the one finding and no change record", d.Items)
	}
	it := d.Items[0]
	if it.State == gridview.Found || it.Status != "superseded" || !strings.Contains(it.Why, "attempt 2") {
		t.Errorf("item = %+v, want superseded, not Found, with why", it)
	}
}

// A finished unit whose results came home without an answer says so in its
// cell and lists what it wrote in its view; one with an answer
// shows its headline, and one whose results never came home, one that
// failed, a unit of a campaign still running and one of over 1,000 units
// claim nothing.
func TestSourceUnitWithoutSummary(t *testing.T) {
	const spec1 = "[campaign]\npool = \"p\"\n\n[unit.a]\ncmd = \"true\"\n"
	many := map[string]string{}
	for i := range 10 {
		many[fmt.Sprintf("f%d.json", i)] = "{}"
	}
	const fromLive = "result: success · 3 turns"
	for _, tc := range []struct {
		name   string
		spec   string
		ev     string // the unit's last event
		files  map[string]string
		ended  bool
		line   string
		detail string // the view's answer, whole
	}{
		{"script output only", spec1, "done", map[string]string{"aime.json": "{}", "progress.log": "ok"}, true,
			noSummary, "(no summary.md; it wrote aime.json, progress.log)"},
		{"summary", spec1, "done", map[string]string{"summary.md": "# Eval\npass@8 0.767", "aime.json": "{}"}, true,
			"pass@8 0.767", "=== summary.md ===\n# Eval\npass@8 0.767"},
		{"result.md only", spec1, "done", map[string]string{"result.md": "# R\nthe result"}, true,
			"the result", "=== result.md ===\n# R\nthe result"},
		{"a summary with no headline", spec1, "done", map[string]string{"summary.md": "| a | b |"}, true,
			fromLive, "=== summary.md ===\n| a | b |"},
		{"markdown only in a folder", spec1, "done", map[string]string{"sub/notes.md": "x", "aime.json": "{}"}, true,
			noSummary, "(no summary.md; it wrote aime.json, sub/)"},
		{"steer notes and hidden files", spec1, "done", map[string]string{campaign.SteerFile: "note", ".tmp": "x", "aime.json": "{}"}, true,
			noSummary, "(no summary.md; it wrote aime.json)"},
		{"many files", spec1, "done", many, true,
			noSummary, "(no summary.md; it wrote f0.json, f1.json, f2.json, f3.json, f4.json, f5.json, f6.json, f7.json, and 2 more)"},
		{"nothing came home", spec1, "done", nil, true, fromLive, "(no answer came home)"},
		{"failed", "[campaign]\npool = \"p\"\nretries = \"0\"\n\n[unit.a]\ncmd = \"true\"\n", "failed", map[string]string{"aime.json": "{}"}, true, "boom", "(no answer came home)"},
		{"still running", spec1, "done", map[string]string{"aime.json": "{}"}, false, fromLive, ""},
		{"over 1,000 units", "[campaign]\npool = \"p\"\n\n[unit.a]\ncount = \"1001\"\ncmd = \"true\"\n", "done",
			map[string]string{"aime.json": "{}"}, true, fromLive, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("LATTICE_HOME", home)
			writeSpecCampaign(t, home, "c1", tc.spec, "")
			spec, _, err := campaign.Load(home, "c1")
			if err != nil {
				t.Fatal(err)
			}
			id := spec.Units[0].ID
			ev := fmt.Sprintf(`{"ev":"started","unit":%q,"attempt":1}`+"\n"+`{"ev":%q,"unit":%q,"note":"boom"}`+"\n", id, tc.ev, id)
			writeFile(t, filepath.Join(campaign.Dir(home, "c1"), "state.jsonl"), ev)
			spec, log, err := campaign.Load(home, "c1")
			if err != nil {
				t.Fatal(err)
			}
			src := &campaignSource{id: "c1", spec: spec, log: log, ended: tc.ended}
			for name, text := range tc.files {
				writeFile(t, filepath.Join(campaign.ResultsDir(home, "c1"), id, name), text)
			}
			st, err := src.state()
			if err != nil {
				t.Fatal(err)
			}
			live := map[string]pool.Status{st.Units[id].Agent: {Line: fromLive}}
			if got := src.unitLine(id, st.Units[id], live, nil); got != tc.line {
				t.Errorf("cell line %q, want %q", got, tc.line)
			}
			if tc.detail == "" {
				return // the unit's view reads the volume or is not asked for
			}
			d, err := src.Detail(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(d.Files, "\n"); got != tc.detail {
				t.Errorf("detail %q, want %q", got, tc.detail)
			}
		})
	}
}
