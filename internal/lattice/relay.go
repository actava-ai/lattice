package lattice

import (
	"slices"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/tmux"
)

// Reports for a main admiral that is not there. A user who works
// only in `lattice grid` has no main admiral pane, yet campaigns started
// without an owner, the network notices and the guard report to main: those
// reports waited in mail/admiral for good, and a wake for them was retried
// every second. While main has no pane they go to every live grid's console
// admiral instead, whose Claude is woken for them as for its own campaigns'
// (gridwake.go) and reads them with lattice_reports.

// relayMain hands the main admiral's unread reports to the live external
// admirals when main has no pane. It reports whether main has no pane, so
// the caller has nothing to type a wake into: with no live admiral either,
// the reports wait, and that is logged once until it changes.
func (f *Lattice) relayMain(snap *tmux.Snapshot) bool {
	unread := len(f.Mail().Peek(mail.Admiral))
	if unread == 0 {
		return false
	}
	mainUp, live := f.relayTargets(snap)
	if mainUp {
		f.mainWaits.Store(false)
		return false
	}
	log := logx.For("mail")
	if len(live) == 0 {
		if !f.mainWaits.Swap(true) {
			log.Info("reports for the main admiral wait: it has no pane and no grid is up", "unread", unread)
		}
		return true
	}
	f.mainWaits.Store(false)
	boxes := make([]string, len(live))
	for i, n := range live {
		boxes[i] = mail.BoxOf(n)
	}
	moved, err := f.Mail().MoveReportsTo(mail.Admiral, boxes, nil)
	if err != nil {
		log.Error("main admiral's reports not handed to the grids", "to", live, "err", err)
		return true
	}
	// Their wake entries go with them: the queue keeps unread reports only.
	_ = f.requeueWake(mail.Admiral, f.takeWake(mail.Admiral)) // it logs a loss itself
	f.writeTries(mail.Admiral, nil)
	if len(moved) > 0 {
		log.Info("main admiral has no pane: its reports went to the live grids", "copies", len(moved), "to", live)
		f.wakeMoved(moved)
	}
	return true
}

// relayTargets reads, from one pane list, whether main has an admiral pane
// and which external admirals are live: registered, with their grid's tmux
// session up, sorted. A tmux read that fails counts as main being up, so
// nothing moves on a hiccup; tmux saying no server is running (every grid
// closed) is an answer, not a hiccup: no pane, so no main and no grid.
func (f *Lattice) relayTargets(snap *tmux.Snapshot) (mainUp bool, live []string) {
	var panes []tmux.PaneInfo
	if snap != nil {
		panes = snap.Panes
	} else {
		var err error
		if panes, err = f.T.ListPanes(""); err != nil && !tmux.NoServer(err) {
			return true, nil
		}
	}
	if f.SupPane != nil {
		mainUp = f.SupPane().Pane != ""
	}
	var grids []string
	for _, p := range panes {
		if p.Session == Session && p.Role == "sup" && (p.Admiral == "" || p.Admiral == board.Main) {
			mainUp = true
		}
		if n, ok := supervisor.GridAdmiralOf(p.Session); ok && !slices.Contains(grids, n) {
			grids = append(grids, n)
		}
	}
	for _, n := range grids {
		if supervisor.IsExternal(f.Home, n) {
			live = append(live, n)
		}
	}
	slices.Sort(live)
	return mainUp, live
}
