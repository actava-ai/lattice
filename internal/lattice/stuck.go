package lattice

import (
	"strings"

	"github.com/actava-ai/lattice/internal/acphost"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/prefs"
)

// The stuck rule's reporting half. The rule itself is in
// internal/status; Refresh claims the start of an episode on the board, which
// is what makes the admiral hear about it exactly once, and hands it here.

// stuckWakeLine caps the screen line quoted in a stuck wake line.
const stuckWakeLine = 80

type stuckNote struct {
	name, profile, pane, reason, line string
}

// reportStuck files one stuck episode in the admiral's mailbox, wakes the
// admiral and, only when the agent's profile asks for it, interrupts the
// pane. Nothing here pauses, parks or kills the agent.
func (f *Lattice) reportStuck(n stuckNote) {
	log := logx.For("lattice")
	log.Info("stuck", "agent", n.name, "reason", n.reason)
	text := "stuck: " + n.reason
	act := f.Prefs.For(n.profile).StuckAction
	if act == prefs.StuckInterrupt {
		text += "\ninterrupting: Escape sent to the pane (stuck_action = interrupt)"
	}
	if n.line != "" && !strings.Contains(n.reason, n.line) {
		text += "\n" + n.line
	}
	up := f.ReportBox(n.name)
	if m, err := f.Mail().ReportTo(n.name, up, "blocked", text); err != nil {
		log.Error("stuck report failed", "agent", n.name, "err", err)
	} else {
		f.wakeBox(up, m.ID, n.name, "blocked", StuckLine(n.name, n.reason, act))
	}
	if act == prefs.StuckInterrupt {
		f.interruptStuck(n)
	}
}

// NoReportLine is the wake line for an agent that went idle mid-task with
// no report.
func NoReportLine(name string) string {
	return "[lattice] " + name + " stopped mid-task without a report. lattice_peek it, then lattice_send it to go on, or ask it to report."
}

// reportNoReport tells the agent's owner, once per task, that its turn
// ended without a done, blocked or question report. The mail is
// lattice's, like a stuck note: the agent's own report on the board is untouched.
func (f *Lattice) reportNoReport(n stuckNote) {
	log := logx.For("lattice")
	log.Info("no report", "agent", n.name, "line", n.line)
	text := "no report: the agent went idle mid-task without a done, blocked or question report"
	if n.line != "" {
		text += "\n" + n.line
	}
	up := f.ReportBox(n.name)
	m, err := f.Mail().ReportTo(n.name, up, "blocked", text)
	if err != nil {
		log.Error("no-report note failed", "agent", n.name, "err", err)
		return
	}
	f.wakeBox(up, m.ID, n.name, "blocked", NoReportLine(n.name))
}

// interruptStuck sends one Escape to a stuck agent's pane, under the same
// guards as a report wake: the pane must still be alive and still
// be that agent's (a recycled %id would otherwise take the key), and the
// user must not be typing, so an Escape can't drop a half-written line.
func (f *Lattice) interruptStuck(n stuckNote) {
	log := logx.For("lattice")
	if n.pane == "" {
		return
	}
	panes, err := f.T.ListPanes("")
	if err != nil {
		log.Warn("stuck interrupt skipped", "agent", n.name, "err", err)
		return
	}
	ok := false
	for _, p := range panes {
		if p.ID == n.pane && p.Agent == n.name && !p.Dead {
			ok = true
			break
		}
	}
	if !ok {
		log.Warn("stuck interrupt skipped: pane is not the agent's any more", "agent", n.name, "pane", n.pane)
		return
	}
	if !f.quiet() {
		log.Info("stuck interrupt skipped: the user is typing", "agent", n.name)
		return
	}
	if f.isACP(n.name) {
		if _, err := f.acpCall(n.name, acphost.Request{Op: acphost.OpCancel}); err != nil {
			log.Warn("stuck interrupt failed", "agent", n.name, "err", err)
		}
		return
	}
	if err := f.pressKeys(n.pane, "Escape"); err != nil {
		log.Warn("stuck interrupt failed", "agent", n.name, "err", err)
	}
}

// StuckLine is the line typed into an idle admiral pane for a stuck episode.
func StuckLine(name, reason, act string) string {
	if r := []rune(reason); len(r) > stuckWakeLine {
		reason = string(r[:stuckWakeLine-1]) + "…"
	}
	tail := " Not paused; look with lattice_peek."
	if act == prefs.StuckInterrupt {
		tail = " Escape sent (stuck_action = interrupt)."
	}
	return "[lattice] " + name + " looks stuck: " + strings.TrimRight(reason, ".") + "." + tail + " Full text: call lattice_reports."
}
