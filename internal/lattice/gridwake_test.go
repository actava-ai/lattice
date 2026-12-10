package lattice

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/tmux"
)

// A report to a grid's admiral is typed into the grid's Claude once, however
// often the watcher polls afterwards: a line of fixed words that names who
// reported which state and lattice_reports. A grid opened by a lattice from
// before the pane's record is woken by its screen alone, and a Claude in vim
// mode while its box is in insert.
func TestGridReportWakesItsClaude(t *testing.T) {
	for _, tc := range []struct {
		name, kind, record string
		vim                bool
	}{
		{"the pane says Claude is running", "claude", claudeUp, false},
		{"a grid from before the record", "claude", noRecord, false},
		{"vim mode on, the box in insert", "insert", claudeUp, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fastGuard(t)
			f := gridLattice(t)
			f.ClaudeVim = func(string) bool { return tc.vim }
			c := openConsole(t, f, "lattice-grid", tc.kind, tc.record)
			if err := f.ReportCampaign("grid", "c1", "done", "c1 finished"); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				f.DeliverWake()
			}
			const want = "[lattice] 1 report (campaign-c1: done): call lattice_reports"
			if got := c.taken(t); !slices.Equal(got, []string{want}) {
				t.Fatalf("the grid's Claude was handed %q, want one wake line %q", got, want)
			}
			// The report is still unread: the line is a wake, not a read.
			if got := reportTexts(f, "admiral.grid"); !slices.Equal(got, []string{"done: c1 finished"}) {
				t.Errorf("grid's unread reports = %q", got)
			}
		})
	}
}

