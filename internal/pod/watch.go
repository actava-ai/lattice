package pod

// What runs under an agent. A headless Claude that ended a turn
// stays up while background work it started runs; the screen cannot tell
// that work from work that died, so the gauge reads the agent's tree: its
// work's CPU over the last tick, how many processes it runs, the busiest
// one's command line, and the GPU its tree uses.

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"time"
)

// clockHz is the kernel's clock ticks a second (USER_HZ), in which
// /proc/<pid>/stat counts CPU time: 100 on every Linux lattice runs on,
// gVisor's included.
const clockHz = 100

// The names of the processes that run an agent rather than its work: the
// agent's own CLI, and above it the shells, tee and `lattice pod meter`
// that start it. Below the CLI everything is the work it started.
var (
	agentCLIs = map[string]bool{"claude": true, "codex": true, "node": true}
	shells    = map[string]bool{"bash": true, "sh": true, "dash": true, "zsh": true}
	harness   = map[string]bool{"tee": true, "lattice": true}
)

// topMax is the most characters of the busiest process's command line.
const topMax = 60

// watch fills in what each agent's work uses, from this reading and the
// last one's CPU times.
func (g *Gauge) watch(ctx context.Context, procs map[int]procInfo, roots map[string]int, out map[string]Tree) {
	now := time.Now()
	if g.Clock != nil {
		now = g.Clock()
	}
	pct := cpuPct(g.last, procs, now.Sub(g.lastAt))
	g.last, g.lastAt = make(map[int]int64, len(procs)), now
	for pid, p := range procs {
		g.last[pid] = p.ticks
	}
	kids := children(procs)
	member := map[int]string{}
	for name, root := range roots {
		t, ok := out[name]
		if !ok {
			continue // its root is gone
		}
		for _, pid := range treePids(procs, kids, root) {
			member[pid] = name
		}
		t.Watched = true
		var cpu float64
		top, topPct := 0, -1.0
		for _, pid := range work(procs, kids, root) {
			cpu += pct[pid]
			if shells[procs[pid].comm] {
				continue
			}
			t.Kids++
			if pct[pid] > topPct || pct[pid] == topPct && procs[pid].rssKB > procs[top].rssKB {
				top, topPct = pid, pct[pid]
			}
		}
		t.CPUPct = int(math.Round(cpu))
		if t.Kids > 0 {
			t.Top = g.command(top, procs[top].comm)
		}
		out[name] = t
	}
	if g.GPU != nil {
		if r, err := g.GPU(ctx); err == nil {
			gpuUse(member, r, out)
		}
	}
}

// work is the processes of root's tree that are its work: everything
// below the agent's own CLI, and above it anything that is not a shell,
// tee or lattice (a shell unit's command has no CLI above it).
func work(procs map[int]procInfo, kids map[int][]int, root int) []int {
	type at struct {
		pid   int
		below bool // under the agent's CLI
	}
	var out []int
	stack, seen := []at{{root, false}}, map[int]bool{}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[p.pid] {
			continue
		}
		seen[p.pid] = true
		comm := procs[p.pid].comm
		cli := agentCLIs[comm]
		if p.below || !cli && !shells[comm] && !harness[comm] {
			out = append(out, p.pid)
		}
		for _, k := range kids[p.pid] {
			stack = append(stack, at{k, p.below || cli})
		}
	}
	return out
}

// cpuPct is each process's CPU over the interval since the last reading,
// in percent of one core: none without a last reading. A process the last
// reading did not see started since, so all its time is in the interval.
func cpuPct(last map[int]int64, procs map[int]procInfo, since time.Duration) map[int]float64 {
	if last == nil || since <= 0 {
		return nil
	}
	out := make(map[int]float64, len(procs))
	for pid, p := range procs {
		if d := p.ticks - last[pid]; d > 0 { // a pid reused by a newer process counts from 0
			out[pid] = float64(d) / clockHz / since.Seconds() * 100
		}
	}
	return out
}

// command is a process's command line as a cell shows it: its program's
// name without the path, then its arguments, cut to topMax; its name when
// the box cannot say more.
func (g *Gauge) command(pid int, comm string) string {
	line := ""
	if g.Cmdline != nil {
		line = g.Cmdline(pid)
	}
	f := strings.Fields(line)
	if len(f) == 0 {
		return comm
	}
	f[0] = filepath.Base(f[0])
	return clipTo(strings.Join(f, " "), topMax)
}

// clipTo cuts s to n runes, an ellipsis last when it cut.
func clipTo(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
