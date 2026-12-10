package gridview

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// retrySource records what it was asked to retry, the units joined by a
// space, and answers as a campaign does: a line for a unit alone, a count
// for several.
type retrySource struct {
	fakeSource
	got [][2]string
}

func (r *retrySource) Retry(_ context.Context, units []string, note string) (string, error) {
	r.got = append(r.got, [2]string{strings.Join(units, " "), note})
	if len(units) > 1 {
		return Count(len(units)) + " units queued again", nil
	}
	return units[0] + ": queued again (attempt 2)", nil
}

// t on a unit that ended without a result asks for a note and retries it;
// on a working unit it does nothing and the help does not offer it.
func TestRetryKey(t *testing.T) {
	snap := Snapshot{Title: "Campaign c1", State: "running", Cells: []Cell{
		{ID: "u-001", State: Hollow}, {ID: "u-002", State: Working}, {ID: "u-003", State: Failed},
	}}
	src := &retrySource{fakeSource: fakeSource{snap: snap}}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
	if out := ansi.Strip(m.View()); !strings.Contains(out, "t retry") {
		t.Errorf("help lacks t retry on a hollow unit:\n%s", out)
	}
	send(t, m, "t")
	if out := ansi.Strip(m.View()); !m.askingRetry || !strings.Contains(out, "retry u-001, note (optional): ▏") {
		t.Fatalf("no note prompt:\n%s", out)
	}
	send(t, m, "w", "r", "i", "t", "e", "space", "i", "t")
	send(t, m, "enter")
	if len(src.got) != 1 || src.got[0] != [2]string{"u-001", "write it"} {
		t.Fatalf("Retry calls = %v", src.got)
	}
	if out := ansi.Strip(m.View()); m.askingRetry || !strings.Contains(out, "u-001: queued again (attempt 2)") {
		t.Errorf("after enter: asking=%v\n%s", m.askingRetry, out)
	}

	// esc cancels; a working unit offers nothing; a failed one retries with no note
	send(t, m, "t", "esc")
	send(t, m, "right")
	if out := ansi.Strip(m.View()); strings.Contains(out, "t retry") {
		t.Errorf("t retry offered on a working unit:\n%s", out)
	}
	send(t, m, "t")
	if m.askingRetry {
		t.Error("t opened the prompt on a working unit")
	}
	send(t, m, "right", "t", "enter")
	if len(src.got) != 2 || src.got[1] != [2]string{"u-003", ""} {
		t.Errorf("Retry calls = %v", src.got)
	}
}

// A source that cannot retry offers no t.
func TestRetryNeedsARetrier(t *testing.T) {
	snap := Snapshot{Title: "Pool p", Cells: []Cell{{ID: "a1", State: Failed}}}
	m := New(t.Context(), &fakeSource{snap: snap})
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: snap})
	send(t, m, "t")
	if m.askingRetry || strings.Contains(ansi.Strip(m.View()), "t retry") {
		t.Error("t offered without a Retrier")
	}
}

// hollowIDs are n units named u-001 on.
func hollowIDs(prefix string, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s-%03d", prefix, i+1)
	}
	return ids
}

// groupRetrySnapshot is a campaign with 12 units that failed for one cause
// and 70 that ended without a result, each group one line of its Failed
// list.
func groupRetrySnapshot() Snapshot {
	failed, hollow := hollowIDs("f", 12), hollowIDs("u", 70)
	s := Snapshot{Title: "Campaign c1", State: "finished", AlertsTitle: "Failed or no result"}
	for _, id := range failed {
		s.Cells = append(s.Cells, Cell{ID: id, State: Failed})
	}
	for _, id := range hollow {
		s.Cells = append(s.Cells, Cell{ID: id, State: Hollow})
	}
	s.Alerts = []Item{
		{Unit: failed[0], State: Failed, Text: "usage limit · acct3, resets 04:20", Units: failed, Group: "limit"},
		{Unit: hollow[0], State: Hollow, Text: "ended without a result", Units: hollow, Group: "hollow"},
	}
	return s
}

// t on a line of the Failed list that stands for several units retries
// them all after one question that says how many, whether a click
// selected the line or its number filtered the map to it; the help offers
// it, and one line says what was queued.
func TestRetryAGroup(t *testing.T) {
	for _, tc := range []struct {
		name   string
		line   int
		click  bool
		units  []string
		help   string
		prompt string
		enter  string
		during string
		after  string
	}{
		{"no result, clicked", 1, true, hollowIDs("u", 70), "t retry 70 units",
			"retry 70 units with no result, note (optional): ", "Enter retry all 70", "retrying 70 units…", "70 units queued again"},
		{"one cause, by its number", 0, false, hollowIDs("f", 12), "t retry 12 units",
			"retry 12 units that failed the same way, note (optional): ", "Enter retry all 12", "retrying 12 units…", "12 units queued again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap := groupRetrySnapshot()
			src := &retrySource{fakeSource: fakeSource{snap: snap}}
			m := New(t.Context(), src)
			update(t, m, tea.WindowSizeMsg{Width: 140, Height: 50}, snapMsg{s: snap})
			if out := ansi.Strip(m.View()); strings.Contains(out, "t retry "+Count(len(tc.units))) {
				t.Fatalf("the group's retry is offered before its line is selected:\n%s", out)
			}
			if tc.click {
				clickZone(t, m, zoneOf(t, m, zAlert, tc.line, ""))
			} else {
				send(t, m, fmt.Sprint(tc.line+1))
			}
			if out := ansi.Strip(m.View()); !strings.Contains(out, tc.help+" · ? keys") {
				t.Fatalf("help lacks %q:\n%s", tc.help, out)
			}
			send(t, m, "t")
			out := ansi.Strip(m.View())
			for _, want := range []string{tc.prompt + "▏", tc.enter, "Esc cancel"} {
				if !m.askingRetry || !strings.Contains(out, want) {
					t.Fatalf("no %q while asking:\n%s", want, out)
				}
			}
			send(t, m, "esc")
			if len(src.got) != 0 || m.askingRetry {
				t.Fatalf("esc retried: %v", src.got)
			}
			send(t, m, "t", "g", "o")
			_, cmd := m.key("enter")
			if m.note != tc.during || cmd == nil {
				t.Fatalf("while it runs the help says %q, want %q", m.note, tc.during)
			}
			update(t, m, cmd())
			if len(src.got) != 1 || src.got[0] != [2]string{strings.Join(tc.units, " "), "go"} {
				t.Fatalf("Retry calls = %v", src.got)
			}
			if out := ansi.Strip(m.View()); !strings.Contains(out, "\n "+tc.after+" · ") {
				t.Errorf("no %q after the retry:\n%s", tc.after, out)
			}
		})
	}
}
