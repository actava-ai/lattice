package campaign

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/pool"
)

// fakePool runs assigned agents in memory: a cmd ending in "exit N" ends
// with that code on the next Index, a unit named in failOnce fails its
// first attempt, and a box can be killed.
type fakePool struct {
	mu       sync.Mutex
	workers  map[string]int
	dead     map[string]bool
	ready    map[string]time.Time
	running  map[string]pool.Agent // agent -> spec
	boxOf    map[string]string
	ended    map[string]pool.Status
	failOnce map[string]bool
	spend    float64 // what each finished agent reports
	starts   int
	maxBusy  map[string]int
	mem      map[string]pool.Mem // what each box's pod reports
	agentMiB []int               // what each StartWorkers was told an agent needs
	peak     int                 // each finished agent's peak memory
	hold     map[string]bool     // units that keep running until released
	refuse   map[string]string   // a unit's first attempt fails with this line
	// over N attempts running under one account at once, the rest fail
	// with refuseLine: refusals by load, not by unit (0: none)
	refuseOver int
	refuseLine string
	agents     []pool.Agent   // every agent assigned, in order
	syncs      [][]string     // the boxes of each Sync
	published  [][]byte       // the units file of each Publish
	pubRecords []bool         // whether each Publish was to carry records
	pubErr     error          // Publish fails with it
	order      []string       // "publish" and "assign:<unit>:<reload>" in call order
	pubAt      []int          // len(order) of each Publish: its place among the Assigns
	indexErr   error          // Index fails with it
	indexes    int            // reads of the pool
	hide       map[string]int // a held agent left out of this many more reads
	stops      []string       // "box/agent" of each StopAgent
	// stamp makes Index answer as poolctl's does (heal_test.go): from the
	// last read's list while that read is recent, which it is until elapse.
	stamp, recent bool
	last          []pool.Status
	quota         map[string]accounts.Reading // an agent's status carries its account's (quota_test.go)
}

func newFakePool() *fakePool {
	return &fakePool{workers: map[string]int{}, dead: map[string]bool{}, ready: map[string]time.Time{}, running: map[string]pool.Agent{},
		boxOf: map[string]string{}, ended: map[string]pool.Status{}, failOnce: map[string]bool{}, maxBusy: map[string]int{}}
}

// read is one look at the pool's agents as they are now.
func (p *fakePool) read() ([]pool.Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.indexes++
	if p.indexErr != nil {
		return nil, p.indexErr
	}
	for box := range p.workers { // a pod writes its file one round after it starts
		if _, ok := p.ready[box]; !ok && !p.dead[box] {
			p.ready[box] = time.Now()
		}
	}
	var out []pool.Status
	under := map[string]int{} // attempts let through, by account
	for _, name := range slices.Sorted(maps.Keys(p.running)) {
		a := p.running[name]
		if p.hold[a.Unit] {
			if p.hide[name] > 0 {
				p.hide[name]--
				continue
			}
			out = append(out, pool.Status{Name: name, Sandbox: p.boxOf[name], State: pool.Working, Unit: a.Unit, Campaign: a.Campaign, Quota: p.quotaOf(a)})
			continue
		}
		code, state, line := 0, pool.Done, ""
		if p.failOnce[a.Unit] && a.Attempt == 1 {
			code, state = 1, pool.Failed
		}
		if l, ok := p.refuse[a.Unit]; ok && a.Attempt == 1 {
			code, state, line = 1, pool.Failed, l
		}
		if acct := a.Env["LATTICE_ACCOUNT"]; p.refuseOver > 0 && acct != "" {
			if under[acct]++; under[acct] > p.refuseOver {
				code, state, line = 1, pool.Failed, p.refuseLine
			}
		}
		st := pool.Status{Name: name, Sandbox: p.boxOf[name], State: state, Exit: &code, SpendUSD: p.spend, Unit: a.Unit, Campaign: a.Campaign, PeakMiB: p.peak, Line: line, Quota: p.quotaOf(a)}
		if !p.dead[p.boxOf[name]] {
			p.ended[name] = st
		}
		delete(p.running, name)
	}
	for _, st := range p.ended {
		if !p.dead[st.Sandbox] {
			out = append(out, st)
		}
	}
	return out, nil
}

