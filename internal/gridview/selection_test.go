package gridview

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func idItems(ids ...string) []Item {
	var out []Item
	for _, id := range ids {
		out = append(out, Item{Unit: strings.Split(id, "/")[0], ID: id, State: Done, Text: "text of " + id})
	}
	return out
}

func TestRefreshKeepsTheSelectedFinding(t *testing.T) {
	base := []string{"r-005/1", "r-004/1", "r-003/1", "r-002/1", "r-001/1"}
	above := []string{"r-006/1", "r-005/1", "r-004/1", "r-003/1", "r-002/1", "r-001/1"}
	tests := []struct {
		name      string
		after     []string
		pre, post []string // keys before and after the refresh
		wantID    string
	}{
		{"newer one above", above, []string{"down", "down"}, nil, "r-003/1"},
		{"two newer above", append([]string{"r-007/1"}, above...), []string{"down", "down"}, nil, "r-003/1"},
		{"selected removed falls to the neighbour", []string{"r-005/1", "r-004/1", "r-002/1", "r-001/1"}, []string{"down", "down"}, nil, "r-002/1"},
		{"selected last removed clamps", base[:4], []string{"end"}, nil, "r-002/1"},
		{"unchanged", base, []string{"down", "down"}, nil, "r-003/1"},
		{"under a search", above, []string{"/", "r", "-", "enter", "down", "down"}, nil, "r-003/1"},
		{"moves again after the refresh", above, []string{"down", "down"}, []string{"down"}, "r-002/1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			snap := Snapshot{Title: "c", State: "running", Recent: idItems(base...)}
			m := New(t.Context(), &fakeSource{snap: snap})
			update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
			send(t, m, "tab")
			send(t, m, tc.pre...)
			next := snap
			next.Recent = idItems(tc.after...)
			update(t, m, snapMsg{s: next})
			send(t, m, tc.post...)
			it, ok := m.selected()
			if !ok || it.ID != tc.wantID {
				t.Fatalf("selected = %q, want %q", it.ID, tc.wantID)
			}
			if out := ansi.Strip(m.View()); !strings.Contains(out, "id "+tc.wantID) {
				t.Errorf("text pane does not show %s:\n%s", tc.wantID, out)
			}
		})
	}
}

// Items without an id that share unit and text keep their own place. They
// are one line a unit until a search lists them one a line.
func TestRefreshKeepsTheNthOfDuplicateKeys(t *testing.T) {
	dup := func(text string) Item { return Item{Unit: "u", State: Done, Text: text} }
	snap := Snapshot{Title: "c", State: "running", Recent: []Item{dup("a"), dup("same"), dup("same"), dup("same")}}
	m := New(t.Context(), &fakeSource{snap: snap})
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
	send(t, m, "/", "u", "enter", "down", "down", "down") // the third "same", index 3
	next := snap
	next.Recent = []Item{dup("new"), dup("a"), dup("same"), dup("same"), dup("same")}
	update(t, m, snapMsg{s: next})
	if m.listSel != 4 {
		t.Errorf("listSel = %d, want 4 (the third \"same\")", m.listSel)
	}
}

func TestRefreshKeepsTheListUnderTheGridInPlace(t *testing.T) {
	var ids []string
	for i := 40; i > 0; i-- {
		ids = append(ids, fmt.Sprintf("r-%03d/1", i))
	}
	snap := Snapshot{Title: "c", State: "running", Recent: idItems(ids...)}
	m := New(t.Context(), &fakeSource{snap: snap})
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
	m.listTop = 10
	next := snap
	next.Recent = append(idItems("r-041/1", "r-042/1"), snap.Recent...)
	update(t, m, snapMsg{s: next})
	if m.listTop != 12 || m.findings()[m.listTop].ID != "r-030/1" {
		t.Errorf("listTop = %d, want 12 (r-030/1 still at the top)", m.listTop)
	}
}

func TestReasonPromptAlwaysFits(t *testing.T) {
	for _, reason := range []string{strings.Repeat("0123456789", 10), strings.Repeat("★漢字x", 25)} {
		testReasonPrompt(t, reason)
	}
}

func testReasonPrompt(t *testing.T, reason string) {
	t.Helper()
	for _, w := range []int{40, 80, 120} {
		for _, restore := range []bool{false, true} {
			t.Run(fmt.Sprintf("%.4s w%d restore=%v", reason, w, restore), func(t *testing.T) {
				snap := Snapshot{Title: "c", State: "running", Recent: idItems("g2r1-003/1")}
				snap.Recent[0].Status = map[bool]string{true: "dismissed"}[restore]
				m := New(t.Context(), &restoreSource{dismissSource: dismissSource{fakeSource: fakeSource{snap: snap}}})
				update(t, m, tea.WindowSizeMsg{Width: w, Height: 30}, snapMsg{s: snap})
				send(t, m, "tab", "x")
				for _, r := range reason {
					send(t, m, string(r))
				}
				lines := strings.Split(strings.TrimRight(ansi.Strip(m.View()), "\n"), "\n")
				last := lines[len(lines)-1]
				if strings.TrimSpace(last) == "" {
					t.Fatalf("empty prompt line")
				}
				if got := ansi.StringWidth(last); got > w {
					t.Errorf("line is %d wide, max %d: %q", got, w, last)
				}
				verb := map[bool]string{false: "dismiss", true: "restore"}[restore]
				// at 40 columns the restore prefix alone fills the line: the cursor end still shows
				if (w >= 80 && !strings.Contains(last, verb+" g2r1-003/1, ")) || !strings.Contains(last, "…") || !strings.HasSuffix(last, string([]rune(reason)[len([]rune(reason))-3:])+"▏") {
					t.Errorf("prompt = %q", last)
				}
			})
		}
	}
}
