package gridview

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type historySource struct {
	fakeSource
	asked []string
}

func (h *historySource) History(_ context.Context, id string) ([]string, error) {
	h.asked = append(h.asked, id)
	return []string{"10:00 f1 c1-a-1 first take — superseded: replaced by f2", "10:05 f2 c1-a-1 second take", "replaces f1"}, nil
}

// h shows the selected finding's history full screen, esc comes back; the
// help lists h only when the source can say it and a finding has an id.
func TestFindingHistoryKey(t *testing.T) {
	snap := endedSnapshot()
	for i := range snap.Recent {
		snap.Recent[i].ID = "f" + snap.Recent[i].Unit
	}
	src := &historySource{fakeSource: fakeSource{snap: snap}}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
	send(t, m, "tab")
	if out := ansi.Strip(m.View()); !strings.Contains(out, "h history") {
		t.Errorf("help lacks h history:\n%s", out)
	}
	send(t, m, "h")
	out := ansi.Strip(m.View())
	for _, want := range []string{"History of fu-001", "first take — superseded", "second take", "replaces f1"} {
		if !strings.Contains(out, want) {
			t.Errorf("history lacks %q:\n%s", want, out)
		}
	}
	if len(src.asked) != 1 || src.asked[0] != "fu-001" {
		t.Errorf("asked %v, want fu-001", src.asked)
	}
	send(t, m, "esc")
	if m.reader != nil || !m.inList {
		t.Error("esc did not return to the findings")
	}

	plain := &fakeSource{snap: snap}
	m = New(t.Context(), plain)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
	send(t, m, "tab", "h")
	if out := ansi.Strip(m.View()); m.reader != nil || strings.Contains(out, "h history") {
		t.Errorf("a source without history shows h:\n%s", out)
	}
}

// A blocker shows ⚠ before its headline, in the list and the detail.
func TestBlockerMark(t *testing.T) {
	snap := endedSnapshot()
	snap.Recent[0].Kind = "blocker"
	snap.Recent[0].Text = "needs a token"
	src := &fakeSource{snap: snap}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
	send(t, m, "tab")
	out := ansi.Strip(m.View())
	if n := strings.Count(out, "⚠ needs a token"); n < 2 {
		t.Errorf("⚠ shown %d times, want in the list and the detail:\n%s", n, out)
	}
	if strings.Count(out, "⚠") != 2 {
		t.Errorf("⚠ on a finding that is no blocker:\n%s", out)
	}
}

// A history that arrives after the user left the finding (esc, tab, or
// another finding) is dropped, not shown over what they are looking at.
func TestLateHistoryIsDropped(t *testing.T) {
	snap := endedSnapshot()
	for i := range snap.Recent {
		snap.Recent[i].ID = "f" + snap.Recent[i].Unit
	}
	m := New(t.Context(), &historySource{fakeSource: fakeSource{snap: snap}})
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
	send(t, m, "tab")
	late := historyMsg{id: "fu-001", lines: []string{"x"}}
	m.historyOpened(historyMsg{id: "other", lines: []string{"x"}})
	if m.reader != nil {
		t.Error("a history of another finding opened")
	}
	send(t, m, "tab") // back to the grid
	m.historyOpened(late)
	if m.reader != nil {
		t.Error("a history opened after leaving the list")
	}
	send(t, m, "tab")
	m.historyOpened(late)
	if m.reader == nil {
		t.Error("the selected finding's history did not open")
	}
}
