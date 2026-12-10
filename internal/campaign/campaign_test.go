package campaign

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

const diamond = `
[campaign]
pool = "p"
retries = "1"
[unit.synth]
cmd = "cat"
needs = ["fit", "flaky"]
[unit.fetch]
cmd = "fetch"
[unit.flaky]
cmd = "flaky"
needs = ["fetch"]
[unit.fit]
goal = "fit it"
needs = ["fetch"]
`

func mustParse(t *testing.T, text string) Spec {
	t.Helper()
	s, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ids(us []Unit) []string {
	var out []string
	for _, u := range us {
		out = append(out, u.ID)
	}
	return out
}

func TestParseOrdersByNeeds(t *testing.T) {
	s := mustParse(t, diamond)
	if got, want := ids(s.Units), []string{"fetch", "fit", "flaky", "synth"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if s.OnFail != "stop" || s.Units[0].Retries != 1 {
		t.Errorf("defaults: on_fail %q, retries %d", s.OnFail, s.Units[0].Retries)
	}
}

// Goal units run on Claude unless the file names Codex: a
// unit's tool, a campaign default, or tools alternating over a group;
// each tool gets its own model.
func TestParseTools(t *testing.T) {
	s := mustParse(t, "[campaign]\npool = \"p\"\nmodel = \"haiku\"\ncodex_model = \"gpt-5.5\"\n"+
		"[unit.fit]\ncount = \"3\"\ngoal = \"fit {i}\"\ntools = [\"claude\", \"codex\"]\n"+
		"[unit.synth]\ngoal = \"compare\"\ntool = \"codex\"\nmodel = \"o9\"\nneeds = [\"fit\"]\n"+
		"[unit.plain]\ngoal = \"x\"\n[unit.sh]\ncmd = \"echo\"\n")
	got := map[string]string{}
	for _, u := range s.Units {
		got[u.ID] = u.Tool + " " + u.Model
	}
	want := map[string]string{"fit-001": "claude haiku", "fit-002": "codex gpt-5.5", "fit-003": "claude haiku",
		"synth": "codex o9", "plain": "claude haiku", "sh": " "}
	if !maps.Equal(got, want) {
		t.Errorf("tools %v, want %v", got, want)
	}
	if !s.UsesCodex() || mustParse(t, "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\n").UsesCodex() {
		t.Error("UsesCodex")
	}
	if u := mustParse(t, "[campaign]\npool = \"p\"\ntool = \"codex\"\n[unit.a]\ngoal = \"x\"\n").Units[0]; u.Tool != ToolCodex {
		t.Errorf("campaign default tool: %q", u.Tool)
	}
}

func TestParseRefuses(t *testing.T) {
	for name, text := range map[string]string{
		"cycle":          "[campaign]\npool = \"p\"\n[unit.a]\ncmd = \"x\"\nneeds = [\"b\"]\n[unit.b]\ncmd = \"x\"\nneeds = [\"a\"]\n",
		"unknown need":   "[campaign]\npool = \"p\"\n[unit.a]\ncmd = \"x\"\nneeds = [\"zz\"]\n",
		"cmd and goal":   "[campaign]\npool = \"p\"\n[unit.a]\ncmd = \"x\"\ngoal = \"y\"\n",
		"no pool":        "[unit.a]\ncmd = \"x\"\n",
		"no units":       "[campaign]\npool = \"p\"\n",
		"bad on_fail":    "[campaign]\npool = \"p\"\non_fail = \"retry\"\n[unit.a]\ncmd = \"x\"\n",
		"negative tries": "[campaign]\npool = \"p\"\nretries = \"-1\"\n[unit.a]\ncmd = \"x\"\n",
		"unknown tool":   "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\ntool = \"gemini\"\n",
		"tool and tools": "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\ntool = \"codex\"\ntools = [\"claude\"]\n",
		"model on tools": "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\nmodel = \"m\"\ntools = [\"claude\", \"codex\"]\n",
		"bad default":    "[campaign]\npool = \"p\"\ntool = \"copilot\"\n[unit.a]\ngoal = \"x\"\n",
		"count != items": "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x {item}\"\ncount = \"3\"\nitems = [\"A\", \"B\"]\n",
		"item, no items": "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x {item}\"\ncount = \"2\"\n",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

// items gives each unit its item by name, so no unit counts down a list
// to find its own (6 % miscounted live, 2026-12-01).
func TestParseItems(t *testing.T) {
	for _, tc := range []struct {
		name, count string
		goals       []string
	}{
		{"items alone", "", []string{"lens 001 on AAPL", "lens 002 on MSFT", "lens 003 on NVDA"}},
		{"count that agrees", "count = \"3\"\n", []string{"lens 001 on AAPL", "lens 002 on MSFT", "lens 003 on NVDA"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := mustParse(t, "[campaign]\npool = \"p\"\n[unit.lens]\n"+tc.count+
				"items = [\"AAPL\", \"MSFT\", \"NVDA\"]\ngoal = \"lens {i} on {item}\"\n"+
				"[unit.fetch]\nitems = [\"x y\"]\ncmd = \"get '{item}' > {i}.csv\"\n")
			var goals []string
			for _, u := range s.Units {
				if u.Group == "lens" {
					goals = append(goals, u.Goal)
				}
			}
			if !slices.Equal(goals, tc.goals) {
				t.Errorf("goals = %q, want %q", goals, tc.goals)
			}
			if got := ids(s.Units); !slices.Equal(got, []string{"fetch-001", "lens-001", "lens-002", "lens-003"}) {
				t.Errorf("units = %v", got)
			}
			if s.Units[0].Cmd != "get 'x y' > 001.csv" {
				t.Errorf("one item's cmd = %q", s.Units[0].Cmd)
			}
		})
	}
}

func ev(kind, unit string, attempt int) Event {
	return Event{Ev: kind, Unit: unit, Attempt: attempt, Agent: AgentName("c", unit, attempt)}
}

// The diamond runs as S1 ran it live: fetch, then fit and flaky in
// parallel, flaky failing once and passing on its retry, then synth.
func TestScheduleDiamondWithARetry(t *testing.T) {
	s := mustParse(t, diamond)
	var log []Event
	step := func(want []string, evs ...Event) {
		t.Helper()
		log = append(log, evs...)
		_, start := Next(s, Replay(s, log), 10)
		if got := ids(start); !slices.Equal(got, want) {
			t.Fatalf("after %v: start %v, want %v", evs, got, want)
		}
		for _, u := range start {
			log = append(log, ev(EvStarted, u.ID, Replay(s, log).Units[u.ID].Attempts+1))
		}
	}
	step([]string{"fetch"})
	step([]string{"fit", "flaky"}, ev(EvDone, "fetch", 1))
	step([]string{"flaky"}, ev(EvFailed, "flaky", 1))
	step(nil, ev(EvDone, "fit", 1))
	step([]string{"synth"}, ev(EvDone, "flaky", 2))
	step(nil, ev(EvDone, "synth", 1))
	st := Replay(s, log)
	if !Finished(st) || st.Units["flaky"].Attempts != 2 || st.Units["flaky"].Fails != 1 {
		t.Fatalf("final state %+v", st.Units)
	}
}

func TestOutOfRetriesSkipsDependents(t *testing.T) {
	s := mustParse(t, diamond) // retries = 1: two failures and the unit is out
	log := []Event{ev(EvStarted, "fetch", 1), ev(EvFailed, "fetch", 1), ev(EvStarted, "fetch", 2), ev(EvFailed, "fetch", 2)}
	st := Replay(s, log)
	if st.Units["fetch"].State != Failed {
		t.Fatalf("fetch = %+v, want failed", st.Units["fetch"])
	}
	skip, start := Next(s, st, 10)
	if !slices.Equal(skip, []string{"fit", "flaky"}) || len(start) != 0 {
		t.Fatalf("skip %v start %v; want fit and flaky skipped", skip, ids(start))
	}
	for _, u := range skip {
		log = append(log, Event{Ev: EvSkipped, Unit: u})
	}
	skip, _ = Next(s, Replay(s, log), 10)
	if !slices.Equal(skip, []string{"synth"}) {
		t.Fatalf("then skip %v, want synth", skip)
	}
}

func TestOnFailSkipRunsDependentsAnyway(t *testing.T) {
	s := mustParse(t, strings.Replace(diamond, `retries = "1"`, `retries = "0"`+"\n"+`on_fail = "skip"`, 1))
	st := Replay(s, []Event{ev(EvStarted, "fetch", 1), ev(EvFailed, "fetch", 1)})
	skip, start := Next(s, st, 10)
	if len(skip) != 0 || !slices.Equal(ids(start), []string{"fit", "flaky"}) {
		t.Fatalf("skip %v start %v", skip, ids(start))
	}
}

func TestNextRespectsFreeSlotsAndStop(t *testing.T) {
	s := mustParse(t, diamond)
	st := Replay(s, []Event{ev(EvStarted, "fetch", 1), ev(EvDone, "fetch", 1)})
	if _, start := Next(s, st, 1); len(start) != 1 {
		t.Errorf("1 free slot: started %d", len(start))
	}
	st.Stopped = true
	if _, start := Next(s, st, 10); len(start) != 0 {
		t.Errorf("stopped: started %v", ids(start))
	}
}

func TestObserve(t *testing.T) {
	s := mustParse(t, diamond)
	st := Replay(s, []Event{ev(EvStarted, "fetch", 1)})
	agent := AgentName("c", "fetch", 1)
	code := 2
	for _, tc := range []struct {
		status             pool.Status
		want               string
		answered, noAnswer bool // what the done event says its pod saw
	}{
		{status: pool.Status{Name: agent, State: pool.Working}},
		{status: pool.Status{Name: agent, State: pool.Done}, want: EvDone},
		{status: pool.Status{Name: agent, State: pool.Done, Answered: true}, want: EvDone, answered: true},
		{status: pool.Status{Name: agent, State: pool.Done, NoAnswer: true}, want: EvDone, noAnswer: true},
		{status: pool.Status{Name: agent, State: pool.Failed, Exit: &code}, want: EvFailed},
		{status: pool.Status{Name: agent, State: pool.Lost}, want: EvFailed},
	} {
		evs := Observe(st, map[string]pool.Status{agent: tc.status}, func(string) bool { return true }, nil, time.Now())
		var got Event
		if len(evs) == 1 {
			got = evs[0]
		}
		if got.Ev != tc.want || got.Answered != tc.answered || got.NoAnswer != tc.noAnswer {
			t.Errorf("%s: observed %q (answered %v, no answer %v), want %q (%v, %v)",
				tc.status.State, got.Ev, got.Answered, got.NoAnswer, tc.want, tc.answered, tc.noAnswer)
		}
	}
}

func TestLogSkipsATornLine(t *testing.T) {
	l := Log{Path: filepath.Join(t.TempDir(), "state.jsonl")}
	if evs, err := l.Read(); err != nil || evs != nil {
		t.Fatalf("missing log: %v, %v", evs, err)
	}
	if err := l.Append(ev(EvStarted, "a", 1), ev(EvDone, "a", 1)); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(l.Path, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(`{"ev":"don`)
	f.Close()
	evs, err := l.Read()
	if err != nil || len(evs) != 2 {
		t.Fatalf("Read = %d events, %v; want 2", len(evs), err)
	}
}

func TestGroupsExpandAndNeedGroups(t *testing.T) {
	s := mustParse(t, `
[campaign]
pool = "p"
unit_budget_usd = "0.5"
budget_usd = "3"
model = "haiku"
[unit.fit]
count = "12"
goal = "fit model {i}"
[unit.synth]
goal = "compare"
needs = ["fit"]
`)
	if len(s.Units) != 13 || s.Units[0].ID != "fit-001" || s.Units[11].ID != "fit-012" || s.Units[12].ID != "synth" {
		t.Fatalf("units = %v", ids(s.Units))
	}
	if s.Units[4].Goal != "fit model 005" || s.Units[4].Budget != 0.5 || s.Model != "haiku" || s.Budget != 3 {
		t.Errorf("unit 5 = %+v, spec budget %v model %q", s.Units[4], s.Budget, s.Model)
	}
	if len(s.Units[12].Needs) != 12 {
		t.Errorf("synth needs %d units, want all 12 of fit", len(s.Units[12].Needs))
	}
	if _, err := Parse("[campaign]\npool = \"p\"\n[unit.a]\ncmd = \"x\"\ncount = \"0\"\n"); err == nil {
		t.Error("count 0: want an error")
	}
}

func TestAffordableCountsRunningAtTheirCap(t *testing.T) {
	s := mustParse(t, "[campaign]\npool = \"p\"\nbudget_usd = \"1\"\nunit_budget_usd = \"0.3\"\n[unit.u]\ncount = \"5\"\ngoal = \"g\"\n")
	st := Replay(s, []Event{ev(EvStarted, "u-001", 1)}) // one running: $0.30 reserved
	_, start := Next(s, st, 10)
	if n := Affordable(s, st, start); n != 2 {
		t.Fatalf("affordable = %d, want 2 ($1 - $0.30 running = $0.70 → two at $0.30)", n)
	}
	st.Apply(Event{Ev: EvDone, Unit: "u-001", SpendUSD: 0.9})
	_, start = Next(s, st, 10)
	if n := Affordable(s, st, start); n != 0 {
		t.Fatalf("after $0.90 spent: affordable = %d, want 0", n)
	}
	if n := Affordable(Spec{}, st, start); n != len(start) {
		t.Errorf("no budget: affordable %d of %d", n, len(start))
	}
}

func TestPodsWanted(t *testing.T) {
	for _, tc := range []struct{ ready, free, slots, pods, maxPods, want int }{
		{10, 0, 4, 0, 99, 3},
		{10, 10, 4, 3, 99, 0},
		{1000, 0, 8, 90, 99, 9},
		{5, 2, 0, 0, 9, 0},
	} {
		if got := PodsWanted(tc.ready, tc.free, tc.slots, tc.pods, tc.maxPods); got != tc.want {
			t.Errorf("PodsWanted%+v = %d", tc, got)
		}
	}
}

func TestObserveLostBoxAndLostAssignment(t *testing.T) {
	s := mustParse(t, diamond)
	t0 := time.Now()
	st := Replay(s, []Event{{At: t0, Ev: EvStarted, Unit: "fetch", Attempt: 1, Agent: "c-fetch-1", Box: "w1"}})
	if evs := Observe(st, nil, func(string) bool { return false }, nil, t0); len(evs) != 1 || evs[0].Ev != EvFailed {
		t.Errorf("dead box: %+v, want one failed", evs)
	}
	if evs := Observe(st, nil, func(string) bool { return true }, nil, t0.Add(time.Second)); len(evs) != 0 {
		t.Errorf("live box, just assigned: %+v, want none", evs)
	}
	// The pool marks an agent lost when its pod's sandbox has ended; with
	// no line on its screen yet the note still says what was lost.
	lost := map[string]pool.Status{"c-fetch-1": {Name: "c-fetch-1", State: pool.Lost}}
	if evs := Observe(st, lost, func(string) bool { return true }, nil, t0); len(evs) != 1 || evs[0].Note != "lost: its worker pod w1 is gone" {
		t.Errorf("lost with no line: %+v, want the pod named", evs)
	}
	// Its last line is kept when it says something; a progress bar, a
	// redraw or the between-turns marker says nothing of why, so the note
	// names the pod. The tool call and the progress bar are what two lost
	// units recorded; the other lines are constructed.
	gone := "lost: its worker pod w1 is gone"
	for _, tc := range []struct{ name, line, want string }{
		{"a step", "step 3 of 9", "lost: step 3 of 9"},
		{"a tool call", `→ Bash {"command":"cd ~/work/c-fetch-1; timeout 590 bash -c 'until [ $(cat a.log b.log | grep -c CFG) -ge 2 ]; do sleep 20; done'…`, `lost: → Bash {"command":"cd ~/work/c-fetch-1; timeout 590 bash -c 'until [ $(cat a.log b.log | grep -c CFG) -ge 2 ]; do sleep 20; done'…`},
		{"an error", "torch.OutOfMemoryError: CUDA out of memory.", "lost: torch.OutOfMemoryError: CUDA out of memory."},
		{"a progress bar", "Processed prompts:  67%|██████▋   | 160/240 [19:48<08:47,  6.59s/it, est. speed input: 20.39 toks/s, output: 1999.17 toks/s]", gone},
		{"between turns", pod.BetweenTurns, gone},
		{"a redraw", "Fetching 9 files:   0%|          | 0/9 [00:00<?, ?it/s]\rFetching 9 files:  11%|█         | 1/9 [00:00<00:01,  6.64it/s]", gone},
		{"a log line, all there is", "(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1746] [shutdown] EngineCore: exiting busy loop", "lost: (EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1746] [shutdown] EngineCore: exiting busy loop"},
	} {
		lost["c-fetch-1"] = pool.Status{Name: "c-fetch-1", State: pool.Lost, Line: tc.line}
		if evs := Observe(st, lost, func(string) bool { return true }, nil, t0); len(evs) != 1 || evs[0].Note != tc.want {
			t.Errorf("lost under %s: %+v, want note %q", tc.name, evs, tc.want)
		}
	}
	// A failed agent's line is the pod's own pick of its error: kept as it is.
	failed := map[string]pool.Status{"c-fetch-1": {Name: "c-fetch-1", State: pool.Failed, Line: "exit status 143"}}
	if evs := Observe(st, failed, func(string) bool { return true }, nil, t0); len(evs) != 1 || evs[0].Note != "failed: exit status 143" {
		t.Errorf("failed: %+v, want its line kept", evs)
	}
	if evs := Observe(st, nil, func(string) bool { return true }, nil, t0.Add(AssignGrace+time.Second)); len(evs) != 1 || evs[0].Ev != EvFailed {
		t.Errorf("never showed up: %+v, want one failed", evs)
	}
}

func TestSummarize(t *testing.T) {
	s := mustParse(t, diamond)
	st := Replay(s, []Event{ev(EvStarted, "fetch", 1), ev(EvFailed, "fetch", 1), ev(EvStarted, "fetch", 2), {Ev: EvDone, Unit: "fetch", SpendUSD: 0.25}})
	sum := Summarize(s, st)
	if sum.Done != 1 || sum.Recovered != 1 || sum.Pending != 3 || sum.SpentUSD != 0.25 || sum.State != "running" {
		t.Errorf("Summarize = %+v", sum)
	}
}

func TestModelDefaultsToOpus(t *testing.T) {
	cases := []struct{ name, file, want string }{
		{"no model", "[campaign]\npool = \"p\"\n[unit.a]\ngoal = \"x\"\n", DefaultClaudeModel},
		{"named model", "[campaign]\npool = \"p\"\nmodel = \"sonnet\"\n[unit.a]\ngoal = \"x\"\n", "sonnet"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := mustParse(t, tc.file)
			r := &Runner{ID: "c", Spec: s}
			argv := strings.Join(r.UnitAgent(s.Units[0], 1, "w001", nil).Argv, " ")
			if !strings.Contains(argv, "--model "+tc.want) {
				t.Fatalf("want --model %s in %q", tc.want, argv)
			}
		})
	}
}
