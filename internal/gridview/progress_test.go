package gridview

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// runningSnapshot is a running campaign of 47 units: 37 finished (2
// recovered, 2 flagged), 5 running, 3 queued (1 retrying), 1 failed, 1
// skipped; 118 findings, 6 withdrawn, 4 flagged.
func runningSnapshot() Snapshot {
	s := Snapshot{Title: "Campaign c1203", Where: "pool science, 3 worker pods", State: "running", Taken: time.Now()}
	add := func(n int, state string) {
		for range n {
			s.Cells = append(s.Cells, Cell{ID: fmt.Sprintf("u-%02d", len(s.Cells)+1), State: state})
		}
	}
	add(33, Done)
	add(2, Recovered)
	add(2, Found)
	add(3, Working)
	add(1, Idle)
	add(1, Waiting)
	add(2, Queued)
	add(1, Retrying)
	add(1, Failed)
	add(1, Skipped)
	done := Stat{Label: "Done", Value: "37 of 47", States: []string{Done, Recovered, Found}}
	running := Stat{Label: "Running", Value: "5", States: []string{Working, Idle, Waiting}}
	failed := Stat{Label: "Failed", Value: "1", States: []string{Failed}}
	s.Stats = []Stat{done, running, failed, {Label: "Spend", Value: "$71.30 of $150", Note: "$1.93 a unit"}, {Label: "Ends", Value: "about 16:20", Note: "6 units in 10 min"}}
	s.Progress = &Progress{Planned: 47, Done: 37, Failed: 1, Skipped: 1, Running: 5, Queued: 3, Finished: done, Active: running,
		Spend: "$71.30 of $150", Ends: "about 16:20"}
	s.Alerts = []Item{{Unit: "u-46", State: Failed, Text: "failed after 3 attempts"}}
	for i := range 118 {
		it := Item{ID: fmt.Sprintf("f%d", i), Unit: fmt.Sprintf("u-%02d", i%37+1), State: Done, Text: fmt.Sprintf("finding %d", i)}
		switch {
		case i < 4:
			it.State = Found
		case i >= 112:
			it.Status, it.Why = "superseded", "superseded by attempt 2"
		}
		s.Recent = append(s.Recent, it)
	}
	return s
}

func runningModel(t *testing.T, s Snapshot, w int) *Model {
	t.Helper()
	src := &fakeSource{snap: s}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: w, Height: 40}, snapMsg{s: src.snap})
	return m
}

// The bars of the drawn layout at 60, 76 and 90 columns.
var (
	bar32 = strings.Repeat("█", 25) + "▓–▒▒▒░░"
	bar26 = strings.Repeat("█", 20) + "▓–▒▒░░"
	bar12 = strings.Repeat("█", 8) + "▓–▒░"
)

// Under 160 columns a running campaign's cards give way to its progress
// lines: how far, how much and when. With room they are one line, three
// spaces between the three; narrower, the money and the end time take a
// second line, joined by a comma. Nothing is cut and no count wraps.
func TestProgressLines(t *testing.T) {
	const counts, money, ends = "37 of 47 done, 5 running", "$71.30 of $150", "ends about 16:20"
	one := func(bar string) []string { return []string{" " + bar + "  " + counts + "   " + money + "   " + ends} }
	for _, tc := range []struct {
		w    int
		want []string
	}{
		{54, []string{" " + bar26 + "  " + counts, " " + money + ", " + ends}},
		{60, []string{" " + bar32 + "  " + counts, " " + money + ", " + ends}},
		{73, []string{" " + strings.Repeat("█", 31) + "▓–▒▒▒▒░░░" + "  " + counts, " " + money + ", " + ends}},
		{76, one(bar12)},
		{90, one(bar26)},
		{120, one(strings.Repeat("█", 31) + "▓–▒▒▒▒░░░")},
		{159, one(strings.Repeat("█", 31) + "▓–▒▒▒▒░░░")},
	} {
		t.Run(fmt.Sprint(tc.w), func(t *testing.T) {
			m := runningModel(t, runningSnapshot(), tc.w)
			lines := strings.Split(ansi.Strip(m.View()), "\n")
			for i, l := range lines {
				if lipgloss.Width(l) > tc.w-1 {
					t.Errorf("line %d is %d wide on %d columns: %q", i, lipgloss.Width(l), tc.w, l)
				}
			}
			got := lines[1 : 1+len(tc.want)]
			if !slices.Equal(got, tc.want) {
				t.Errorf("progress lines\n got %q\nwant %q", got, tc.want)
			}
			if m.progressRows() != len(tc.want) || m.statRows() != len(tc.want) {
				t.Errorf("progressRows %d, statRows %d, want %d", m.progressRows(), m.statRows(), len(tc.want))
			}
			if top := strings.Join(lines[:6], "\n"); strings.Contains(top, "│ Done") {
				t.Errorf("the cards under 160 columns:\n%s", top)
			}
		})
	}
}