// Nothing is pasted unless the pane's command says Claude is running, the
// pane shows an idle Claude with an empty box and the user's hands are off
// the keys. A wake that was queued waits, and the wait is logged once, not
// on every poll; with Claude gone before the report, none is queued at all.
func TestGridWakeWaitsForClaudesEmptyBox(t *testing.T) {
	setRecord := func(record string) func(*testing.T, *Lattice, gridConsole) {
		return func(t *testing.T, f *Lattice, c gridConsole) {
			t.Helper()
			if err := f.T.SetPaneOption(c.pane, supervisor.GridClaudeOption, record); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name, kind, record string
		hold               func(t *testing.T, f *Lattice, c gridConsole) // before the report
		quit               func(t *testing.T, f *Lattice, c gridConsole) // after it is queued, before it may be typed
		why                string                                        // in the one log line
		free               func(t *testing.T, f *Lattice, c gridConsole) // nil: it never becomes typable
		vim                bool                                          // Claude's settings turn vim mode on
	}{
		{name: "the pane is in copy mode", kind: "claude", record: claudeUp, why: blockedMode,
			hold: func(t *testing.T, f *Lattice, c gridConsole) {
				t.Helper()
				if _, err := f.T.Run("copy-mode", "-t", c.pane); err != nil {
					t.Fatal(err)
				}
				until(t, "copy mode", func() bool { return f.gridPane("grid").inMode })
			},
			free: func(t *testing.T, f *Lattice, c gridConsole) {
				t.Helper()
				if err := f.T.SendKeys(c.pane, "-X", "cancel"); err != nil {
					t.Fatal(err)
				}
				until(t, "copy mode to end", func() bool { return !f.gridPane("grid").inMode })
			}},
		{name: "Claude's vim mode in visual", kind: "visual", record: claudeUp, why: blockedVisual},
		{name: "Claude's vim mode in visual, the setting not found", kind: "visual", record: noRecord, why: blockedVisual},
		{name: "Claude's vim mode on and not in insert", kind: "claude", record: claudeUp, vim: true, why: blockedNormal,
			free: func(_ *testing.T, f *Lattice, _ gridConsole) { f.ClaudeVim = func(string) bool { return false } }},
		{name: "Claude quit after the report, its box still drawn above the shell prompt", kind: "stale", record: claudeUp,
			quit: setRecord(claudeGone), why: "Claude has quit to the shell"},
		{name: "Claude gone before the report, its box still drawn above the shell prompt", kind: "stale", record: claudeGone},
		{name: "Claude gone before the report, a shell prompt", kind: "dollar", record: claudeGone},
		{name: "Claude gone, then started again by hand in the shell", kind: "claude", record: claudeGone},
		{name: "a grid from before the record, a shell prompt", kind: "dollar", record: noRecord, why: "not idle"},
		{name: "a grid from before the record, a shell prompt that looks like Claude's", kind: "chevron", record: noRecord, why: "no input box on screen"},
		{name: "text in the input box", kind: "claude", record: claudeUp, why: "text in the input box",
			hold: func(t *testing.T, f *Lattice, c gridConsole) {
				t.Helper()
				if err := f.T.SendKeys(c.pane, "-l", "hello"); err != nil {
					t.Fatal(err)
				}
				until(t, "the typed text to show", func() bool { return f.gridView("grid").Input == "hello" })
			},
			free: func(t *testing.T, f *Lattice, c gridConsole) {
				t.Helper()
				if err := f.T.SendKeys(c.pane, backspaces(len("hello"))...); err != nil {
					t.Fatal(err)
				}
				until(t, "the box to empty", func() bool { v := f.gridView("grid"); return v.Box && v.Input == "" })
			}},
		{name: "a key pressed within Quiet", kind: "claude", record: claudeUp, why: "a key was pressed just now",
			hold: func(t *testing.T, f *Lattice, _ gridConsole) {
				t.Helper()
				q := Quiet
				Quiet = time.Hour
				t.Cleanup(func() { Quiet = q })
				attachClient(t, f, "lattice-grid")
			},
			free: func(*testing.T, *Lattice, gridConsole) { Quiet = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fastGuard(t)
			f := gridLattice(t)
			f.ClaudeVim = func(string) bool { return tc.vim }
			c := openConsole(t, f, "lattice-grid", tc.kind, tc.record)
			if tc.hold != nil {
				tc.hold(t, f, c)
			}
			log := captureLog(t)
			var typed int
			f.T.OnRun = func(args []string) {
				if args[0] == "paste-buffer" || args[0] == "send-keys" {
					typed++
				}
			}
			// The settle window keeps the report's own delivery from typing,
			// so what was queued and what is typed later are told apart.
			off := settleWake(t, 30*time.Second, time.Hour)
			if err := f.ReportCampaign("grid", "c1", "done", "c1 finished"); err != nil {
				t.Fatal(err)
			}
			if tc.quit != nil {
				tc.quit(t, f, c)
			}
			*off = 31 * time.Second
			for range 5 {
				f.DeliverWake()
			}
			if typed != 0 || len(c.taken(t)) != 0 {
				t.Fatalf("typed into the pane: %d tmux pastes or keys, pane was handed %q", typed, c.taken(t))
			}
			if got := reportTexts(f, "admiral.grid"); !slices.Equal(got, []string{"done: c1 finished"}) {
				t.Errorf("grid's unread reports = %q, want the one that waits", got)
			}
			if tc.record == claudeGone {
				if f.wakeQueued("admiral.grid") || log.count("wake waiting") != 0 {
					t.Errorf("a wake was queued for a pane whose Claude had gone:\n%s", log.b.String())
				}
				if n := log.count("report not announced"); n != 1 {
					t.Errorf("said %d times that the report is not announced, want once:\n%s", n, log.b.String())
				}
				return
			}
			if es := parseWake(mustRead(t, f.wakePath("admiral.grid")), f.Mail().Peek("admiral.grid")); len(es) != 1 {
				t.Errorf("the queue holds %d wakes, want the one that waits", len(es))
			}
			if n := log.count("wake waiting for an idle"); n != 1 || log.count(tc.why) != 1 {
				t.Errorf("logged the wait %d times over 5 polls, want once with %q:\n%s", n, tc.why, log.b.String())
			}
			if tc.free == nil {
				return
			}
			f.T.OnRun = nil
			tc.free(t, f, c)
			f.DeliverWake()
			if got := c.taken(t); len(got) != 1 {
				t.Errorf("once the pane could be typed into it was handed %q, want the one wake", got)
			}
		})
	}
}

// A grid started by a lattice from before the pane's record has only its
// screen to go by. A Claude killed there can leave its box drawn above the
// shell's prompt: the box reads empty, so the line is pasted, but it never
// shows in the box and Enter is never pressed. The shell runs nothing, and
// lattice stops after WakeMaxTries. A grid with the record pastes nothing
// here (TestGridWakeWaitsForClaudesEmptyBox).
func TestOlderGridNeverPressesEnterOutsideClaudesBox(t *testing.T) {
	fastGuard(t)
	f := gridLattice(t)
	c := openConsole(t, f, "lattice-grid", "stale", noRecord)
	var enters int
	f.T.OnRun = func(args []string) {
		if args[0] == "send-keys" && slices.Contains(args, "Enter") {
			enters++
		}
	}
	if err := f.ReportCampaign("grid", "c1", "done", "c1 finished"); err != nil {
		t.Fatal(err)
	}
	for range WakeMaxTries + 2 {
		f.DeliverWake()
	}
	if enters != 0 || len(c.taken(t)) != 0 {
		t.Fatalf("Enter pressed %d times, the shell was handed %q", enters, c.taken(t))
	}
}

// Two reports inside the settle window wake the grid's Claude once, with
// one line for both, on the watcher's tick after the window.
func TestGridWakeSettles(t *testing.T) {
	fastGuard(t)
	f := gridLattice(t)
	c := openConsole(t, f, "lattice-grid", "claude", claudeUp)
	off := settleWake(t, 30*time.Second, time.Hour)
	for _, id := range []string{"c1", "c2"} {
		if err := f.ReportCampaign("grid", id, "progress", "wave 1 ended"); err != nil {
			t.Fatal(err)
		}
	}
	f.DeliverWake()
	if got := c.taken(t); len(got) != 0 {
		t.Fatalf("typed inside the settle window: %q", got)
	}
	// The watcher's tick, not the process that filed them, types the line.
	*off = 31 * time.Second
	f.Housekeeping = true
	f.ShareSnapshot = func(*tmux.Snapshot) {}
	f.FreeMem = func() (uint64, error) { return 64 << 30, nil }
	for range 2 {
		if _, err := f.Refresh(); err != nil {
			t.Fatal(err)
		}
	}
	want := "[lattice] 2 reports (campaign-c1: progress; campaign-c2: progress): call lattice_reports"
	if got := c.taken(t); !slices.Equal(got, []string{want}) {
		t.Fatalf("the grid's Claude was handed %q, want %q", got, want)
	}
}

// An external admiral with no pane (Claude Desktop) is not woken: no wake
// is queued and tmux is not asked to type, whether or not a grid is up.
func TestPanelessAdmiralIsNotWoken(t *testing.T) {
	for _, tc := range []struct {
		name, admiral string
		grid          bool // a grid's Claude is up beside it
	}{
		{"desktop alone", "desktop", false},
		{"desktop beside a grid", "desktop", true},
		{"a grid whose session is not up", "grid-2", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fastGuard(t)
			f := gridLattice(t, "other")
			if _, err := supervisor.AddExternal(f.Home, "desktop", 10); err != nil {
				t.Fatal(err)
			}
			var c gridConsole
			if tc.grid {
				c = openConsole(t, f, "lattice-grid", "claude", claudeUp)
			}
			var typed int
			f.T.OnRun = func(args []string) {
				if args[0] == "paste-buffer" || args[0] == "send-keys" {
					typed++
				}
			}
			if err := f.ReportCampaign(tc.admiral, "c1", "done", "c1 finished"); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				f.DeliverWake()
			}
			box := mail.BoxOf(tc.admiral)
			if f.wakeQueued(box) {
				t.Errorf("a wake was queued for %s", box)
			}
			if typed != 0 || (tc.grid && len(c.taken(t)) != 0) {
				t.Errorf("typed for a pane-less admiral: %d tmux pastes or keys", typed)
			}
			if got := len(f.Mail().Peek(box)); got != 1 {
				t.Errorf("%s holds %d reports, want the one that waits", box, got)
			}
		})
	}
}

