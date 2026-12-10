//go:build unix

package pod

import (
	"context"
	"fmt"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

// A worker pod starts an assigned agent only when the box's memory holds
// one more of the size the laptop expects; the rest wait, listed (so the
// laptop sees them), and start as memory frees. Agents launched since the
// last reading count against it.
func TestPodStartsAgentsAsMemoryAllows(t *testing.T) {
	used, each := 0, 0 // the box's use, and what each running agent holds, MiB
	procs := &Procs{Dir: t.TempDir()}
	g := Gauge{
		Mem: func(context.Context) (pool.Mem, error) { return pool.Mem{LimitMiB: 4096, UsedMiB: used}, nil },
		Procs: func(ctx context.Context) (map[int]procInfo, error) {
			ps, _ := procs.List(ctx)
			out := map[int]procInfo{}
			for _, pn := range ps {
				if !pn.Dead {
					out[pn.Pid] = procInfo{ppid: 1, rssKB: each * 1024}
				}
			}
			return out, nil
		},
	}
	p := &Pod{Spec: pool.Spec{Pool: "p", Sandbox: "box", Worker: true, Slots: 10, MemoryMiB: 4096, AgentMiB: 1100},
		Root: t.TempDir(), Local: t.TempDir(), Tmux: procs, Gauge: &g}
	p.defaults()
	ctx := t.Context()
	if err := procs.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, tr := range p.agents {
			procs.Kill(context.Background(), tr.spec.Name)
		}
	})
	p.measure(ctx, nil)
	for i := range 5 {
		p.start(ctx, pool.Agent{Name: fmt.Sprintf("a%d", i), Argv: []string{"sleep", "30"}, Dir: t.TempDir()})
	}
	if got := queued(p); got != 2 {
		t.Fatalf("%d of 5 waiting; 4,096 MiB less a 512 MiB reserve holds 3 of 1,100", got)
	}
	if tr := p.byName["a4"]; tr.st.State != pool.Starting || tr.st.Line != "waiting for memory in this box" {
		t.Errorf("a waiting agent shows %q %q", tr.st.State, tr.st.Line)
	}
	used, each = 600, 200 // just launched: they hold little yet, but will grow
	p.step(ctx)
	if got := queued(p); got != 2 {
		t.Errorf("three agents holding 200 MiB each still count at 1,100: %d waiting, want 2", got)
	}
	used, each = 3300, 1100 // they hold their size now
	procs.Kill(ctx, "a0")
	procs.Kill(ctx, "a1")
	waitFor(t, func() bool { ps, _ := procs.List(ctx); return len(ps) == 1 }) // a2 left; a3 and a4 never launched
	used = 1100                                                               // two of them ended
	p.step(ctx)                                                               // their sessions are missing: judged a step later (heal.go)
	p.step(ctx)
	if got := queued(p); got != 0 {
		t.Errorf("with one agent left and 2,484 MiB free, %d still waiting, want both started", got)
	}
}

func queued(p *Pod) int {
	n := 0
	for _, tr := range p.agents {
		if tr.queued {
			n++
		}
	}
	return n
}
