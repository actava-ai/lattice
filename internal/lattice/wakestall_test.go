package lattice

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/supervisor"
)

// With no tmux server at all (every grid closed) there is no admiral: the
// reports for main wait, said once, and no wake is tried.
func TestNoTmuxServerIsNoAdmiral(t *testing.T) {
	f := gridLattice(t)
	log := captureLog(t)
	queueForMain(t, f, "campaign-c1", "c1 finished")
	for range 5 {
		f.DeliverWake()
	}
	if n := log.count("reports for the main admiral wait"); n != 1 {
		t.Errorf("logged the wait %d times, want once", n)
	}
	if n := log.count("wake waiting for an idle"); n != 0 {
		t.Errorf("tried to wake main %d times with no tmux server:\n%s", n, log.b.String())
	}
	if got := len(f.Mail().Peek(mail.Admiral)); got != 1 {
		t.Errorf("main holds %d reports, want the one that waits", got)
	}
}

// Mail to a main admiral with no pane that is not a report stays in main's
// box, and the stalled wake is logged once per stall: again only after the
// mail was read and new mail came.
func TestMailToAbsentMainLoggedOncePerStall(t *testing.T) {
	f := gridLattice(t, "lattice-grid")
	cfg := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfg, []byte("[defaults]\nagent_mail = \"open\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LATTICE_CONFIG", cfg)
	log := captureLog(t)
	for i, wantLogs := range []int{1, 2} {
		if _, err := f.MailSend("admiral.grid", mail.Admiral, "can you take c1?"); err != nil {
			t.Fatal(err)
		}
		for range 5 {
			f.DeliverWake()
		}
		if n := log.count("wake waiting for an idle"); n != wantLogs {
			t.Fatalf("round %d: the stalled wake is logged %d times, want %d:\n%s", i+1, n, wantLogs, log.b.String())
		}
		if got := len(f.Mail().PeekMsgs("admiral.grid")); got != 0 {
			t.Fatalf("round %d: main's mail was moved to the grid", i+1)
		}
		if ms, err := f.Mail().InboxMsgs(mail.Admiral, false, 0); err != nil || len(ms) != 1 {
			t.Fatalf("round %d: main's inbox = %v, %v; want the one message", i+1, ms, err)
		}
		f.DeliverWake() // the read mail leaves the queue: the stall is over
	}
}

// Reports that come after the grid's Claude quit are not announced, and
// that is logged once, not for each report.
func TestReportsAfterClaudeQuitLoggedOnce(t *testing.T) {
	f := gridLattice(t)
	openConsole(t, f, "lattice-grid", "dollar", claudeGone)
	log := captureLog(t)
	for _, id := range []string{"c1", "c2", "c3"} {
		if err := f.ReportCampaign("grid", id, "done", id+" finished"); err != nil {
			t.Fatal(err)
		}
	}
	if n := log.count("report not announced: Claude has quit to the shell"); n != 1 {
		t.Errorf("logged %d times for 3 reports, want once:\n%s", n, log.b.String())
	}
	if got := len(f.Mail().Peek("admiral.grid")); got != 3 {
		t.Errorf("the grid's mailbox holds %d reports, want all 3", got)
	}
}

// A stalled wake is logged again when what holds it changes: a Claude that
// was busy and then quit is said to have quit.
func TestGridStallLoggedAgainWhenTheReasonChanges(t *testing.T) {
	fastGuard(t)
	f := gridLattice(t)
	c := openConsole(t, f, "lattice-grid", "claude", claudeUp)
	if err := f.T.SendKeys(c.pane, "-l", "hello"); err != nil {
		t.Fatal(err)
	}
	until(t, "the typed text to show", func() bool { return f.gridView("grid").Input == "hello" })
	log := captureLog(t)
	if err := f.ReportCampaign("grid", "c1", "done", "c1 finished"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		f.DeliverWake()
	}
	if n, quit := log.count("wake waiting for an idle"), log.count(blockedShell); n != 1 || quit != 0 {
		t.Fatalf("with Claude busy: %d stall lines, %d about a quit Claude; want 1 and 0:\n%s", n, quit, log.b.String())
	}
	if err := f.T.SetPaneOption(c.pane, supervisor.GridClaudeOption, claudeGone); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		f.DeliverWake()
	}
	if n, quit := log.count("wake waiting for an idle"), log.count(blockedShell); n != 2 || quit != 1 {
		t.Errorf("after Claude quit: %d stall lines, %d about a quit Claude; want 2 and 1:\n%s", n, quit, log.b.String())
	}
}

// A queue that turns out empty when it is taken (its report was read just
// then) ends the stall: the next wake that has to wait for the same reason
// is logged again.
func TestStallOverWhenTheQueueIsTakenEmpty(t *testing.T) {
	fastGuard(t)
	f := gridLattice(t)
	c := openConsole(t, f, "lattice-grid", "claude", claudeUp)
	typeHello := func() {
		t.Helper()
		if err := f.T.SendKeys(c.pane, "-l", "hello"); err != nil {
			t.Fatal(err)
		}
		until(t, "the typed text to show", func() bool { return f.gridView("grid").Input == "hello" })
	}
	typeHello()
	log := captureLog(t)
	if err := f.ReportCampaign("grid", "c1", "done", "c1 finished"); err != nil {
		t.Fatal(err)
	}
	if n := log.count("wake waiting for an idle"); n != 1 {
		t.Fatalf("first stall logged %d times, want once", n)
	}
	// The box empties, and the report is read between the poll's look at the
	// pane and its taking the queue.
	if err := f.T.SendKeys(c.pane, backspaces(len("hello"))...); err != nil {
		t.Fatal(err)
	}
	until(t, "the box to empty", func() bool { v := f.gridView("grid"); return v.Box && v.Input == "" })
	read := false
	f.T.OnRun = func(args []string) {
		if args[0] == "capture-pane" && !read {
			read = true
			if _, err := f.Mail().Inbox("admiral.grid", false, 0); err != nil {
				t.Error(err)
			}
		}
	}
	f.DeliverWake()
	f.T.OnRun = nil
	if !read || len(c.taken(t)) != 0 {
		t.Fatalf("read = %v, typed %q; want the report read mid-poll and nothing typed", read, c.taken(t))
	}
	typeHello()
	if err := f.ReportCampaign("grid", "c2", "done", "c2 finished"); err != nil {
		t.Fatal(err)
	}
	if n := log.count("wake waiting for an idle"); n != 2 {
		t.Errorf("the second stall, for the same reason, is logged %d times in all, want 2:\n%s", n, log.b.String())
	}
}
