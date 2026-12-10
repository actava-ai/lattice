package pod

import (
	"testing"
	"time"
)

func TestParseListExit(t *testing.T) {
	for _, tc := range []struct {
		name, row string
		want      PaneState
	}{
		{"alive", "a|0|0|||42", PaneState{Pid: 42}},
		{"exited 3", "a|0|1|3||42", PaneState{Dead: true, Exit: 3, Pid: 42}},
		{"exited 0", "a|0|1|0||42", PaneState{Dead: true, Exit: 0, Pid: 42}},
		{"killed by a signal", "a|0|1||15|42", PaneState{Dead: true, Exit: -1, Pid: 42}},
		// Seen on Linux tmux 3.6 under load: dead one tick before its status.
		{"status not read yet", "a|0|1|||42", PaneState{Dead: true, Exit: -1, Pid: 42, NoStatus: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseList("_pod|0|0|||7\n" + tc.row + "\na|1|1|9||43")["a"]
			if !ok || got != tc.want {
				t.Errorf("parseList(%q) = %+v, %v; want %+v", tc.row, got, ok, tc.want)
			}
		})
	}
}

func TestWaitExit(t *testing.T) {
	t0 := time.Now()
	tr := &tracked{}
	for _, tc := range []struct {
		name string
		pn   PaneState
		at   time.Time
		want bool
	}{
		{"status known", PaneState{Dead: true, Exit: 3}, t0, false},
		{"first sight without a status", PaneState{Dead: true, Exit: -1, NoStatus: true}, t0, true},
		{"still within exitWait", PaneState{Dead: true, Exit: -1, NoStatus: true}, t0.Add(exitWait - time.Millisecond), true},
		{"never came", PaneState{Dead: true, Exit: -1, NoStatus: true}, t0.Add(exitWait), false},
	} {
		if got := waitExit(tr, tc.pn, tc.at); got != tc.want {
			t.Errorf("%s: waitExit = %v, want %v", tc.name, got, tc.want)
		}
	}
}
