package gridview

import (
	"errors"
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

// A unit past its time limit shows how long it has run in place of its
// state's word, in tiles and in rows; the legend still counts it as
// working.
func TestOvertimeCellShowsItsTime(t *testing.T) {
	for _, tc := range []struct {
		name string
		n    int // units: 3 make tiles, 99 make rows
		w, h int
	}{
		{"tiles", 3, 120, 40},
		{"rows", 99, 125, 69},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Snapshot{Title: "Campaign c3", State: "running"}
			for i := range tc.n {
				s.Cells = append(s.Cells, Cell{ID: fmt.Sprintf("u-%03d", i+1), State: Working})
			}
			s.Cells[0].Ran, s.Cells[0].Limit, s.Cells[0].Over = "2h03m", "2h", true
			src := &fakeSource{snap: s}
			m := New(t.Context(), src)
			update(t, m, tea.WindowSizeMsg{Width: tc.w, Height: tc.h}, snapMsg{s: src.snap})
			send(t, m, "down", "up") // rows say it on the focus line, which shows once the cursor has moved
			out := ansi.Strip(m.View())
			if !strings.Contains(out, "2h03m") {
				t.Errorf("no overtime shown:\n%s", out)
			}
			if !strings.Contains(out, Count(tc.n)+" working") {
				t.Errorf("legend does not count every unit working:\n%s", out)
			}
		})
	}
}

// A running campaign's rules are no longer in its title at any width: the
// Keys page lists them (keys_test.go).
func TestHeaderLeavesTheRulesOut(t *testing.T) {
	rules := []string{"units overtime at 2h", "stopped at 3h", "pauses when reflect-* fails"}
	for _, w := range []int{60, 160, 240} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			s := runningSnapshot()
			s.Rules = rules
			m := runningModel(t, s, w)
			out := ansi.Strip(m.View())
			head, _, _ := strings.Cut(out, "\n")
			if !strings.HasPrefix(head, " Campaign c1203  pool science") || lipgloss.Width(head) > w-1 {
				t.Errorf("header %q at %d", head, w)
			}
			for _, r := range rules {
				if strings.Contains(out, r) {
					t.Errorf("the rule %q is on the campaign view at %d columns:\n%s", r, w, head)
				}
			}
		})
	}
}

// staleSource is a campaign's view that lost its connection: it counts
// how often r asked it to reconnect.
type staleSource struct {
	fakeSource
	asked int
}

func (s *staleSource) Reconnect() { s.asked++ }

// A view that could not reconnect says so under the title, and r asks the
// source to try again; a view that is not stale has neither the line nor
// the ask. The line is never cut through a word: a pane too narrow for it
// says it shorter, and one too narrow for that wraps it at its words.
func TestHeaderSaysAStaleView(t *testing.T) {
	const (
		note  = " this view could not reconnect: cells are as last read, r tries again"
		short = " view not reconnected, r tries again"
	)
	for _, tc := range []struct {
		name  string
		stale bool
		w     int
		lines []string
	}{
		{"stale", true, 140, []string{note}},
		{"stale, 71 columns", true, 71, []string{note}},
		{"stale, just fitting", true, 70, []string{note}},
		{"stale, a column short", true, 69, []string{short}},
		{"stale, 60 columns", true, 60, []string{short}},
		{"stale, 54 columns", true, 54, []string{short}},
		{"stale, the short form just fitting", true, 37, []string{short}},
		{"stale, a column under the short form: wrapped", true, 36, []string{" view not reconnected, r tries", " again"}},
		{"stale, narrower still", true, 30, []string{" view not reconnected, r", " tries again"}},
		{"live", false, 140, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := runningSnapshot()
			s.Stale = tc.stale
			src := &staleSource{fakeSource: fakeSource{snap: s}}
			m := New(t.Context(), src)
			update(t, m, tea.WindowSizeMsg{Width: tc.w, Height: 40}, snapMsg{s: s})
			rows := strings.Split(ansi.Strip(m.View()), "\n")
			if strings.Contains(rows[0], "updated") {
				t.Errorf("header %q says the snapshot's age", rows[0])
			}
			if got := rows[1 : 1+len(tc.lines)]; !slices.Equal(got, tc.lines) || m.headerRows() != 1+len(tc.lines) {
				t.Errorf("under the title %q (%d header rows), want %q", got, m.headerRows(), tc.lines)
			}
			if next := rows[1+len(tc.lines)]; !strings.Contains(next, "37 of 47 done") {
				t.Errorf("the progress lines do not follow: %q", next)
			}
			for i, r := range rows[:1+len(tc.lines)] {
				if lipgloss.Width(r) > tc.w-1 || strings.Contains(r, "…") {
					t.Errorf("header row %d is %d wide on %d columns, or cut: %q", i, lipgloss.Width(r), tc.w, r)
				}
			}
			if !tc.stale && strings.Contains(strings.Join(rows, "\n"), "reconnect") {
				t.Errorf("a live view says it is stale:\n%s", strings.Join(rows[:3], "\n"))
			}
			if len(rows) != 40 {
				t.Errorf("the view is %d rows on 40", len(rows))
			}
			send(t, m, "r")
			if want := map[bool]int{true: 1, false: 0}[tc.stale]; src.asked != want {
				t.Errorf("r asked for a reconnect %d times, want %d", src.asked, want)
			}
		})
	}
}

