package lattice

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/tmux"
)

// lockedLog is a log sink safe for the goroutines of the code under test.
type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// count is how many logged lines contain s.
func (l *lockedLog) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.b.String(), s)
}

func captureLog(t *testing.T) *lockedLog {
	t.Helper()
	l := &lockedLog{}
	t.Cleanup(logx.Capture(l))
	return l
}

// gridLattice is lattice in grid mode: a tmux server with the given grid
// sessions up and no lattice session, each grid's console admiral
// registered as external.
func gridLattice(t *testing.T, sessions ...string) *Lattice {
	t.Helper()
	home := t.TempDir()
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "no-config.toml"))
	tc := &tmux.Client{Socket: fmt.Sprintf("lattice-test-%d", rand.Int63()), Config: "/dev/null"}
	t.Cleanup(func() { _ = tc.KillServer() })
	f, err := New(tc, home, "/nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	// No test reads the vim mode of whoever runs it from their own Claude
	// settings; one that wants it sets ClaudeVim or clears it.
	f.ClaudeVim = func(string) bool { return false }
	for _, s := range sessions {
		if _, err := tc.Spawn(s, "grid", home, nil, "cat"); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"grid", "grid-2"} {
		if _, err := supervisor.AddExternal(home, n, 10); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// queueForMain files a report for the main admiral and its wake, as they
// sat in mail/admiral for days, without delivering it.
func queueForMain(t *testing.T, f *Lattice, from, text string) {
	t.Helper()
	m, err := f.Mail().ReportTo(from, mail.Admiral, "done", text)
	if err != nil {
		t.Fatal(err)
	}
	line := ReportLineTo(mail.Admiral, from, "done", text)
	if err := appendLine(f.wakePath(mail.Admiral), wakeEntry{id: m.ID, from: from, state: "done", line: line}.raw()); err != nil {
		t.Fatal(err)
	}
}

func reportTexts(f *Lattice, box string) []string {
	var out []string
	for _, m := range f.Mail().Peek(box) {
		out = append(out, m.Text)
	}
	return out
}

// One watcher tick in grid mode: no tmux call aims at lattice:main or asks
// for the lattice session, tmux logs no missing session or window, and the
// reports that waited for main reach the grid's admiral with their wake
// queue drained.
func TestGridTickHandsMainReportsToGrid(t *testing.T) {
	f := gridLattice(t, "lattice-grid")
	queueForMain(t, f, "campaign-c1", "c1 finished")
	log := captureLog(t)
	var calls [][]string
	var mu sync.Mutex
	f.T.OnRun = func(args []string) {
		mu.Lock()
		calls = append(calls, slices.Clone(args))
		mu.Unlock()
	}
	f.Housekeeping, f.DrainQueue = true, true
	f.ShareSnapshot = func(*tmux.Snapshot) {}
	f.FreeMem = func() (uint64, error) { return 0, errors.New("open /proc/meminfo: no such file") }
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, c := range calls {
		joined := strings.Join(c, " ")
		if strings.Contains(joined, Session+":main") || strings.Contains(joined, "has-session") {
			t.Errorf("tmux %s in a grid-mode tick", joined)
		}
	}
	if n := log.count("can't find"); n != 0 {
		t.Errorf("%d tmux lines about a missing session or window in a grid-mode tick:\n%s", n, log.b.String())
	}
	if got := reportTexts(f, "admiral.grid"); !slices.Equal(got, []string{"done: c1 finished"}) {
		t.Errorf("grid's reports = %q", got)
	}
	if got := f.Mail().Peek(mail.Admiral); len(got) != 0 {
		t.Errorf("main still holds %d reports", len(got))
	}
	if b, _ := os.ReadFile(f.wakePath(mail.Admiral)); len(bytes.TrimSpace(b)) != 0 {
		t.Errorf("main's wake queue not drained: %q", b)
	}
}

// Who gets main's reports when main has no pane: every live grid, a grid
// whose session is down or whose admiral is not registered gets nothing,
// and with main up they stay with main.
func TestMainReportsGoToLiveGrids(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sessions []string
		mainUp   bool
		want     map[string]int // box -> reports
	}{
		{"one grid", []string{"lattice-grid"}, false, map[string]int{"admiral": 0, "admiral.grid": 1, "admiral.grid-2": 0}},
		{"two grids get one each", []string{"lattice-grid", "lattice-grid-2"}, false, map[string]int{"admiral": 0, "admiral.grid": 1, "admiral.grid-2": 1}},
		{"no grid up: it waits", []string{"other"}, false, map[string]int{"admiral": 1, "admiral.grid": 0}},
		{"an unregistered grid is not live", []string{"lattice-grid-9"}, false, map[string]int{"admiral": 1, "admiral.grid-9": 0}},
		{"main has a pane: it stays", []string{"lattice-grid"}, true, map[string]int{"admiral": 1, "admiral.grid": 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := gridLattice(t, tc.sessions...)
			idle := false
			fakeAdm(f, nil, &idle)
			if !tc.mainUp {
				f.SupPane = func() AdmiralView { return AdmiralView{} }
			}
			if err := f.ReportCampaign("", "c1", "done", "c1 finished"); err != nil {
				t.Fatal(err)
			}
			f.DeliverWake()
			for box, n := range tc.want {
				if got := len(f.Mail().Peek(box)); got != n {
					t.Errorf("%s holds %d reports, want %d", box, got, n)
				}
			}
		})
	}
}

// With no admiral to read them, main's reports wait, and that is logged
// once, not on every poll; a grid coming up takes them.
func TestMainReportsWaitLoggedOnce(t *testing.T) {
	f := gridLattice(t, "other")
	log := captureLog(t)
	queueForMain(t, f, "campaign-c1", "c1 finished")
	for range 5 {
		f.DeliverWake()
	}
	if n := log.count("reports for the main admiral wait"); n != 1 {
		t.Errorf("logged the wait %d times, want once", n)
	}
	if n := log.count("wake waiting for an idle"); n != 0 {
		t.Errorf("logged a stalled wake %d times with no main pane", n)
	}
	if _, err := f.T.Spawn("lattice-grid", "grid", f.Home, nil, "cat"); err != nil {
		t.Fatal(err)
	}
	f.DeliverWake()
	if got := len(f.Mail().Peek("admiral.grid")); got != 1 {
		t.Errorf("grid got %d reports once it came up, want 1", got)
	}
}

// The memory guard with no reading (macOS) says so once, not on every check.
func TestGuardNoReadingLoggedOnce(t *testing.T) {
	f := gridLattice(t)
	log := captureLog(t)
	reading := errors.New("open /proc/meminfo: no such file")
	f.FreeMem = func() (uint64, error) { return 0, reading }
	for range 20 {
		if low, _, _ := f.LowMemory(); low {
			t.Fatal("low memory with no reading")
		}
	}
	if n := log.count("memory guard: no reading"); n != 1 {
		t.Errorf("logged %d times, want once", n)
	}
	// A reading clears it, so a reading lost again is told again.
	f.FreeMem = func() (uint64, error) { return 64 << 30, nil }
	f.LowMemory()
	f.FreeMem = func() (uint64, error) { return 0, reading }
	f.LowMemory()
	if n := log.count("memory guard: no reading"); n != 2 {
		t.Errorf("logged %d times after the reading came and went, want 2", n)
	}
}
