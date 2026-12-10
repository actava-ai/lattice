package pod

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// fakeProc is one process of a fake /proc.
type fakeProc struct {
	pid, ppid int
	name      string
	ticks     int64 // user time; system time is 0
	cmdline   []string
}

// writeProc writes procs as a /proc under dir.
func writeProc(t *testing.T, dir string, procs []fakeProc) {
	t.Helper()
	for _, p := range procs {
		d := filepath.Join(dir, fmt.Sprint(p.pid))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		status := fmt.Sprintf("Name:\t%s\nState:\tS (sleeping)\nPPid:\t%d\nVmRSS:\t   10240 kB\n", p.name, p.ppid)
		// The name in stat may hold spaces and parentheses.
		stat := fmt.Sprintf("%d (%s) S %d 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 100 0 0", p.pid, p.name+" (x)", p.ppid, p.ticks)
		for name, text := range map[string]string{"status": status, "stat": stat, "cmdline": strings.Join(p.cmdline, "\x00") + "\x00"} {
			if err := os.WriteFile(filepath.Join(d, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A unit's tree on a sandbox: the pod's wrapper shell and tee, the unit's
// shell, Claude and its meter, and under Claude a background shell
// running training and a data loader. Kids leaves out the agent's own
// CLI and every shell; CPU is its work's over the last tick; Top is the
// busiest process's command line, its path dropped.
func TestGaugeWatchesAUnitsWork(t *testing.T) {
	tree := func(train, loader, claude int64) []fakeProc {
		return []fakeProc{
			{pid: 10, ppid: 1, name: "bash", cmdline: []string{"bash", "-c", "set -o pipefail; ..."}},
			{pid: 11, ppid: 10, name: "tee"},
			{pid: 12, ppid: 10, name: "bash", ticks: 50},
			{pid: 13, ppid: 12, name: "claude", ticks: claude},
			{pid: 14, ppid: 12, name: "lattice", ticks: 30},
			{pid: 20, ppid: 13, name: "bash"},
			{pid: 21, ppid: 20, name: "python3", ticks: train, cmdline: []string{"/usr/bin/python3", "train.py", "--epochs", "3"}},
			{pid: 22, ppid: 21, name: "python3", ticks: loader, cmdline: []string{"/usr/bin/python3", "-c", "loader"}},
			{pid: 99, ppid: 1, name: "python3", ticks: 9000}, // another agent's: not this tree
		}
	}
	dir := t.TempDir()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	g := Gauge{
		Mem:     func(context.Context) (pool.Mem, error) { return pool.Mem{LimitMiB: 16384}, nil },
		Procs:   func(context.Context) (map[int]procInfo, error) { return readProcs(dir) },
		Watch:   true,
		Cmdline: func(pid int) string { return readCmdline(dir, pid) },
		Clock:   func() time.Time { return now },
	}
	writeProc(t, dir, tree(1000, 100, 500))
	_, trees, err := g.Read(t.Context(), map[string]int{"u1": 10})
	if err != nil {
		t.Fatal(err)
	}
	if got := trees["u1"]; !got.Watched || got.Kids != 2 || got.CPUPct != 0 || got.MiB != 80 {
		t.Errorf("first reading: %+v, want watched, 2 kids, no CPU yet (nothing to compare), 80 MiB", got)
	}
	// 2 s later: training used 680 ticks (340% of a core), the loader 10
	// (5%), Claude 40 (its own, not counted).
	now = now.Add(2 * time.Second)
	writeProc(t, dir, tree(1680, 110, 540))
	_, trees, err = g.Read(t.Context(), map[string]int{"u1": 10})
	if err != nil {
		t.Fatal(err)
	}
	want := Tree{MiB: 80, Watched: true, CPUPct: 345, Kids: 2, Top: "python3 train.py --epochs 3"}
	if got := trees["u1"]; got != want {
		t.Errorf("second reading: %+v, want %+v", got, want)
	}
}

// statTicks reads fields 14 and 15 after a name that holds spaces and a
// parenthesis; a short line is 0.
func TestStatTicks(t *testing.T) {
	for _, c := range []struct {
		stat string
		want int64
	}{
		{"42 (python3) R 1 42 42 0 -1 4194304 100 0 0 0 1234 56 0 0 20 0 1 0", 1290},
		{"42 (my (odd) name) S 1 42 42 0 -1 0 0 0 0 0 7 3 0 0", 10},
		{"42 (cut) S 1", 0},
		{"garbage", 0},
	} {
		if got := statTicks([]byte(c.stat)); got != c.want {
			t.Errorf("statTicks(%q) = %d, want %d", c.stat, got, c.want)
		}
	}
}

// Without a watching gauge (the Mac's), a tree says only its memory.
func TestGaugeWithoutWatchSaysMemoryOnly(t *testing.T) {
	g := Gauge{
		Mem: func(context.Context) (pool.Mem, error) { return pool.Mem{LimitMiB: 1024}, nil },
		Procs: func(context.Context) (map[int]procInfo, error) {
			return map[int]procInfo{5: {ppid: 1, rssKB: 2048}}, nil
		},
	}
	_, trees, err := g.Read(t.Context(), map[string]int{"a": 5})
	if err != nil {
		t.Fatal(err)
	}
	if got := trees["a"]; got != (Tree{MiB: 2}) {
		t.Errorf("tree %+v, want memory only", got)
	}
}
