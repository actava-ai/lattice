package pod

// Memory admission: whether an assigned agent fits the box, the
// gauge's reading of the box and its agents, and starting the queued ones.

import "context"

// fits says whether one more agent fits the box's memory: what the gauge
// last read, above the reserve, less what the running agents are still
// expected to grow into. An agent just launched holds little yet but will
// hold its full size (pack1, 2026-11-30: counting agents at what they held
// let 22 into a box sized for 14). An empty box always takes one, so work
// never stalls; with no expected size, memory does not decide.
func (p *Pod) fits() bool {
	running, growth := 0, 0
	for _, tr := range p.agents {
		if !tr.queued && !tr.st.Finished() {
			running++
			growth += max(0, p.Spec.AgentMiB-tr.st.MemMiB)
		}
	}
	if p.Spec.AgentMiB <= 0 || p.mem.LimitMiB <= 0 {
		return true // memory does not decide
	}
	if p.mem.Pressure {
		return false // the system says memory is short: not even one more
	}
	if running == 0 {
		return true
	}
	return p.mem.Free()-growth >= p.Spec.AgentMiB
}

// measure reads the gauge: the box's memory and each running agent's
// tree, now and at its peak. A peak that grows by 64 MiB or more is worth
// a status write; the rest rides on the next one.
func (p *Pod) measure(ctx context.Context, panes map[string]PaneState) {
	roots := map[string]int{}
	for _, tr := range p.agents {
		if pn, ok := panes[tr.spec.Name]; ok && !pn.Dead && pn.Pid > 0 && !tr.st.Finished() {
			roots[tr.spec.Name] = pn.Pid
		}
	}
	m, trees, err := p.Gauge.Read(ctx, roots)
	if err != nil {
		p.Log.Warn("read memory", "err", err)
		return
	}
	m.ReserveMiB = p.ReserveMiB
	p.mem = m
	for name, t := range trees {
		tr := p.byName[name]
		tr.st.MemMiB = t.MiB
		if t.MiB >= tr.st.PeakMiB+64 {
			p.dirty = true
		}
		tr.st.PeakMiB = max(tr.st.PeakMiB, t.MiB)
		p.dirty = watched(&tr.st, t, p.Now()) || p.dirty
	}
}

// startQueued launches agents waiting for memory, oldest first, while
// they fit.
func (p *Pod) startQueued(ctx context.Context) {
	for _, tr := range p.agents {
		if !tr.queued {
			continue
		}
		if !p.fits() {
			return
		}
		tr.st.Line = ""
		p.run(ctx, tr)
	}
}