// The progress lines say only how far, how much and when: what the legend
// counts (queued, failed, recovered, skipped), the findings, the cost of
// a unit and the pace are not on them.
func TestProgressLinesLeaveTheRestOut(t *testing.T) {
	for _, w := range []int{54, 60, 90, 120} {
		m := runningModel(t, runningSnapshot(), w)
		prog := strings.Join(strings.Split(ansi.Strip(m.View()), "\n")[1:1+m.progressRows()], "\n")
		for _, gone := range []string{"queued", "✖", "◆", "–  ", "finding", "★", "a unit", "/unit", "10 min", "at end", "rests", "·"} {
			if strings.Contains(strings.ReplaceAll(prog, "▓–", ""), gone) {
				t.Errorf("%d columns: %q is on the progress lines:\n%s", w, gone, prog)
			}
		}
	}
}

// The money's other forms: with no budget it is what was spent; the spend
// it heads for comes back only when it would pass the budget, at every
// width, in the Waiting colour; with no pace there is no end time.
func TestProgressMoneyAndEnd(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		spend, heading, ends string
		w                    int
		want                 []string // after the bar's counts
	}{
		{"no budget", "$71.30 spent", "", "about 16:20", 90, []string{"   $71.30 spent   ends about 16:20"}},
		{"no budget, narrow", "$71.30 spent", "", "about 16:20", 60, []string{"", " $71.30 spent, ends about 16:20"}},
		{"heading past the budget", "$71.30 of $150", "heading for $163", "about 16:20", 120, []string{"   $71.30 of $150, heading for $163   ends about 16:20"}},
		{"heading past the budget, narrow", "$71.30 of $150", "heading for $163", "about 16:20", 60, []string{"", " $71.30 of $150, heading for $163, ends about 16:20"}},
		{"heading past the budget, narrowest", "$71.30 of $150", "heading for $163", "about 16:20", 50, []string{"", " $71.30 of $150, heading for $163", " ends about 16:20"}},
		{"no pace", "$71.30 of $150", "", "", 90, []string{"   $71.30 of $150"}},
		{"no pace, narrow", "$71.30 of $150", "", "", 44, []string{"", " $71.30 of $150"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := runningSnapshot()
			s.Progress.Spend, s.Progress.Heading, s.Progress.Ends = tc.spend, tc.heading, tc.ends
			m := runningModel(t, s, tc.w)
			view := m.View()
			lines := strings.Split(ansi.Strip(view), "\n")[1 : 1+len(tc.want)]
			_, first, _ := strings.Cut(lines[0], "5 running")
			if got := append([]string{first}, lines[1:]...); !slices.Equal(got, tc.want) {
				t.Errorf("after the counts\n got %q\nwant %q", got, tc.want)
			}
			if tc.heading != "" && !strings.Contains(view, fg(theme.Waiting).Render(tc.heading)) {
				t.Errorf("%q is not in the Waiting colour", tc.heading)
			}
		})
	}
}

