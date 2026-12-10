package lattice

import "github.com/actava-ai/lattice/internal/logx"

// stalledWake logs that box's queued wake cannot be typed, once per state:
// the poll runs every second, so it says so again only after the wake has
// moved on (wakeMoving) or the message or its reason (why, "" for none) is
// another one, as when a busy Claude turns into one that has quit.
func (f *Lattice) stalledWake(box, msg, why string, args ...any) {
	f.wakeMu.Lock()
	defer f.wakeMu.Unlock()
	state := msg + "\x00" + why
	if f.wakeStalled[box] == state {
		return
	}
	if f.wakeStalled == nil {
		f.wakeStalled = map[string]string{}
	}
	f.wakeStalled[box] = state
	attrs := []any{"box", box}
	if why != "" {
		attrs = append(attrs, "why", why)
	}
	logx.For("mail").Warn(msg, append(attrs, args...)...)
}

// wakeMoving forgets box's logged stall: its wake is being typed, or there
// is nothing left to announce, so the next stall is a new one.
func (f *Lattice) wakeMoving(box string) {
	f.wakeMu.Lock()
	defer f.wakeMu.Unlock()
	delete(f.wakeStalled, box)
}

// whyNot names what keeps a wake from being typed into the pane of v.
func (f *Lattice) whyNot(v AdmiralView) string {
	switch {
	case v.Blocked != "":
		return v.Blocked
	case v.Pane == "":
		return "no pane"
	case !v.Idle:
		return "not idle"
	case !v.Box:
		return "no input box on screen"
	case v.Input != "":
		return "text in the input box"
	}
	return "a key was pressed just now"
}