func (p *fakePool) Ready() map[string]time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.ready)
}

func (p *fakePool) Live(box string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.workers[box]
	return ok && !p.dead[box]
}

func (p *fakePool) Workers() map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.workers)
}

func (p *fakePool) Mem() map[string]pool.Mem {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.mem)
}

func (p *fakePool) StartWorkers(_ context.Context, first, n, slots, agentMiB int) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.agentMiB = append(p.agentMiB, agentMiB)
	var names []string
	for i := range n {
		name := fmt.Sprintf("c-w%03d", first+i)
		p.workers[name] = slots
		names = append(names, name)
	}
	return names, nil
}

func (p *fakePool) Assign(_ context.Context, box string, agents []pool.Agent, reload bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range agents {
		p.order = append(p.order, fmt.Sprintf("assign:%s:%v", a.Unit, reload))
	}
	for _, a := range agents {
		if a.Unit == "synth" && !reload {
			return fmt.Errorf("synth assigned to %s without a volume reload", box)
		}
	}
	if p.dead[box] {
		return fmt.Errorf("box %s is gone", box)
	}
	if len(agents) > p.workers[box] {
		return fmt.Errorf("box %s: %d agents for %d slots", box, len(agents), p.workers[box])
	}
	for _, a := range agents {
		p.running[a.Name], p.boxOf[a.Name] = a, box
		p.starts++
		p.agents = append(p.agents, a)
	}
	p.maxBusy[box] = max(p.maxBusy[box], len(agents))
	return nil
}

func (p *fakePool) RemoveBoxes(_ context.Context, boxes []string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, b := range boxes {
		delete(p.workers, b)
	}
	return len(boxes), nil
}

func (p *fakePool) RouteMail(context.Context) error { return nil }

func (p *fakePool) StopAgent(_ context.Context, box, agent string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stops = append(p.stops, box+"/"+agent)
	delete(p.running, agent)
	return nil
}

func (p *fakePool) Sync(_ context.Context, boxes []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.syncs = append(p.syncs, boxes)
	return nil
}

func (p *fakePool) Publish(_ context.Context, units []byte, records bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.published = append(p.published, units)
	p.pubAt = append(p.pubAt, len(p.order))
	p.order = append(p.order, "publish")
	p.pubRecords = append(p.pubRecords, records)
	return p.pubErr
}

func newRunner(t *testing.T, text string, fp *fakePool, slots, pods int) *Runner {
	t.Helper()
	r := &Runner{ID: "c", Spec: mustParse(t, text), Log: Log{Path: filepath.Join(t.TempDir(), "state.jsonl")}, Pool: fp, Slots: slots, MaxPods: pods, Out: &strings.Builder{}}
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	return r
}