// The bar shows done, failed, skipped, running and queued in proportion,
// each its own glyph; with nothing planned there is no bar.
func TestProgressBar(t *testing.T) {
	p := &Progress{Planned: 47, Done: 37, Failed: 1, Skipped: 1, Running: 5, Queued: 3}
	if got := ansi.Strip(progressBar(p, 47)); got != strings.Repeat("█", 37)+"▓–"+strings.Repeat("▒", 5)+"░░░" {
		t.Errorf("bar %q", got)
	}
	if got := lipgloss.Width(progressBar(p, 13)); got != 13 {
		t.Errorf("bar of 13 is %d wide", got)
	}
	for _, tc := range []struct {
		p    Progress
		want string
	}{
		{Progress{Planned: 500, Done: 499, Failed: 1}, strings.Repeat("█", 19) + "▓"},
		{Progress{Planned: 500, Done: 300, Failed: 1, Skipped: 1, Running: 1, Queued: 197}, strings.Repeat("█", 9) + "▓–▒" + strings.Repeat("░", 8)},
	} {
		if got := ansi.Strip(progressBar(&tc.p, 20)); got != tc.want {
			t.Errorf("bar of %+v: %q, want %q", tc.p, got, tc.want)
		}
	}
	s := runningSnapshot()
	s.Progress.Planned = 0
	m := runningModel(t, s, 120)
	x, y := at(t, m.View(), "5 running")
	if z, ok := m.zoneAt(x, y); !ok || z.kind != zCount || x != 1+lipgloss.Width("37 of 0 done, ") {
		t.Errorf("no bar: 5 running drawn at %d, zone %+v %v", x, z, ok)
	}
}

// at is where text is drawn among the progress lines of a view: its row
// and its first column, in cells.
func at(t *testing.T, view, text string) (x, y int) {
	t.Helper()
	for y, l := range strings.Split(ansi.Strip(view), "\n")[1:4] {
		if before, _, ok := strings.Cut(l, text); ok {
			return lipgloss.Width(before), y + 1
		}
	}
	t.Fatalf("%q is not on the progress lines:\n%s", text, ansi.Strip(view))
	return 0, 0
}

