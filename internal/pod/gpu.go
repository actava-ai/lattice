package pod

// The GPU an agent's tree uses, from nvidia-smi on a GPU box:
// the processes on each GPU and their memory
// (--query-compute-apps), and each GPU's utilisation (--query-gpu), which
// nvidia-smi does not split by process.

import (
	"strconv"
	"strings"
)

// gpuReading is one reading of a box's GPUs.
type gpuReading struct {
	apps []gpuApp
	gpus map[string]gpuCard // by uuid
}

// gpuApp is a process on a GPU.
type gpuApp struct {
	pid int
	gpu string // the GPU's uuid
	mib int
}

// gpuCard is one GPU's use: utilisation in percent and memory in MiB.
type gpuCard struct {
	pct, mib int
}

// csvRows is nvidia-smi's csv: a row a line, its fields trimmed; a field
// nvidia-smi cannot fill reads "[N/A]" or "[Not Supported]".
func csvRows(text string, fields int) [][]string {
	var out [][]string
	for line := range strings.SplitSeq(text, "\n") {
		f := strings.Split(line, ",")
		if len(f) != fields {
			continue
		}
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		out = append(out, f)
	}
	return out
}

// num is a field as a number, 0 when nvidia-smi could not fill it.
func num(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// parseGPUApps reads --query-compute-apps=pid,gpu_uuid,used_memory.
func parseGPUApps(text string) []gpuApp {
	var out []gpuApp
	for _, f := range csvRows(text, 3) {
		if pid := num(f[0]); pid > 0 {
			out = append(out, gpuApp{pid: pid, gpu: f[1], mib: num(f[2])})
		}
	}
	return out
}

// parseGPUs reads --query-gpu=uuid,utilization.gpu,memory.used.
func parseGPUs(text string) map[string]gpuCard {
	out := map[string]gpuCard{}
	for _, f := range csvRows(text, 3) {
		out[f[0]] = gpuCard{pct: num(f[1]), mib: num(f[2])}
	}
	return out
}

// gpuUse gives each agent the GPU memory of its tree's processes and the
// utilisation of the busiest GPU they are on, by pid (member: which agent
// a pid runs under). A GPU shared by two agents counts for both. When no
// process maps to an agent (a sandbox whose nvidia-smi shows other pids,
// or none) and the box runs one agent, it is that agent's: a GPU worker
// pod runs one agent a GPU.
func gpuUse(member map[int]string, r gpuReading, out map[string]Tree) {
	mapped := false
	for _, a := range r.apps {
		name, ok := member[a.pid]
		if !ok {
			continue
		}
		t := out[name]
		t.GPUMiB += a.mib
		t.GPUPct = max(t.GPUPct, r.gpus[a.gpu].pct)
		out[name], mapped = t, true
	}
	if mapped || len(out) != 1 {
		return
	}
	for name, t := range out {
		for _, c := range r.gpus {
			t.GPUPct = max(t.GPUPct, c.pct)
			t.GPUMiB += c.mib
		}
		out[name] = t
	}
}