func drive(t *testing.T, r *Runner, rounds int) {
	t.Helper()
	for range rounds {
		done, err := r.Step(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if done {
			return
		}
	}
	t.Fatalf("not finished after %d rounds: %+v", rounds, Counts(r.State()))
}

const wave = `
[campaign]
pool = "p"
retries = "2"
[unit.fit]
count = "50"
cmd = "true"
[unit.synth]
cmd = "true"
needs = ["fit"]
`

// 50 units and a synthesis through worker pods of 4 slots, at most 5 pods:
// never more than 20 at once, every slot respected, one unit recovered.
func TestRunnerWaveThroughSlots(t *testing.T) {
	fp := newFakePool()
	fp.failOnce["fit-007"] = true
	r := newRunner(t, wave, fp, 4, 5)
	drive(t, r, 100)
	sum := Summarize(r.Spec, r.State())
	if sum.Done != 51 || sum.Recovered != 1 || sum.State != "finished" {
		t.Fatalf("summary %+v", sum)
	}
	if err := r.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(fp.workers) != 0 {
		t.Errorf("Finish left %d worker pods", len(fp.workers))
	}
	if len(fp.maxBusy) > 5 {
		t.Errorf("used %d pods, cap 5", len(fp.maxBusy))
	}
	if fp.starts != 52 {
		t.Errorf("%d attempts started, want 52 (51 units, one retry)", fp.starts)
	}
}

// A worker pod that dies takes its running units with it; they are
// retried in other pods and the campaign still finishes.
func TestRunnerRecoversFromALostPod(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, wave, fp, 4, 5)
	for range 3 { // start pods, let them come up, assign
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	fp.mu.Lock()
	victim := ""
	for name, box := range fp.boxOf {
		if _, run := fp.running[name]; run {
			victim = box
			break
		}
	}
	fp.dead[victim] = true
	fp.mu.Unlock()
	if victim == "" {
		t.Fatal("nothing running to lose")
	}
	drive(t, r, 100)
	if err := r.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	sum := Summarize(r.Spec, r.State())
	if sum.Done != 51 || sum.Recovered == 0 {
		t.Fatalf("after losing %s: %+v, want all done and some recovered", victim, sum)
	}
}

// With a $1 budget and $0.30 per attempt, the runner starts three
// attempts, records a budget stop, and leaves the rest pending.
func TestRunnerStopsAtTheBudget(t *testing.T) {
	fp := newFakePool()
	fp.spend = 0.3
	r := newRunner(t, "[campaign]\npool = \"p\"\nbudget_usd = \"1\"\nunit_budget_usd = \"0.3\"\n[unit.u]\ncount = \"10\"\ngoal = \"g\"\n", fp, 10, 1)
	drive(t, r, 50)
	sum := Summarize(r.Spec, r.State())
	if sum.State != "budget" || sum.Done != 3 || sum.Pending != 7 || sum.SpentUSD > 1 {
		t.Fatalf("summary %+v, want 3 done, 7 pending, stopped at the budget", sum)
	}
}

func TestUnitAgent(t *testing.T) {
	r := newRunner(t, "[campaign]\npool = \"p\"\nmodel = \"haiku\"\nunit_budget_usd = \"0.25\"\n[unit.a]\ngoal = \"find X\"\n[unit.b]\ncmd = \"echo hi\"\nneeds = [\"a\"]\n", newFakePool(), 1, 1)
	a := r.UnitAgent(r.Spec.Units[0], 2, "c-w001", nil)
	if a.Name != "c-a-2" || a.Unit != "a" || a.Attempt != 2 {
		t.Errorf("agent %+v", a)
	}
	argv := strings.Join(a.Argv, " ")
	for _, want := range []string{"pipefail", "--model haiku", "--max-budget-usd 0.2500", "stream-json", "lattice pod meter", "bypassPermissions"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q lacks %q", argv, want)
		}
	}
	if !strings.Contains(a.Env["LATTICE_GOAL"], "lattice pod discover") || !strings.HasPrefix(a.Env["LATTICE_GOAL"], "find X") {
		t.Errorf("prompt %q", a.Env["LATTICE_GOAL"])
	}
	if b := r.UnitAgent(r.Spec.Units[1], 1, "c-w001", nil); strings.Join(b.Argv, " ") != "bash -lc echo hi" {
		t.Errorf("cmd unit argv %v", b.Argv)
	}
}

