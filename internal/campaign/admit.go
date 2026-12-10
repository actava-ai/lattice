package campaign

// Admission by memory: a box takes another agent when its
// slots and its memory both allow it. Memory is what the box's pod last
// reported, less what its running agents are still expected to grow into
// (an agent counts at its expected size until it holds more); an agent's
// expected size is what this campaign's finished agents peaked at (the
// 90th percentile of at least learnMin of them), else the pool's.

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
)

// learnMin is how many finished agents the campaign measures before their
// size replaces the pool's guess.
const learnMin = 5

// learn keeps the peak memory of this campaign's finished agents, and
// what each running one holds now.
func (r *Runner) learn(sts []pool.Status) {
	if r.peaks == nil {
		r.peaks = map[string]int{}
	}
	r.holds = make(map[string]int, len(sts))
	for _, s := range sts {
		if s.Campaign != r.ID {
			continue
		}
		if s.Finished() && s.PeakMiB > 0 {
			r.peaks[s.Name] = s.PeakMiB
		}
		r.holds[s.Name] = s.MemMiB
	}
}

// agentMiB is the memory an agent is expected to need now; zero when
// memory does not decide.
func (r *Runner) agentMiB() int {
	if len(r.peaks) < learnMin {
		return r.AgentMiB
	}
	ps := make([]int, 0, len(r.peaks))
	for _, p := range r.peaks {
		ps = append(ps, p)
	}
	slices.Sort(ps)
	return ps[min(len(ps)-1, len(ps)*9/10)]
}

// podCap is how many agents of est MiB a new worker pod holds: its slots,
// or fewer when its memory runs out first.
func (r *Runner) podCap(slots, est int) int {
	if r.PodMiB <= 0 || est <= 0 {
		return slots
	}
	return max(1, min(slots, (r.PodMiB-pool.DefaultReserveMiB)/est))
}

// capacity is the free room of each ready, live worker pod, by slots and
// by memory, and how much is coming in pods that have not written their
// file yet.
func (r *Runner) capacity() (map[string]int, int) {
	est, mem := r.agentMiB(), r.Pool.Mem()
	used, growth := map[string]int{}, map[string]int{}
	ready := r.Pool.Ready()
	for _, us := range r.st.Units {
		if us.State != Running {
			continue
		}
		used[us.Box]++
		growth[us.Box] += max(0, est-r.holds[us.Agent]) // zero held: just started, or not reported yet
	}
	free, pending := map[string]int{}, 0
	for box, slots := range r.Pool.Workers() {
		if !r.Pool.Live(box) || r.stale(box) {
			continue
		}
		if _, ok := ready[box]; !ok {
			pending += r.podCap(slots, est)
			continue
		}
		f := slots - used[box]
		if m, ok := mem[box]; ok && est > 0 && m.LimitMiB > 0 {
			byMem := (m.Free() - growth[box]) / est
			if used[box] == 0 && !m.Pressure {
				byMem = max(byMem, 1) // an empty box always takes one
			}
			f = min(f, byMem)
		}
		if f > 0 {
			free[box] = f
		}
	}
	return free, pending
}

// grow starts the worker pods the ready units need beyond the room there
// is and is coming, each sized for the agents memory lets it hold.
func (r *Runner) grow(ctx context.Context, start []Unit, free map[string]int, pending int) error {
	total, ready := pending, len(start)
	for box, f := range free {
		if box != LocalBox {
			total += f
		}
	}
	ready -= min(free[LocalBox], ready) // any unit may run there now
	workers := r.Pool.Workers()
	live := 0 // a pod whose sandbox ended holds no room: a replacement may start
	for box := range workers {
		if r.Pool.Live(box) {
			live++
		}
	}
	est := r.agentMiB()
	n := PodsWanted(ready, total, r.podCap(r.Slots, est), live, r.MaxPods)
	if n == 0 {
		return nil
	}
	for box := range workers { // continue the numbering after a resume
		if _, num, ok := strings.Cut(strings.TrimPrefix(box, r.ID), "-w"); ok {
			var k int
			if _, err := fmt.Sscan(num, &k); err == nil {
				r.podSeq = max(r.podSeq, k)
			}
		}
	}
	_, err := r.Pool.StartWorkers(ctx, r.podSeq+1, n, r.Slots, est)
	r.podSeq += n
	return err
}
