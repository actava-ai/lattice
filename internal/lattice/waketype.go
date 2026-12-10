package lattice

import (
	"os"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/supervisor"
)

func (f *Lattice) queueWake(box string, e wakeEntry) {
	if err := appendLine(f.wakePath(box), e.raw()); err != nil {
		logx.For("mail").Error("wake not queued", "box", box, "err", err)
	}
}

// externalBox reports whether box is the mailbox of an external admiral.
// One with no pane, such as Claude Desktop, is never woken: its
// reports wait for lattice_reports or lattice_wait. A grid's is woken in its
// Claude pane (gridwake.go).
func (f *Lattice) externalBox(box string) bool {
	return box != mail.Admiral && mail.IsAdmiralBox(box) && supervisor.IsExternal(f.Home, mail.AdmiralOf(box))
}

// typeWake is the last step of a delivery: it pastes line into pane and
// presses Enter under the guard, with the queue entries es already taken
// and claimed (prev is the claim they replaced). The typed line is on
// record while that runs, so a process that dies in between leaves a line
// resubmitTyped knows as lattice's own.
func (f *Lattice) typeWake(box, pane, line, prev string, es []wakeEntry) {
	f.recordTyped(box, line, prev, es)
	keepRecord := false
	defer func() {
		if !keepRecord {
			os.Remove(f.typedPath(box))
		}
	}()
	if err := f.typeText(pane, line); err != nil {
		f.undelivered(box, es, prev, "paste failed: "+err.Error())
		return
	}
	if !f.guardEnter(box, pane, line) {
		if why := f.boxView(box).Blocked; why != "" {
			// A grid's pane stopped taking keys between the paste and Enter
			// (the user scrolled into copy mode): the line is in Claude's
			// box and nothing can press Enter or take it back now. The
			// record stays, as after a process that died there, and
			// resubmitTyped submits or removes the line once keys reach
			// Claude again.
			keepRecord = true
			logx.For("mail").Warn("wake typed but not submitted; it is submitted once the pane takes keys again", "box", box, "why", why)
			return
		}
		f.undelivered(box, es, prev, "the input box did not hold exactly the wake line")
		return
	}
	f.writeTries(box, nil) // delivered: the counters go with the entries
}
