package pod

// The memory gauge: what a box has, what it uses, and what each
// agent's process tree holds, so the laptop admits work by memory instead
// of a fixed slot count, and learns how big an agent is. Where the box
// says each process's name and CPU time (Linux), it also says what runs
// under each agent: its work's CPU, processes and GPU (watch.go).

import (
	"context"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// procInfo is one process: its parent and resident memory in KiB, and,
// where the box says them, its name and the CPU time it has used.
type procInfo struct {
	ppid  int
	rssKB int
	comm  string // its executable's name ("python3"); "" where the box does not say
	ticks int64  // user and system CPU time, in clock ticks (clockHz a second)
}

// children is each process's children.
func children(procs map[int]procInfo) map[int][]int {
	kids := map[int][]int{}
	for pid, p := range procs {
		kids[p.ppid] = append(kids[p.ppid], pid)
	}
	return kids
}

// treePids is root's process tree: the root and every process below it,
// each once; nil when root is gone.
func treePids(procs map[int]procInfo, kids map[int][]int, root int) []int {
	if _, ok := procs[root]; !ok {
		return nil
	}
	var out []int
	stack, seen := []int{root}, map[int]bool{}
	for len(stack) > 0 {
		pid := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		out = append(out, pid)
		stack = append(stack, kids[pid]...)
	}
	return out
}

// treeKB is the resident memory of each root's process tree: the root and
// every process below it, each counted once.
func treeKB(procs map[int]procInfo, roots map[string]int) map[string]int {
	kids := children(procs)
	out := make(map[string]int, len(roots))
	for name, root := range roots {
		pids := treePids(procs, kids, root)
		if pids == nil {
			continue
		}
		total := 0
		for _, pid := range pids {
			total += procs[pid].rssKB
		}
		out[name] = total
	}
	return out
}

// Tree is what one agent's process tree uses: its memory and,
// where the gauge watches (Watched), what its work uses (the
// fields are pool.Status's).
type Tree struct {
	MiB     int
	Watched bool
	CPUPct  int
	Kids    int
	Top     string
	GPUPct  int
	GPUMiB  int
}

// Gauge reads a box's memory and its processes: the platform's own
// (NewGauge), or a test's.
type Gauge struct {
	Mem   func(ctx context.Context) (pool.Mem, error)
	Procs func(ctx context.Context) (map[int]procInfo, error)
	// SumProcs counts the box's used memory as every process's resident
	// memory added up: a sandbox, whose system figures are the host's.
	SumProcs bool
	// Watch says Procs gives each process's name and CPU time, so a
	// reading also says what runs under each agent.
	Watch bool
	// Cmdline is a process's command line, for the busiest one under an
	// agent; nil where the box cannot say, and its name stands in.
	Cmdline func(pid int) string
	// GPU reads the box's GPUs; nil on a box without nvidia-smi.
	GPU func(ctx context.Context) (gpuReading, error)
	// Clock is time.Now unless a test sets it.
	Clock func() time.Time

	last   map[int]int64 // each process's CPU ticks at the last reading
	lastAt time.Time
}

// Read is the box's memory now and each agent's tree, given each agent's
// root process.
func (g *Gauge) Read(ctx context.Context, roots map[string]int) (pool.Mem, map[string]Tree, error) {
	m, err := g.Mem(ctx)
	if err != nil {
		return pool.Mem{}, nil, err
	}
	procs, err := g.Procs(ctx)
	if err != nil {
		return m, nil, err
	}
	if g.SumProcs {
		total := 0
		for _, p := range procs {
			total += p.rssKB
		}
		m.UsedMiB = total / 1024
	}
	kb := treeKB(procs, roots)
	out := make(map[string]Tree, len(kb))
	for name, k := range kb {
		out[name] = Tree{MiB: (k + 1023) / 1024}
	}
	if g.Watch {
		g.watch(ctx, procs, roots, out)
	}
	return m, out, nil
}
