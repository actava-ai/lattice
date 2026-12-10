package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/termui"
)

func richOut(width int) *termui.Out {
	o := termui.With(termui.Mode{Rich: true, Width: width})
	o.SetLight(false)
	return o
}

func TestLsRich(t *testing.T) {
	now := time.Now()
	as := []*board.Agent{
		{Name: "zeta", Profile: "fake", Status: "working", StatusSince: now, PaneID: "%2", LastLine: "\x1b[1mbuilding\x1b[0m the\tthing"},
		{Name: "api", Profile: "fake", Status: "error", StatusSince: now, PaneID: "%1", LastLine: "Error: go test ./e2e/ failed (exit 1) after a long and noisy run"},
		{Name: "docs", Profile: "fake", Status: "idle", StatusSince: now, PaneID: "%3"},
	}
	for _, c := range []struct {
		width     int
		has, hasn []string
	}{
		{140, []string{"NAME", "PANE", "DRIVER", "✖ error", "building the thing", "after a long and noisy run", "✖ 1 error  ► 1 working  ○ 1 idle"}, nil},
		{60, []string{"✖ error", "DRIVER", "…"}, []string{"PANE"}},
		{48, []string{"✖ error", "…"}, []string{"PANE", "DRIVER"}},
	} {
		var b bytes.Buffer
		if err := writeLsRich(&b, richOut(c.width), as, nil); err != nil {
			t.Fatal(err)
		}
		out := b.String()
		lines := strings.Split(out, "\n")
		if !strings.HasPrefix(lines[1], "api ") || !strings.HasPrefix(lines[3], "zeta ") {
			t.Errorf("width %d: rows not in name order:\n%s", c.width, out)
		}
		for _, s := range c.has {
			if !strings.Contains(out, s) {
				t.Errorf("width %d: no %q in\n%s", c.width, s, out)
			}
		}
		for _, s := range c.hasn {
			if strings.Contains(out, s) {
				t.Errorf("width %d: %q should be gone:\n%s", c.width, s, out)
			}
		}
	}
	var b bytes.Buffer
	if err := writeLsRich(&b, richOut(80), nil, nil); err != nil || b.String() != "No agents yet. Start one: lattice spawn <name> claude .\n" {
		t.Errorf("empty: %q %v", b.String(), err)
	}
}

func TestInfoRich(t *testing.T) {
	var b bytes.Buffer
	writeInfoRich(&b, richOut(80), "name: a1\nteam: \nstatus: idle (for 3s)\ncontext: \nmode: \nlast activity: 4s ago")
	want := "name           a1\nstatus         ○ idle (for 3s)\nlast activity  4s ago\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

// Every intervention kind has words a person can read.
func TestKindLabels(t *testing.T) {
	for _, k := range board.Kinds {
		if kindLabels[k] == "" {
			t.Errorf("no label for %s", k)
		}
	}
	var b bytes.Buffer
	if err := writeStatsRich(&b, richOut(80), []string{board.KindNoReportWake}, map[string]int{board.KindNoReportWake: 12}, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "12  owner woken: idle with no report  noreport_wake") {
		t.Errorf("stats:\n%s", b.String())
	}
}

func TestCapital(t *testing.T) {
	for in, want := range map[string]string{"": "", "parked a1": "Parked a1", "éa": "Éa"} {
		if got := capital(in); got != want {
			t.Errorf("capital(%q) = %q", in, got)
		}
	}
}
