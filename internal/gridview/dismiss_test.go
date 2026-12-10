package gridview

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type dismissSource struct {
	fakeSource
	got  [][2]string
	fail error
}

func (d *dismissSource) Dismiss(_ context.Context, id, reason string) (string, error) {
	d.got = append(d.got, [2]string{id, reason})
	return "dismissed " + id + "; it leaves the board within a minute", d.fail
}

func dismissModel(t *testing.T, src Source, snap Snapshot) *Model {
	t.Helper()
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
	send(t, m, "tab")
	return m
}

func TestDismissKey(t *testing.T) {
	snap := endedSnapshot()
	snap.State = "running"
	for i := range snap.Recent {
		snap.Recent[i].ID = "f" + snap.Recent[i].Unit
	}
	snap.Recent[1].Status, snap.Recent[1].Why = "retracted", "wrong"
	src := &dismissSource{fakeSource: fakeSource{snap: snap}}
	m := dismissModel(t, src, snap)
	if out := ansi.Strip(m.View()); !strings.Contains(out, "x dismiss") {
		t.Errorf("help lacks x dismiss:\n%s", out)
	}
	send(t, m, "x")
	if out := ansi.Strip(m.View()); !strings.Contains(out, "reason: ▏") {
		t.Errorf("no reason prompt:\n%s", out)
	}
	send(t, m, "w", "r", "o", "n", "g", "space", "p", "o", "d", "backspace", "d")
	send(t, m, "enter")
	if len(src.got) != 1 || src.got[0] != [2]string{"fu-001", "wrong pod"} {
		t.Fatalf("Dismiss calls = %v", src.got)
	}
	if m.dismissing || !strings.Contains(ansi.Strip(m.View()), "dismissed fu-001") {
		t.Errorf("after enter: dismissing=%v\n%s", m.dismissing, ansi.Strip(m.View()))
	}

	// esc cancels, an empty reason does nothing
	send(t, m, "x", "a", "esc")
	send(t, m, "x", "enter")
	if len(src.got) != 1 || m.dismissing {
		t.Errorf("esc or empty reason called Dismiss: %v dismissing=%v", src.got, m.dismissing)
	}

	// a withdrawn finding offers no x
	send(t, m, "down")
	if out := ansi.Strip(m.View()); strings.Contains(out, "x dismiss") {
		t.Errorf("x offered on a retracted finding:\n%s", out)
	}
	send(t, m, "x")
	if m.dismissing {
		t.Error("x opened on a retracted finding")
	}

	// an error is the note
	src.fail = errors.New("campaign c1 has ended")
	send(t, m, "down", "x", "n", "o", "enter")
	if out := ansi.Strip(m.View()); !strings.Contains(out, "campaign c1 has ended") {
		t.Errorf("error not shown:\n%s", out)
	}

	// a source that cannot dismiss has no x
	plain := &fakeSource{snap: snap}
	m = dismissModel(t, plain, snap)
	send(t, m, "x")
	if out := ansi.Strip(m.View()); m.dismissing || strings.Contains(out, "x dismiss") {
		t.Errorf("plain source shows x:\n%s", out)
	}
}

// The finding x was pressed on is the one dismissed, whatever a refresh
// puts first meanwhile.
func TestDismissKeepsItsTargetAcrossARefresh(t *testing.T) {
	snap := endedSnapshot()
	snap.State = "running"
	for i := range snap.Recent {
		snap.Recent[i].ID = "f" + snap.Recent[i].Unit
	}
	src := &dismissSource{fakeSource: fakeSource{snap: snap}}
	m := dismissModel(t, src, snap)
	send(t, m, "x", "w")
	fresh := snap
	fresh.Recent = append([]Item{{Unit: "new", ID: "fnew", State: Found, Text: "newer"}}, snap.Recent...)
	update(t, m, snapMsg{s: fresh})
	if out := ansi.Strip(m.View()); !strings.Contains(out, "dismiss fu-001, reason: w") {
		t.Errorf("prompt does not name its target:\n%s", out)
	}
	send(t, m, "enter")
	if len(src.got) != 1 || src.got[0] != [2]string{"fu-001", "w"} {
		t.Errorf("Dismiss calls = %v, want fu-001", src.got)
	}
}