// A Codex unit runs `codex exec --json` through the meter with its model,
// ignoring the user's Codex config; its account's login reaches it through
// CodexShell.
func TestUnitAgentCodex(t *testing.T) {
	r := newRunner(t, "[campaign]\npool = \"p\"\ncodex_model = \"gpt-5.5\"\nunit_budget_usd = \"0.25\"\n[unit.a]\ngoal = \"find X\"\ntool = \"codex\"\n", newFakePool(), 1, 1)
	acct := accounts.Account{Name: "plus", Kind: accounts.ChatGPT}
	a := r.UnitAgent(r.Spec.Units[0], 1, "c-w001", &acct)
	argv := strings.Join(a.Argv, " ")
	for _, want := range []string{accounts.CodexShell, "pipefail", "codex exec --json", "--ignore-user-config", "--dangerously-bypass-approvals-and-sandbox", "-m 'gpt-5.5'", `"$LATTICE_GOAL" </dev/null | lattice pod meter`} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q lacks %q", argv, want)
		}
	}
	if strings.Contains(argv, "claude") || strings.Contains(argv, "max-budget") {
		t.Errorf("a Codex unit runs Claude's flags: %q", argv)
	}
	if a.Env["LATTICE_ACCOUNT_ENV"] != accounts.CodexAuthEnv || a.Env["LATTICE_ACCOUNT_VAR"] != "LATTICE_ACCT_PLUS" || !strings.HasPrefix(a.Env["LATTICE_GOAL"], "find X") {
		t.Errorf("env %v", a.Env)
	}
}

// `lattice campaign stop` appends EvStopped from another process: the
// running orchestrator sees it on its next step and starts nothing more,
// as the techstocks campaign did not (it retried a unit after the stop).
func TestRunnerHonoursAStopFromAnotherProcess(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, wave, fp, 4, 5)
	for range 3 {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	before := fp.starts
	other := Log{Path: r.Log.Path}
	if err := other.Append(Event{At: time.Now().UTC(), Ev: EvStopped}); err != nil {
		t.Fatal(err)
	}
	done, err := r.Step(t.Context())
	if err != nil || !done {
		t.Fatalf("step after the stop: done %v, %v; want done", done, err)
	}
	if fp.starts != before {
		t.Errorf("%d attempts started after the stop", fp.starts-before)
	}
	if got := Summarize(r.Spec, r.State()).State; got != "stopped" {
		t.Errorf("state %q, want stopped", got)
	}
}

// The sentences of the unit prompt before the findings board,
// for unit u of campaign c on volume /lattice: each must stay word for word.
const (
	oldIntro  = "You are unit u of campaign c. Write your findings, evidence and a short summary.md to /lattice/runs/c/units/u (also $LATTICE_UNIT_DIR) as you go: update summary.md after each major step, not only at the end. lattice also copies your working folder into its work/ every minute. Each time you update summary.md, read /lattice/runs/c/units/u/steer.md if it exists: it holds what the person running this campaign has told you since you started, and it comes before your brief."
	oldGather = " To read many units' files, run lattice pod gather '<glob>' (it reads 64 at a time and prints each with its path); reading them one by one is slow."
	oldNeeds  = " The units you build on have finished; they wrote theirs to: /lattice/runs/c/units/a."
	oldRead   = " You may read other units' folders under /lattice/runs/c/units to coordinate: each has its files, work/ and progress.log, at most about a minute old. Form your own view and keep your own approach first; read theirs to avoid repeating work or to check yours, not to adopt it. Write only your own folder."
	oldApart  = " Apart from those, do not read other units' folders; write only your own."
	oldIndep  = " Work independently: do not read other units' folders or "
	oldIndep2 = " while you work"
	oldIndep3 = " The campaign wants independent answers, and the units that combine them compare them. Write only your own folder."
	oldRecord = " Record each finding when you find it, not at the end, with: lattice pod discover --evidence <file> \"<one-line headline>\"; the campaign's report gathers them. Add --importance high only for one the person running this campaign must act on now: a blocker, or a result that should change the plan. That is rare: at most one per unit, and most units have none. A flaw in your brief (a stale figure, a wrong premise) is not high unless it stops your work: correct it in summary.md, where the units that combine results will see it."
)

