package campaign

import (
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

const many = `
[campaign]
pool = "p"
[unit.fit]
count = "30"
cmd = "true"
`

// Memory decides below the slot ceiling: a 4 GiB pod of 32 slots holds
// three agents of 1,100 MiB, so 30 units start ten pods, each told the
// agent size, and no pod ever runs more than its memory allows.
func TestMemoryDecidesHowManyAgentsAPodTakes(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, many, fp, 32, 20)
	r.PodMiB, r.AgentMiB = 4096, 1100
	fp.mem = map[string]pool.Mem{}
	for i := range 20 {
		fp.mem[boxName(i+1)] = pool.Mem{LimitMiB: 4096}
	}
	drive(t, r, 40)
	if len(fp.agentMiB) == 0 || fp.agentMiB[0] != 1100 {
		t.Errorf("StartWorkers told %v, want 1100 MiB an agent", fp.agentMiB)
	}
	if n := len(fp.maxBusyAll()); n != 10 {
		t.Errorf("%d pods started for 30 units of 3 a pod, want 10", n)
	}
	for box, busy := range fp.maxBusyAll() {
		if busy > 3 {
			t.Errorf("%s ran %d agents at once; 4 GiB holds 3", box, busy)
		}
	}
}

// A pod that reports its memory nearly full takes only what fits, and an
// empty one always takes one, so work never stalls.
func TestAPodReportingFullMemoryTakesLess(t *testing.T) {
	fp := newFakePool()
	r := newRunner(t, many, fp, 32, 1)
	r.PodMiB, r.AgentMiB = 16384, 1100
	fp.mem = map[string]pool.Mem{boxName(1): {LimitMiB: 16384, UsedMiB: 15000}}
	drive(t, r, 60)
	if busy := fp.maxBusyAll()[boxName(1)]; busy != 1 {
		t.Errorf("a pod with 384 MiB left above its reserve ran %d at once, want 1 (an empty box takes one)", busy)
	}
}

// After learnMin finished agents the campaign's own size replaces the
// pool's guess: small agents mean more of them a pod.
func TestTheCampaignLearnsItsAgentSize(t *testing.T) {
	fp := newFakePool()
	fp.peak = 300
	r := newRunner(t, many, fp, 32, 20)
	r.PodMiB, r.AgentMiB = 4096, 1100
	if got := r.agentMiB(); got != 1100 {
		t.Fatalf("before any agent: %d MiB, want the pool's 1100", got)
	}
	drive(t, r, 40)
	if got := r.agentMiB(); got != 300 {
		t.Errorf("after 30 agents peaking at 300 MiB: %d, want 300", got)
	}
	if got := r.podCap(32, r.agentMiB()); got != 11 {
		t.Errorf("a 4 GiB pod holds %d agents of 300 MiB, want 11", got)
	}
}

func boxName(i int) string { return fmt.Sprintf("c-w%03d", i) }

func (p *fakePool) maxBusyAll() map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.maxBusy)
}

// Once the fits are done and only the synthesis runs, the idle pods stop
// after IdleGrace: only the synthesis's pod stays up. While units are
// still pending, the pods they need are kept.
func TestIdleWorkerPodsStop(t *testing.T) {
	fp := newFakePool()
	fp.hold = map[string]bool{"synth": true}
	r := newRunner(t, wave, fp, 4, 5)
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r.Now = func() time.Time { return clock }
	for range 40 {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(10 * time.Second)
		if r.State().Units["synth"].State == Running {
			break
		}
	}
	if r.State().Units["synth"].State != Running {
		t.Fatal("the synthesis never started")
	}
	if n := len(fp.Workers()); n < 2 {
		t.Fatalf("%d pods up when the synthesis started; the test needs idle ones", n)
	}
	for range 5 {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(10 * time.Second)
	}
	box := r.State().Units["synth"].Box
	if w := fp.Workers(); len(w) != 1 || w[box] == 0 {
		t.Errorf("pods up with only the synthesis running: %v, want just %s", w, box)
	}
	if len(r.idleBoxes()) != 0 {
		t.Errorf("still timing idle boxes %v after stopping them", r.idleBoxes())
	}
}

// Attempts that fail on a rate limit halve how many may run; quiet rounds
// let one more run each, and well clear of the refusal the cap lifts.
// MaxRunning is a ceiling either way.
func TestRateLimitsHalveWhatRuns(t *testing.T) {
	r := &Runner{st: &State{Units: map[string]UnitState{}}}
	for i := range 20 {
		r.st.Units[fmt.Sprint(i)] = UnitState{State: Running}
	}
	r.throttle([]Event{{Ev: EvFailed, Note: "failed: 429"}, {Ev: EvFailed, Note: "failed: 429"}}, time.Now())
	if r.cap != 11 || r.room() != 0 {
		t.Errorf("after 2 refusals with 20 running: cap %d room %d, want 11 and 0", r.cap, r.room())
	}
	for range 5 {
		r.throttle(nil, time.Now())
	}
	if r.cap != 16 {
		t.Errorf("after 5 quiet rounds: cap %d, want 16", r.cap)
	}
	for range 40 {
		r.throttle(nil, time.Now())
	}
	if r.cap != 0 || r.room() != -1 {
		t.Errorf("long after: cap %d room %d, want no cap", r.cap, r.room())
	}
	r.MaxRunning = 25
	if got := r.room(); got != 5 {
		t.Errorf("with a ceiling of 25 and 20 running: room %d, want 5", got)
	}
}