// A campaign that is not running offers no x.
func TestDismissNeedsARunningCampaign(t *testing.T) {
	snap := endedSnapshot() // state "finished"
	snap.Recent[0].ID = "fu-001"
	m := dismissModel(t, &dismissSource{fakeSource: fakeSource{snap: snap}}, snap)
	send(t, m, "x")
	if m.dismissing {
		t.Error("x opened on a finished campaign")
	}
}

// A campaign whose runner stopped still takes x: the dismiss waits for the
// resume, and says so.
func TestDismissWorksWhileTheRunnerIsStopped(t *testing.T) {
	snap := endedSnapshot()
	snap.State = "runner stopped"
	snap.Recent[0].ID = "fu-001"
	m := dismissModel(t, &dismissSource{fakeSource: fakeSource{snap: snap}}, snap)
	send(t, m, "x")
	if !m.dismissing {
		t.Error("x did not open with the runner stopped")
	}
}

type restoreSource struct {
	dismissSource
	restored [][2]string
}

func (r *restoreSource) Restore(_ context.Context, id, reason string) (string, error) {
	r.restored = append(r.restored, [2]string{id, reason})
	return "restored " + id + "; it is back on the board within a minute", r.fail
}

// x on a dismissed finding asks for an optional reason and restores it; on
// an open one it still dismisses, on a retracted one it does nothing.
func TestRestoreKey(t *testing.T) {
	for _, state := range []string{"running", "runner stopped"} {
		t.Run(state, func(t *testing.T) {
			snap := endedSnapshot()
			snap.State = state
			for i := range snap.Recent {
				snap.Recent[i].ID = "f" + snap.Recent[i].Unit
			}
			snap.Recent[0].Status, snap.Recent[0].Why = "dismissed", "wrong pod"
			snap.Recent[1].Status, snap.Recent[1].Why = "retracted", "wrong"
			src := &restoreSource{dismissSource: dismissSource{fakeSource: fakeSource{snap: snap}}}
			m := dismissModel(t, src, snap)
			if out := ansi.Strip(m.View()); !strings.Contains(out, "x restore") || strings.Contains(out, "x dismiss") {
				t.Errorf("help on a dismissed finding:\n%s", out)
			}
			send(t, m, "x")
			if out := ansi.Strip(m.View()); !strings.Contains(out, "restore fu-001, reason (optional): ▏") {
				t.Errorf("no restore prompt:\n%s", out)
			}
			send(t, m, "enter") // an empty reason is fine
			if len(src.restored) != 1 || src.restored[0] != [2]string{"fu-001", ""} || len(src.got) != 0 {
				t.Fatalf("Restore calls = %v, Dismiss calls = %v", src.restored, src.got)
			}
			if m.dismissing || m.restoring || !strings.Contains(ansi.Strip(m.View()), "restored fu-001") {
				t.Errorf("after enter: dismissing=%v\n%s", m.dismissing, ansi.Strip(m.View()))
			}
			send(t, m, "x", "o", "k", "enter") // with a reason
			if len(src.restored) != 2 || src.restored[1] != [2]string{"fu-001", "ok"} {
				t.Errorf("Restore calls = %v", src.restored)
			}
			send(t, m, "x", "a", "esc") // esc cancels
			if len(src.restored) != 2 || m.dismissing || m.restoring {
				t.Errorf("esc restored or kept asking: %v", src.restored)
			}
			send(t, m, "down", "x") // retracted: nothing
			if m.dismissing {
				t.Error("x opened on a retracted finding")
			}
		})
	}
}

// A finished campaign's dismissed finding cannot be restored, and a source
// that cannot restore offers no x on it.
func TestRestoreNeedsARunningCampaignAndARestorer(t *testing.T) {
	snap := endedSnapshot() // finished
	snap.Recent[0].ID, snap.Recent[0].Status = "fu-001", "dismissed"
	m := dismissModel(t, &restoreSource{dismissSource: dismissSource{fakeSource: fakeSource{snap: snap}}}, snap)
	send(t, m, "x")
	if m.dismissing {
		t.Error("x opened on a finished campaign")
	}
	snap.State = "running"
	m = dismissModel(t, &dismissSource{fakeSource: fakeSource{snap: snap}}, snap)
	send(t, m, "x")
	if m.dismissing {
		t.Error("x opened on a dismissed finding of a source that cannot restore")
	}
}
