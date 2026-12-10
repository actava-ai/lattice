//go:build unix

package pod

import (
	"strings"
	"syscall"
	"testing"
	"time"
)

// Procs runs each agent as a process: its output is its screen, its exit
// code is kept, and Kill ends it together with what it started.
func TestProcsRunsAgentsAsProcesses(t *testing.T) {
	p := &Procs{Dir: t.TempDir()}
	ctx := t.Context()
	if err := p.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, argv := range map[string][]string{
		"ok":    {"sh", "-c", `echo "hello $WHO"; pwd`},
		"fails": {"sh", "-c", "echo bad; exit 3"},
		"long":  {"sh", "-c", "sleep 30 & sleep 30"},
	} {
		if err := p.Start(ctx, name, dir, map[string]string{"WHO": "pod"}, argv); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool {
		ps, _ := p.List(ctx)
		return ps["ok"].Dead && ps["fails"].Dead
	})
	ps, _ := p.List(ctx)
	if ps["ok"].Exit != 0 || ps["fails"].Exit != 3 || ps["long"].Dead || ps["long"].Pid == 0 {
		t.Errorf("list: %+v", ps)
	}
	if pane, err := p.Read(ctx, "ok"); err != nil || !strings.Contains(pane.Text, "hello pod") || !strings.Contains(pane.Text, dir) {
		t.Errorf("read ok: %q, %v; want its output, run in its dir", pane.Text, err)
	}
	if err := p.Paste(ctx, "long", "hi"); err == nil {
		t.Error("paste into a headless agent did not fail")
	}
	pid := ps["long"].Pid
	p.Kill(ctx, "long")
	waitFor(t, func() bool { return !alive(pid) })
	if _, ok := (mustList(t, p))["long"]; ok {
		t.Error("a killed agent is still listed")
	}
}

func mustList(t *testing.T, p *Procs) map[string]PaneState {
	t.Helper()
	ps, err := p.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// alive says whether process pid still runs.
func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// A run that ends in an error keeps what Claude said, so the campaign can
// tell an account's limit from the unit failing.
func TestMeterKeepsTheError(t *testing.T) {
	stream := `{"type":"assistant","message":{"content":[{"type":"text","text":"Working on it"}]}}
{"type":"result","subtype":"success","is_error":true,"num_turns":1,"total_cost_usd":0,"result":"Claude AI usage limit reached|1764547200"}
`
	res, err := Meter(strings.NewReader(stream), &strings.Builder{}, "")
	if err != nil || !res.IsError || res.Said != "Claude AI usage limit reached|1764547200" {
		t.Errorf("meter: %+v %v", res, err)
	}
	stream = `{"type":"assistant","message":{"content":[{"type":"text","text":"Failed to authenticate. API Error: 401"}]}}
{"type":"result","subtype":"success","is_error":true,"num_turns":1,"total_cost_usd":0}
`
	if res, _ := Meter(strings.NewReader(stream), &strings.Builder{}, ""); res.Said != "Failed to authenticate. API Error: 401" {
		t.Errorf("no result text: said %q, want the last thing Claude said", res.Said)
	}
}