func click(t *testing.T, m *Model, x, y int) {
	t.Helper()
	update(t, m, tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
}

// A click where a count of the progress lines is drawn filters as the
// matching card does at 200 columns: "37 of 47 done" as Done and
// "5 running" as Running; a second click shows all again.
func TestProgressCountsFilterAsTheCards(t *testing.T) {
	for _, w := range []int{60, 120} {
		for _, tc := range []struct{ card, text string }{
			{"card:Done", "37 of 47 done"},
			{"card:Running", "5 running"},
		} {
			t.Run(fmt.Sprintf("%d %s", w, tc.text), func(t *testing.T) {
				wide := runningModel(t, runningSnapshot(), 200)
				z, ok := wide.find(t, tc.card)
				if !ok {
					t.Fatalf("no %s at 200 columns", tc.card)
				}
				click(t, wide, z.x0, z.y0)
				want := ids(wide)

				m := runningModel(t, runningSnapshot(), w)
				x, y := at(t, m.View(), tc.text)
				click(t, m, x, y)
				if got := ids(m); got != want || len(m.visible()) == len(m.snap.Cells) {
					t.Errorf("%q shows %q, the card %q", tc.text, got, want)
				}
				x, y = at(t, m.View(), tc.text)
				click(t, m, x+lipgloss.Width(tc.text)-1, y)
				if len(m.visible()) != len(m.snap.Cells) {
					t.Errorf("a second click on %q did not show all: %q", tc.text, ids(m))
				}
			})
		}
	}
}

// Every count's zone lies on what it counts: within its line, on no
// separator.
func TestProgressZonesLieOnTheirText(t *testing.T) {
	for _, w := range []int{54, 60, 90, 120} {
		m := runningModel(t, runningSnapshot(), w)
		lines := strings.Split(ansi.Strip(m.View()), "\n")
		var got []string
		for _, z := range m.zones {
			if z.kind == zCount {
				got = append(got, ansi.Cut(lines[z.y0], z.x0, z.x1))
			}
		}
		if want := []string{"37 of 47 done", "5 running"}; !slices.Equal(got, want) {
			t.Errorf("%d columns: the counts' zones cover %q, want %q", w, got, want)
		}
	}
}

// Narrow, the header keeps the campaign's name whole: a note that does not
// fit beside it takes lines of its own under the header, its parts whole,
// and the progress lines follow.
func TestHeaderKeepsTheName(t *testing.T) {
	const note = "12 at once (cap 24) · acct1, acct3 halved after a rate limit"
	for _, tc := range []struct {
		w     int
		lines []string // under the header
	}{
		{80, []string{" " + note}},
		{60, []string{" 12 at once (cap 24)", " acct1, acct3 halved after a rate limit"}},
	} {
		t.Run(fmt.Sprint(tc.w), func(t *testing.T) {
			s := runningSnapshot()
			s.StateNote = note
			m := runningModel(t, s, tc.w)
			lines := strings.Split(ansi.Strip(m.View()), "\n")
			if !strings.HasPrefix(lines[0], " Campaign c1203") || !strings.Contains(lines[0], "● running") {
				t.Errorf("header %q lacks the name or the state", lines[0])
			}
			for i, want := range tc.lines {
				if lines[1+i] != want {
					t.Errorf("note line %d %q, want %q", i, lines[1+i], want)
				}
			}
			if next := lines[1+len(tc.lines)]; !strings.HasPrefix(next, " █") {
				t.Errorf("no progress lines under the note: %q", next)
			}
			for i, l := range lines {
				if lipgloss.Width(l) > tc.w-1 {
					t.Errorf("line %d is %d wide: %q", i, lipgloss.Width(l), l)
				}
			}
		})
	}
}

// The header says what holds a running campaign back, and keeps it whole
// when narrow: where it runs goes, a clause at a time.
func TestHeaderSaysWhatHoldsItBack(t *testing.T) {
	for _, tc := range []struct {
		note string
		held bool
		w    int
		want string
	}{
		{"paused, no new starts", true, 120, " Campaign c1203  pool science, 3 worker pods" + strings.Repeat(" ", 42) + "● running · paused, no new starts"},
		{"12 at once (cap 24, halved after a rate limit)", false, 90, " Campaign c1203  pool science  ● running · 12 at once (cap 24, halved after a rate limit)"},
		{"12 at once (cap 24, halved after a rate limit)", false, 80, " Campaign c1203      ● running · 12 at once (cap 24, halved after a rate limit)"},
	} {
		t.Run(fmt.Sprint(tc.w), func(t *testing.T) {
			s := runningSnapshot()
			s.StateNote, s.StateHeld = tc.note, tc.held
			m := runningModel(t, s, tc.w)
			if head := ansi.Strip(m.header()); head != tc.want {
				t.Errorf("header\n got %q\nwant %q", head, tc.want)
			}
		})
	}
}

// One count: the findings list's title and an ended
// campaign's summary count the findings from the same fold; the title
// says them with a comma and names the key that reads them.
func TestFindingsCountIsOneCount(t *testing.T) {
	if got, want := FindingsCount(runningSnapshot().Recent), "118 findings (6 withdrawn) · 4 ★"; got != want {
		t.Fatalf("FindingsCount %q, want %q", got, want)
	}
	m := runningModel(t, runningSnapshot(), 159)
	lines := strings.Split(ansi.Strip(m.View()), "\n")
	if want := " 118 findings (6 withdrawn), 4 flagged ★   Tab read"; !slices.Contains(lines, want) {
		t.Errorf("no list titled %q:\n%s", want, strings.Join(lines, "\n"))
	}
	if got := FindingsCount([]Item{{State: Done}}); got != "1 finding" {
		t.Errorf("one: %q", got)
	}
	if got := findingsHead([]Item{{State: Done}, {State: Found}}); got != "2 findings, 1 flagged ★" {
		t.Errorf("two, one flagged: %q", got)
	}
}
