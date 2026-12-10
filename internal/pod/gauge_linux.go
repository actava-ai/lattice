//go:build linux

package pod

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/companion"
	"github.com/actava-ai/lattice/internal/pool"
)

// NvidiaSMISpec is the GPU's own tool, which a GPU sandbox's image has
// with its driver: the gauge reads what each agent runs on the
// GPU through it. A box without it reads no GPU.
var NvidiaSMISpec = companion.Register(companion.Spec{Name: "nvidia-smi", Feature: "the GPU each campaign unit uses, in a GPU sandbox", Hint: "comes with the NVIDIA driver"})

// gpuTimeout bounds one nvidia-smi reading: the pod reads every tick.
const gpuTimeout = 5 * time.Second

// The arguments of nvidia-smi's two readings, whose output parseGPUApps
// and parseGPUs read.
var (
	gpuAppsArgs  = []string{"--query-compute-apps=pid,gpu_uuid,used_memory", "--format=csv,noheader,nounits"}
	gpuCardsArgs = []string{"--query-gpu=uuid,utilization.gpu,memory.used", "--format=csv,noheader,nounits"}
)

// NewGauge reads a Linux box: a sandbox under gVisor sees the host's
// memory in /proc/meminfo and cgroup (measured 2026-11-30: 345 GB in a
// 16 GiB sandbox), so its limit is the size it was given, limitMiB, and
// its use is its processes added up. With no limit given, /proc/meminfo
// is the truth (a plain Linux machine). Either way it watches what runs
// under each agent, and its GPU when nvidia-smi is there.
func NewGauge(limitMiB int) Gauge {
	g := Gauge{Mem: meminfo, Procs: linuxProcs, Watch: true, GPU: nvidiaSMI(),
		Cmdline: func(pid int) string { return readCmdline("/proc", pid) }}
	if limitMiB > 0 {
		g.Mem = func(context.Context) (pool.Mem, error) { return pool.Mem{LimitMiB: limitMiB}, nil }
		g.SumProcs = true
	}
	return g
}

func meminfo(context.Context) (pool.Mem, error) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return pool.Mem{}, fmt.Errorf("gauge: %w", err)
	}
	defer f.Close()
	kb := map[string]int{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		n, _ := strconv.Atoi(strings.Fields(v + " 0")[0])
		kb[k] = n
	}
	return pool.Mem{LimitMiB: kb["MemTotal"] / 1024, UsedMiB: (kb["MemTotal"] - kb["MemAvailable"]) / 1024}, nil
}

// linuxProcs reads every process's parent, resident memory, name and CPU
// time from /proc.
func linuxProcs(context.Context) (map[int]procInfo, error) { return readProcs("/proc") }

// nvidiaSMI reads the box's GPUs, or is nil on a box without nvidia-smi:
// a CPU sandbox looks for it once, not every tick.
func nvidiaSMI() func(context.Context) (gpuReading, error) {
	t, err := companion.Find(NvidiaSMISpec)
	if err != nil {
		return nil
	}
	return func(ctx context.Context) (gpuReading, error) {
		apps, err := t.Run(ctx, companion.Opts{Timeout: gpuTimeout}, gpuAppsArgs...)
		if err != nil {
			return gpuReading{}, fmt.Errorf("gauge: %w", err)
		}
		cards, err := t.Run(ctx, companion.Opts{Timeout: gpuTimeout}, gpuCardsArgs...)
		if err != nil {
			return gpuReading{}, fmt.Errorf("gauge: %w", err)
		}
		return gpuReading{apps: parseGPUApps(string(apps)), gpus: parseGPUs(string(cards))}, nil
	}
}
