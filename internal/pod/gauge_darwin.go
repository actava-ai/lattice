//go:build darwin

package pod

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/companion"
	"github.com/actava-ai/lattice/internal/pool"
)

// The macOS tools the laptop's gauge reads: part of the system,
// declared as companions so doctor names them and a path can override them.
var (
	SysctlSpec = companion.Register(companion.Spec{Name: "sysctl", Feature: "the laptop's RAM and memory pressure, for running campaign units locally", Hint: "part of macOS"})
	VMStatSpec = companion.Register(companion.Spec{Name: "vm_stat", Feature: "the laptop's free memory, for running campaign units locally", Hint: "part of macOS"})
	PSSpec     = companion.Register(companion.Spec{Name: "ps", Feature: "each local unit's memory, for running campaign units locally", Hint: "part of macOS"})
)

// run runs a declared tool and returns its output.
func run(ctx context.Context, s companion.Spec, args ...string) ([]byte, error) {
	t, err := companion.Find(s)
	if err != nil {
		return nil, fmt.Errorf("gauge: %w", err)
	}
	out, err := t.Run(ctx, companion.Opts{Timeout: gaugeTimeout}, args...)
	if err != nil {
		return nil, fmt.Errorf("gauge: %w", err)
	}
	return out, nil
}

// gaugeTimeout bounds one reading: the pod reads every tick.
const gaugeTimeout = 5 * time.Second

// NewGauge reads the Mac: its RAM, what is available (free, inactive,
// speculative and purgeable pages), and the kernel's memory-pressure
// level, which says "short" before the page counts do (2026-11-30: level
// 2 with 12 GB "available" while swap was 31.5 of 32 GB). limitMiB, when
// set, caps the RAM counted.
func NewGauge(limitMiB int) Gauge {
	return Gauge{Mem: func(ctx context.Context) (pool.Mem, error) { return darwinMem(ctx, limitMiB) }, Procs: psProcs}
}

func sysctl(ctx context.Context, name string) (int, error) {
	out, err := run(ctx, SysctlSpec, "-n", name)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("gauge: sysctl %s: %w", name, err)
	}
	return n, nil
}

func darwinMem(ctx context.Context, limitMiB int) (pool.Mem, error) {
	total, err := sysctl(ctx, "hw.memsize")
	if err != nil {
		return pool.Mem{}, err
	}
	level, err := sysctl(ctx, "kern.memorystatus_vm_pressure_level")
	if err != nil {
		return pool.Mem{}, err
	}
	out, err := run(ctx, VMStatSpec)
	if err != nil {
		return pool.Mem{}, err
	}
	m := pool.Mem{LimitMiB: total >> 20, Pressure: level >= 2}
	m.UsedMiB = max(0, m.LimitMiB-availableBytes(string(out))>>20)
	if limitMiB > 0 && limitMiB < m.LimitMiB {
		m.UsedMiB = max(0, m.UsedMiB-(m.LimitMiB-limitMiB))
		m.LimitMiB = limitMiB
	}
	return m, nil
}

// availableBytes adds up the pages vm_stat counts as reclaimable.
func availableBytes(vmstat string) int {
	size := 4096
	n := 0
	for line := range strings.SplitSeq(vmstat, "\n") {
		if strings.Contains(line, "page size of ") {
			f := strings.Fields(line[strings.Index(line, "page size of ")+len("page size of "):])
			if len(f) > 0 {
				size, _ = strconv.Atoi(f[0])
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Pages free", "Pages inactive", "Pages speculative", "Pages purgeable":
			c, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(v), "."))
			n += c
		}
	}
	return n * size
}

// psProcs reads every process's parent and resident memory from ps.
func psProcs(ctx context.Context) (map[int]procInfo, error) {
	out, err := run(ctx, PSSpec, "-axo", "pid=,ppid=,rss=")
	if err != nil {
		return nil, err
	}
	res := map[int]procInfo{}
	for line := range strings.SplitSeq(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		rss, _ := strconv.Atoi(f[2])
		res[pid] = procInfo{ppid: ppid, rssKB: rss}
	}
	return res, nil
}
