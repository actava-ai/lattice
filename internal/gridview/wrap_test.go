package gridview

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// endedTidy is the approved layout's campaign once it has ended: one
// summary in place of the progress lines, its groups parted by dots.
func endedTidy() Snapshot {
	s := tidySnapshot()
	s.State, s.Now, s.Progress, s.Where = "finished", false, nil, "pool science"
	s.Summary = "finished 16:20 after 2 h 05 min · 45 of 47 units done (2 without a result, 2 recovered), 1 failed, 1 skipped · $71.30 of $150.00 ($1.58 a unit) · 12 findings · 2 ★"
	return s
}

// An ended campaign's summary keeps the dots between its groups and is
// never cut: a pane too narrow for it on one line wraps it at those dots
// onto as many lines as it needs, the findings and their flagged count
// one group; a group wider than the pane wraps at its commas, then at its
// spaces, never between a number and the word it counts. The rows it
// takes come out of the map, not off the screen.
func TestEndedSummaryWrapsAtItsGroups(t *testing.T) {
	const (
		when  = "finished 16:20 after 2 h 05 min"
		units = "45 of 47 units done (2 without a result, 2 recovered), 1 failed, 1 skipped"
		money = "$71.30 of $150.00 ($1.58 a unit)"
		found = "12 findings · 2 ★"
	)
	for _, tc := range []struct {
		w    int
		want []string
	}{
		{200, []string{" " + when + " · " + units + " · " + money + " · " + found}},
		{120, []string{" " + when + " · " + units, " " + money + " · " + found}},
		{90, []string{" " + when, " " + units, " " + money + " · " + found}},
		{64, []string{" " + when, " 45 of 47 units done (2 without a result, 2 recovered),", " 1 failed, 1 skipped", " " + money + " · " + found}},
		{60, []string{" " + when, " 45 of 47 units done (2 without a result, 2 recovered),", " 1 failed, 1 skipped", " " + money + " · " + found}},
		{54, []string{" " + when, " 45 of 47 units done (2 without a result,", " 2 recovered), 1 failed, 1 skipped", " " + money + " · " + found}},
		{40, []string{" " + when, " 45 of 47 units done (2 without a", " result, 2 recovered), 1 failed,", " 1 skipped", " " + money, " " + found}},
	} {
		t.Run(fmt.Sprint(tc.w), func(t *testing.T) {
			m := tidyModel(t, endedTidy(), tc.w)
			rows := strings.Split(ansi.Strip(m.View()), "\n")
			if got := rows[1 : 1+len(tc.want)]; !slices.Equal(got, tc.want) || m.statRows() != len(tc.want) {
				t.Errorf("summary (%d rows counted)\n got %q\nwant %q", m.statRows(), got, tc.want)
			}
			if next := rows[1+len(tc.want)]; !strings.HasPrefix(next, " accounts  ") {
				t.Errorf("the accounts line does not follow the summary: %q", next)
			}
			if len(rows) != 30 || !strings.HasSuffix(rows[29], "? keys · q leave grid") {
				t.Errorf("the view is %d rows on 30, its last %q", len(rows), rows[len(rows)-1])
			}
			for i, r := range rows[:2+len(tc.want)] {
				if lipgloss.Width(r) > tc.w-1 || strings.Contains(r, "…") {
					t.Errorf("row %d is %d wide on %d columns, or cut: %q", i, lipgloss.Width(r), tc.w, r)
				}
			}
		})
	}
}

// A view that says its numbers in words as well as in cards (the home
// view) shows the cards only at 160 columns or more and only when none
// would cut its label or value; else the words stand, commas between
// them, wrapped at the commas: a fact is never split over two lines.
func TestFactsStandInForCardsThatWouldBeCut(t *testing.T) {
	s := Snapshot{Title: "This session · since 14:00", State: "running", Noun: "campaign", Taken: time.Now(),
		Cells: []Cell{{ID: "c1203", State: Working}},
		Stats: []Stat{{Label: "Campaigns", Value: "3"}, {Label: "Running", Value: "1"}, {Label: "Agents working", Value: "5"}, {Label: "Units queued", Value: "3"}, {Label: "Spend running", Value: "$71.30"}, {Label: "Spent", Value: "$120.40"}},
		Facts: []string{"3 campaigns", "1 running", "5 agents working", "3 units queued", "$71.30 spent by those running", "$120.40 spent in all"}}
	long := s
	long.Stats = slices.Clone(s.Stats)
	long.Stats[5].Value = strings.Repeat("$120.40 ", 20)
	const one = " 3 campaigns, 1 running, 5 agents working, 3 units queued, $71.30 spent by those running, $120.40 spent in all"
	for _, tc := range []struct {
		name string
		snap Snapshot
		w    int
		want []string // nil: the cards
	}{
		{"54 columns", s, 54, []string{" 3 campaigns, 1 running, 5 agents working", " 3 units queued, $71.30 spent by those running", " $120.40 spent in all"}},
		{"64 columns", s, 64, []string{" 3 campaigns, 1 running, 5 agents working, 3 units queued", " $71.30 spent by those running, $120.40 spent in all"}},
		{"120 columns", s, 120, []string{one}},
		{"159 columns", s, 159, []string{one}},
		{"160 columns: the cards", s, 160, nil},
		{"a value too long for its card", long, 200, []string{" 3 campaigns, 1 running, 5 agents working, 3 units queued, $71.30 spent by those running, $120.40 spent in all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := sizedModel(t, tc.snap, tc.w, 24)
			rows := strings.Split(ansi.Strip(m.View()), "\n")
			top := strings.Join(rows[:6], "\n")
			if tc.want == nil {
				if !strings.Contains(rows[2], "│ Campaigns") || !strings.Contains(rows[2], "│ Spent") || strings.Contains(top, "…") || strings.Contains(top, "3 campaigns") {
					t.Errorf("at %d columns the cards do not stand whole:\n%s", tc.w, top)
				}
				return
			}
			if got := rows[1 : 1+len(tc.want)]; !slices.Equal(got, tc.want) || m.statRows() != len(tc.want) {
				t.Errorf("facts (%d rows counted)\n got %q\nwant %q", m.statRows(), got, tc.want)
			}
			if strings.Contains(top, "│") || strings.Contains(top, "…") {
				t.Errorf("a card, or a cut, in\n%s", top)
			}
			if len(rows) != 24 {
				t.Errorf("the view is %d rows on 24", len(rows))
			}
		})
	}
}

// A view's one-line note (an empty home's) wraps at its words on a pane
// too narrow for it, and is never cut.
func TestNoteWraps(t *testing.T) {
	s := Snapshot{Title: "This session · since 14:00", State: "idle", Noun: "campaign", Taken: time.Now(), Note: "No campaigns yet: ask Claude on the left to start one."}
	for w, want := range map[int][]string{
		80: {" No campaigns yet: ask Claude on the left to start one."},
		54: {" No campaigns yet: ask Claude on the left to start", " one."},
	} {
		m := sizedModel(t, s, w, 24)
		rows := strings.Split(ansi.Strip(m.View()), "\n")
		if got := rows[1 : 1+len(want)]; !slices.Equal(got, want) || m.statRows() != len(want) || len(rows) != 24 {
			t.Errorf("at %d columns the note is %q (%d rows counted, %d rows in all), want %q", w, got, m.statRows(), len(rows), want)
		}
	}
}
