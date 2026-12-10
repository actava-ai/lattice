package pod

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// nvidia-smi's output, as a GPU box prints it, read by pid: two agents on
// two GPUs, a process of neither, and a field it cannot fill.
func TestGPUUseByPid(t *testing.T) {
	apps := parseGPUApps("21, GPU-aaa, 30210\n40, GPU-bbb, 1200\n77, GPU-bbb, [N/A]\nnot a row\n")
	cards := parseGPUs("GPU-aaa, 92, 30500\nGPU-bbb, 3, 1300\n")
	if len(apps) != 3 || apps[2].mib != 0 || cards["GPU-aaa"] != (gpuCard{pct: 92, mib: 30500}) {
		t.Fatalf("parsed %+v %+v", apps, cards)
	}
	for _, c := range []struct {
		name   string
		member map[int]string
		trees  []string
		want   map[string]Tree
	}{
		{"by pid", map[int]string{21: "u1", 40: "u2"}, []string{"u1", "u2"},
			map[string]Tree{"u1": {GPUPct: 92, GPUMiB: 30210}, "u2": {GPUPct: 3, GPUMiB: 1200}}},
		{"no pid of ours, one agent: the box's GPUs are its", map[int]string{5: "u1"}, []string{"u1"},
			map[string]Tree{"u1": {GPUPct: 92, GPUMiB: 31800}}},
		{"no pid of ours, two agents: no one's", map[int]string{5: "u1", 6: "u2"}, []string{"u1", "u2"},
			map[string]Tree{"u1": {}, "u2": {}}},
	} {
		out := map[string]Tree{}
		for _, n := range c.trees {
			out[n] = Tree{}
		}
		gpuUse(c.member, gpuReading{apps: apps, gpus: cards}, out)
		for n, want := range c.want {
			if out[n] != want {
				t.Errorf("%s: %s = %+v, want %+v", c.name, n, out[n], want)
			}
		}
	}
}

// Between turns, a unit whose work is busy is in the background; one
// with nothing running for StallAfter is stalled; before that, or in a
// turn, or not watched, it is in its turn.
func TestTurn(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	between := func(f func(*pool.Status)) pool.Status {
		st := pool.Status{State: pool.Idle, Line: BetweenTurns, Watched: true, Since: at, Updated: at.Add(time.Minute)}
		f(&st)
		return st
	}
	for _, c := range []struct {
		name string
		st   pool.Status
		want string
	}{
		{"training", between(func(s *pool.Status) { s.Kids, s.CPUPct = 1, 340 }), Background},
		{"on the GPU", between(func(s *pool.Status) { s.Kids, s.CPUPct, s.GPUPct = 1, 2, 90 }), Background},
		{"idle 1 min", between(func(*pool.Status) {}), InTurn},
		{"idle 6 min", between(func(s *pool.Status) { s.Updated = at.Add(6 * time.Minute) }), Stalled},
		{"a sleeping kid, 6 min", between(func(s *pool.Status) { s.Kids, s.Updated = 1, at.Add(6*time.Minute) }), Stalled},
		{"busy 2 min ago", between(func(s *pool.Status) { s.Kids, s.BusyAt, s.Updated = 1, at.Add(4*time.Minute), at.Add(6*time.Minute) }), InTurn},
		{"not watched (the Mac)", between(func(s *pool.Status) { s.Watched, s.Updated = false, at.Add(time.Hour) }), InTurn},
		{"in a turn", between(func(s *pool.Status) { s.Line, s.Updated = "● Reading the data", at.Add(time.Hour) }), InTurn},
	} {
		if got := Turn(c.st); got != c.want {
			t.Errorf("%s: Turn = %q, want %q", c.name, got, c.want)
		}
	}
}

// A status write follows when the work's processes come or go, or it
// turns busy; BusyAt follows any work at 1% or more.
func TestWatchedMarksBusy(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	var st pool.Status
	if !watched(&st, Tree{Watched: true, Kids: 1, CPUPct: 2}, at) || !st.BusyAt.Equal(at) {
		t.Errorf("a new kid at 2%%: no write, or BusyAt %v", st.BusyAt)
	}
	if watched(&st, Tree{Watched: true, Kids: 1, CPUPct: 3}, at.Add(time.Second)) {
		t.Error("the same kid, still quiet: a write")
	}
	if !watched(&st, Tree{Watched: true, Kids: 1, CPUPct: 300}, at.Add(2*time.Second)) {
		t.Error("the kid turned busy: no write")
	}
	if !watched(&st, Tree{Watched: true, Kids: 1}, at.Add(3*time.Second)) || !st.BusyAt.Equal(at.Add(2*time.Second)) {
		t.Errorf("the kid went quiet: no write, or BusyAt moved to %v", st.BusyAt)
	}
}

// A unit that leaves no Markdown of its own (the steer note is the
// user's) has no answer; one with summary.md has; an agent that is not a
// unit is never asked.
func TestNoAnswer(t *testing.T) {
	root := t.TempDir()
	p := &Pod{Root: root}
	unit := func(name string, files ...string) pool.Agent {
		dir := filepath.Join(root, relRoot(pool.UnitDir("c1", name)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return pool.Agent{Name: "c1-" + name + "-1", Campaign: "c1", Unit: name}
	}
	for _, c := range []struct {
		name           string
		a              pool.Agent
		answered, none bool
	}{
		{"summary", unit("u1", "summary.md", "scores.json"), true, false},
		{"another md", unit("u2", "result.md"), true, false},
		{"json and steer only", unit("u3", "scores.json", pool.SteerFile), false, true},
		{"no folder", pool.Agent{Name: "c1-u4-1", Campaign: "c1", Unit: "u4"}, false, true},
		{"not a unit", pool.Agent{Name: "a1"}, false, false},
	} {
		if answered, none := p.answer(c.a); answered != c.answered || none != c.none {
			t.Errorf("%s: answer = %v, %v; want %v, %v", c.name, answered, none, c.answered, c.none)
		}
	}
}

// What a unit's work is said as: its top process, how many when more than
// one, their CPU and the GPU, commas between them; a status that names no
// process starts with the count, never with a comma.
func TestDoing(t *testing.T) {
	for _, tc := range []struct {
		name string
		st   pool.Status
		want string
	}{
		{"one process on a GPU", pool.Status{Top: "python train.py", Kids: 1, CPUPct: 340, GPUPct: 92}, "python train.py, 340% CPU, GPU 92%"},
		{"three processes", pool.Status{Top: "python3 train.py", Kids: 3, CPUPct: 180}, "python3 train.py, 3 processes, 180% CPU"},
		{"no process name", pool.Status{Kids: 2, CPUPct: 180}, "2 processes, 180% CPU"},
		{"no process name, one process", pool.Status{Kids: 1, CPUPct: 12}, "12% CPU"},
	} {
		if got := Doing(tc.st); got != tc.want {
			t.Errorf("%s: Doing = %q, want %q", tc.name, got, tc.want)
		}
	}
}