// Every unit is told about the findings board and what its peers setting
// lets it see there and in other units' folders; every sentence it was told
// before stays, and an independent unit is no longer told not to read what
// the board shows it.
func TestPromptBoardByPeers(t *testing.T) {
	board := []string{"\n\nThe campaign's findings board", "with their ids (⚠ marks a blocker, ★ one flagged high): run lattice pod board before you begin and each time you update summary.md", "(--all adds the withdrawn ones, --history <id> traces one)",
		"If a blocker on it also stops your work, do not file it again.", "--kind blocker", "only if you cannot go on until the person running this campaign fixes it: that is the blocker meant above.",
		"lattice pod discover prints the new finding's id.", "lattice pod retract <id> \"why\"", "lattice pod discover --replaces <id>", "You can retract or replace only your own findings; a flaw in your brief is still corrected in summary.md, as above."}
	sees := map[string]string{ // the sentence only that peers value gets
		PeersIndependent: "It shows you every unit's blockers and your own findings.",
		PeersFinished:    "It shows you every unit's blockers, your own findings, and the findings of units that have finished, with their evidence.",
		PeersHeadlines:   "It shows you every unit's blockers, your own findings, and the headlines of the other units' findings, without their evidence.",
		PeersRead:        "It shows you every unit's findings.",
	}
	folders := map[string]string{ // what a unit without needs may read of its peers' folders
		PeersIndependent: "do not read other units' folders or their results while you work; lattice pod board shows you their blockers only.",
		PeersFinished:    " You may read the folders of units that have finished, under /lattice/runs/c/units, but not those of units still running; /lattice/runs/c/units.json marks each finished one \"Done\": true. Write only your own folder.",
		PeersHeadlines:   " Do not read other units' folders; write only your own.",
		PeersRead:        oldRead,
	}
	r := &Runner{ID: "c"}
	for _, peers := range []string{PeersIndependent, PeersFinished, PeersHeadlines, PeersRead} {
		for _, needs := range [][]string{nil, {"a"}} {
			t.Run(fmt.Sprintf("%s/needs=%d", peers, len(needs)), func(t *testing.T) {
				p := r.Prompt(Unit{ID: "u", Goal: "GOAL", Peers: peers, Needs: needs}, "/lattice")
				want := append([]string{"GOAL\n\n" + oldIntro, oldRecord, sees[peers]}, board...)
				var not []string
				for other, s := range sees {
					if other != peers {
						not = append(not, s)
					}
				}
				switch {
				case len(needs) > 0:
					want = append(want, oldNeeds+oldGather)
				case peers == PeersRead || peers == PeersFinished:
					want = append(want, oldGather)
				default:
					not = append(not, oldGather)
				}
				switch {
				case peers == PeersRead || peers == PeersFinished:
					want = append(want, folders[peers])
					not = append(not, oldApart)
				case len(needs) > 0:
					want = append(want, oldApart)
				default:
					want = append(want, folders[peers])
				}
				if peers == PeersIndependent && len(needs) == 0 {
					want = append(want, oldIndep, oldIndep2, oldIndep3)
				} else {
					not = append(not, "Work independently")
				}
				if peers != PeersRead {
					not = append(not, oldRead)
				}
				if peers == PeersIndependent && len(needs) > 0 { // R28: a unit that builds on others sees their findings
					want = append(want, sees[peers]+" The board also shows the findings of units that have finished, the units you build on among them, with their evidence, so you can tell which still stand; read only the evidence of the units you build on.")
				} else {
					not = append(not, "the units you build on among them")
				}
				not = append(not, "the campaign's findings while", "their findings while", "withdrawn ones with why", "must act on it now, as above")
				for _, w := range want {
					if !strings.Contains(p, w) {
						t.Errorf("prompt lacks %q:\n%s", w, p)
					}
				}
				for _, w := range not {
					if strings.Contains(p, w) {
						t.Errorf("prompt has %q:\n%s", w, p)
					}
				}
			})
		}
	}
}

// A dismiss made after the last sync still reaches the volume: Finish
// publishes the laptop's records once more.
func TestFinishPublishesTheLaptopsRecords(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, wave, fp, 4, 5)
	drive(t, r, 100)
	fp.mu.Lock()
	before := len(fp.pubRecords)
	fp.mu.Unlock()
	if err := r.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	fp.mu.Lock()
	defer fp.mu.Unlock()
	if len(fp.pubRecords) != before+1 || !fp.pubRecords[len(fp.pubRecords)-1] {
		t.Errorf("Finish published records = %v (had %d publishes), want one more with records", fp.pubRecords, before)
	}
}