// Reports that waited for a main admiral with no pane go to both live
// grids, and each grid's Claude is woken for its copy once.
func TestMainReportsWakeEachGrid(t *testing.T) {
	fastGuard(t)
	f := gridLattice(t)
	f.SupPane = func() AdmiralView { return AdmiralView{} }
	c1 := openConsole(t, f, "lattice-grid", "claude", claudeUp)
	c2 := openConsole(t, f, "lattice-grid-2", "claude", claudeUp)
	if err := f.ReportCampaign("", "c1", "blocked", "c1 paused itself"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		f.DeliverWake()
	}
	for box, c := range map[string]gridConsole{"admiral.grid": c1, "admiral.grid-2": c2} {
		want := "[lattice] 1 report (campaign-c1: blocked): call lattice_reports"
		if got := c.taken(t); !slices.Equal(got, []string{want}) {
			t.Errorf("%s's Claude was handed %q, want one wake line %q", box, got, want)
		}
	}
	if got := len(f.Mail().Peek(mail.Admiral)); got != 0 {
		t.Errorf("main still holds %d reports", got)
	}
}

// A report filed while tmux does not answer is queued all the same, and
// typed once tmux answers: only "no such pane" means there is nothing to
// wake.
func TestGridReportQueuedWhenTmuxDoesNotAnswer(t *testing.T) {
	fastGuard(t)
	f := gridLattice(t)
	c := openConsole(t, f, "lattice-grid", "claude", claudeUp)
	// tmux.Client refuses to run while TMUX_TMPDIR names a directory that is gone.
	t.Setenv("TMUX_TMPDIR", filepath.Join(t.TempDir(), "gone"))
	if p := f.gridPane("grid"); !p.unknown || p.id != "" {
		t.Fatalf("with tmux not answering the pane reads %+v, want unknown", p)
	}
	if err := f.ReportCampaign("grid", "c1", "done", "c1 finished"); err != nil {
		t.Fatal(err)
	}
	f.DeliverWake()
	if !f.wakeQueued("admiral.grid") || len(c.taken(t)) != 0 {
		t.Fatalf("queued = %v, typed %q; want the wake queued and nothing typed yet", f.wakeQueued("admiral.grid"), c.taken(t))
	}
	t.Setenv("TMUX_TMPDIR", "")
	f.DeliverWake()
	if got := c.taken(t); !slices.Equal(got, []string{"[lattice] 1 report (campaign-c1: done): call lattice_reports"}) {
		t.Errorf("once tmux answered the grid's Claude was handed %q, want the one wake", got)
	}
}