// quickSource refreshes every 3 seconds, as a campaign's view does.
type quickSource struct{ fakeSource }

func (q *quickSource) Every() time.Duration { return 3 * time.Second }

// The header says how old the snapshot is only once it is older than three
// refresh periods, in plain words; the reason the last refresh failed
// takes its place, in the Error colour; an ended campaign and a stale view
// say neither. A view that is behind says so as long as it can: narrow,
// where the campaign runs gives way first, a clause at a time, and only
// then the age.
func TestHeaderSaysItsAgeOnlyWhenOld(t *testing.T) {
	for _, tc := range []struct {
		name  string
		age   time.Duration
		err   error
		ended bool
		w     int
		want  string // the whole header line
	}{
		{"fresh", 0, nil, false, 90, spread(" Campaign c1203  pool science, 3 worker pods", "● running", 90)},
		{"three periods", 9 * time.Second, nil, false, 90, spread(" Campaign c1203  pool science, 3 worker pods", "● running", 90)},
		{"14 seconds", 14 * time.Second, nil, false, 90, spread(" Campaign c1203  pool science, 3 worker pods", "● running  updated 14s ago", 90)},
		{"14 seconds, 72 columns", 14 * time.Second, nil, false, 72, spread(" Campaign c1203  pool science, 3 worker pods", "● running  updated 14s ago", 72)},
		{"14 seconds, 71 columns: a clause goes, not the age", 14 * time.Second, nil, false, 71, spread(" Campaign c1203  pool science", "● running  updated 14s ago", 71)},
		{"14 seconds, 60 columns", 14 * time.Second, nil, false, 60, spread(" Campaign c1203  pool science", "● running  updated 14s ago", 60)},
		{"14 seconds, 54 columns: the name and the age", 14 * time.Second, nil, false, 54, spread(" Campaign c1203", "● running  updated 14s ago", 54)},
		{"14 seconds, 42 columns: then the age goes", 14 * time.Second, nil, false, 42, spread(" Campaign c1203", "● running", 42)},
		{"minutes", 3*time.Minute + 20*time.Second, nil, false, 90, spread(" Campaign c1203  pool science, 3 worker pods", "● running  updated 3 min ago", 90)},
		{"hours", 4 * time.Hour, nil, false, 90, spread(" Campaign c1203  pool science, 3 worker pods", "● running  updated 4 h ago", 90)},
		{"an hour, ended", time.Hour, nil, true, 90, spread(" Campaign c1203  pool science, 3 worker pods", "■ finished", 90)},
		{"the refresh failed", 0, errors.New("log: no such file"), false, 90, spread(" Campaign c1203  pool science, 3 worker pods", "● running  log: no such file", 90)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := runningSnapshot()
			s.Taken = quotaAt.Add(-tc.age)
			if tc.ended {
				s.State, s.Summary, s.Progress = "finished", "finished 16:00", nil
			}
			m := New(t.Context(), &quickSource{fakeSource{snap: s}})
			m.now = func() time.Time { return quotaAt } // a fixed clock: the age is exact however slow the run
			update(t, m, tea.WindowSizeMsg{Width: tc.w, Height: 40}, snapMsg{s: s})
			m.err = tc.err
			head := m.header()
			if plain := ansi.Strip(head); plain != tc.want {
				t.Errorf("header\n got %q\nwant %q", plain, tc.want)
			}
			if tc.err != nil && !strings.Contains(head, fg(theme.Error).Render("  "+tc.err.Error())) {
				t.Errorf("the failure is not in the Error colour: %q", head)
			}
		})
	}
}