// The user scrolls back (copy mode) after the line is pasted and before
// Enter: the line is in Claude's box and keys no longer reach it. Nothing is
// pressed, and once the pane takes keys again the line is submitted, once.
func TestGridLineLeftInTheBoxIsSubmittedAfterCopyMode(t *testing.T) {
	fastGuard(t)
	f := gridLattice(t)
	c := openConsole(t, f, "lattice-grid", "claude", claudeUp)
	f.TypeText = func(pane, text string) error {
		if err := f.T.Paste(pane, text, false); err != nil {
			return err
		}
		_, err := f.T.Run("copy-mode", "-t", pane)
		return err
	}
	if err := f.ReportCampaign("grid", "c1", "done", "c1 finished"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		f.DeliverWake()
	}
	if got := c.taken(t); len(got) != 0 {
		t.Fatalf("submitted in copy mode: %q", got)
	}
	f.TypeText = nil
	if err := f.T.SendKeys(c.pane, "-X", "cancel"); err != nil {
		t.Fatal(err)
	}
	until(t, "copy mode to end", func() bool { return !f.gridPane("grid").inMode })
	for range 3 {
		f.DeliverWake()
	}
	if got := c.taken(t); !slices.Equal(got, []string{"[lattice] 1 report (campaign-c1: done): call lattice_reports"}) {
		t.Errorf("after copy mode the grid's Claude was handed %q, want the one wake", got)
	}
}
