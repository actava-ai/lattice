package gridview

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// endedSnapshot is a finished campaign: 30 findings, every third flagged,
// a summary line in place of the cards, and a report.
func endedSnapshot() Snapshot {
	s := Snapshot{Title: "Campaign done", State: "finished", Summary: "finished 12:28 · ran 16 min · 30/30 done · 0 failed · $3.00",
		Report: "NVDA median 150, P(up) 49%", Stats: []Stat{{Label: "Units planned", Value: "30"}}}
	for i := range 30 {
		id := fmt.Sprintf("u-%03d", i+1)
		st := Done
		if i%3 == 0 {
			st = Found
		}
		s.Cells = append(s.Cells, Cell{ID: id, State: st, Line: "line of " + id})
		s.Recent = append(s.Recent, Item{Unit: id, State: st, Text: "finding of " + id})
	}
	return s
}

type reportSource struct {
	fakeSource
	text string
}

func (r *reportSource) Report(context.Context) (string, error) { return r.text, nil }

func send(t *testing.T, m *Model, keys ...string) {
	t.Helper()
	for _, k := range keys {
		_, cmd := m.key(k)
		if cmd != nil {
			update(t, m, cmd())
		}
	}
}

// An ended campaign: one summary line, no cards and no "updated" clock;
// the report's title on one line with R to read it, and the short help
// bar.
func TestEndedCampaignHasASummaryLineAndItsReport(t *testing.T) {
	src := &fakeSource{snap: endedSnapshot()}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
	out := ansi.Strip(m.View())
	for _, want := range []string{"ran 16 min · 30/30 done", "▤ NVDA median 150", "R report", "30 findings, 10 flagged ★   Tab read", "Enter open · n next ✖ ★ ● · ? keys · q quit"} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q:\n%s", want, out)
		}
	}
	// The keys that left the bar for the Keys page.
	for _, not := range []string{"│ Done", "updated", "R read", "tab findings", "f flagged only", "/ search", "r refresh", "←↑↓→"} {
		if strings.Contains(out, not) {
			t.Errorf("an ended campaign shows %q:\n%s", not, out)
		}
	}
	if n := len(strings.Split(out, "\n")); n > 40 {
		t.Errorf("view is %d rows on a 40-row screen", n)
	}
}

// tab moves into the findings, the arrows scroll past what fits, ⏎ opens
// the selected one's unit (and puts the grid's cursor on it), esc leaves.
func TestBrowseTheFindings(t *testing.T) {
	src := &fakeSource{snap: endedSnapshot()}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: src.snap})
	if strings.Contains(ansi.Strip(m.View()), "finding of u-030") {
		t.Fatal("all 30 findings fit a 30-row screen: the test needs a list longer than the screen")
	}
	send(t, m, "tab")
	if !m.inList || !strings.Contains(ansi.Strip(m.View()), " Esc back · Enter ") { // the way back, said short at 120 columns
		t.Fatalf("tab: inList %v", m.inList)
	}
	send(t, m, "G")
	if out := ansi.Strip(m.View()); m.listSel != 29 || !strings.Contains(out, "finding of u-030") {
		t.Errorf("G: selected %d, the last finding on screen %v", m.listSel, strings.Contains(out, "finding of u-030"))
	}
	send(t, m, "up", "up", "enter")
	if m.detailFor != "u-028" || m.cursor != 27 {
		t.Errorf("enter on the 28th finding: opened %q, cursor %d; want u-028 and 27", m.detailFor, m.cursor)
	}
	send(t, m, "esc", "esc")
	if m.detail != nil || m.inList {
		t.Errorf("esc, esc: detail %v, inList %v; want both closed", m.detail != nil, m.inList)
	}
}

// f keeps only the flagged findings; / searches unit and text as it is
// typed, takes q as a letter, and esc clears it.
func TestFilterAndSearchTheFindings(t *testing.T) {
	src := &fakeSource{snap: endedSnapshot()}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}, snapMsg{s: src.snap})
	send(t, m, "f")
	if got := m.findings(); len(got) != 10 || !strings.Contains(ansi.Strip(m.View()), "Findings (10 of 30 · ★ flagged)") {
		t.Errorf("f: %d findings, title %q", len(got), ansi.Strip(m.findingsTitle(len(got))))
	}
	send(t, m, "f", "/", "u", "-", "0", "2", "q")
	if m.query != "u-02q" || !m.typing {
		t.Fatalf("typing: query %q, typing %v; q must be a letter here, not quit", m.query, m.typing)
	}
	send(t, m, "backspace", "enter")
	if got := m.findings(); len(got) != 10 || m.typing {
		t.Errorf("/u-02: %d findings (want u-020…u-029), still typing %v", len(got), m.typing)
	}
	if !strings.Contains(ansi.Strip(m.View()), "Findings (10 of 30 · /u-02)") {
		t.Errorf("title does not show the search:\n%s", ansi.Strip(m.View()))
	}
	send(t, m, "/", "esc")
	if m.query != "" || len(m.findings()) != 30 {
		t.Errorf("esc: query %q, %d findings", m.query, len(m.findings()))
	}
}

// R reads the report full screen; space pages, esc comes back.
func TestReadTheReport(t *testing.T) {
	var text strings.Builder
	text.WriteString("# The report\n\n")
	for i := range 100 {
		fmt.Fprintf(&text, "line %d of the report\n", i+1)
	}
	src := &reportSource{fakeSource{snap: endedSnapshot()}, text.String()}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 100, Height: 30}, snapMsg{s: src.snap})
	send(t, m, "R")
	out := ansi.Strip(m.View())
	if m.reader == nil || !strings.Contains(out, "Report · Campaign done") || !strings.Contains(out, "line 1 of the report") || strings.Contains(out, "line 40 of") {
		t.Fatalf("R:\n%s", out)
	}
	if n := len(strings.Split(out, "\n")); n != 30 {
		t.Errorf("reader is %d rows on a 30-row screen", n)
	}
	send(t, m, " ")
	if out := ansi.Strip(m.View()); !strings.Contains(out, "line 40 of") || strings.Contains(out, "line 1 of the report") {
		t.Errorf("space did not page:\n%s", out)
	}
	send(t, m, "G")
	if !strings.Contains(ansi.Strip(m.View()), "line 100 of") {
		t.Error("G did not go to the end")
	}
	send(t, m, "q")
	if m.reader != nil {
		t.Error("q in the reader did not close it")
	}
}

// Units on this laptop carry ⌂ beside their name in rows and lists, and
// the legend counts them; a campaign all on Modal shows no mark column.
func TestLocalUnitsAreMarked(t *testing.T) {
	snap := deepSnapshot()
	for i := range 3 {
		snap.Cells[i].Local = true
	}
	snap.Recent = append(snap.Recent, Item{Unit: snap.Cells[0].ID, State: Done, Text: "found here", Local: true})
	src := &fakeSource{snap: snap}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 125, Height: 69}, snapMsg{s: src.snap})
	send(t, m, "down", "up") // the focus line shows once the cursor has moved
	out := ansi.Strip(m.View())
	for _, want := range []string{"⌂ant-news-001", " ant-news-004", "⌂ 3 local", "▸ ★ ⌂ant-news-001"} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q:\n%s", want, out)
		}
	}
	if strings.Count(out, LocalMark) < 5 { // 3 cells, the legend, the focus line
		t.Errorf("%d marks, want the 3 local cells, the legend and the focus line", strings.Count(out, LocalMark))
	}
	remote := &fakeSource{snap: deepSnapshot()}
	m = New(t.Context(), remote)
	update(t, m, tea.WindowSizeMsg{Width: 125, Height: 69}, snapMsg{s: remote.snap})
	if out := ansi.Strip(m.View()); strings.Contains(out, LocalMark) || strings.Contains(out, "■  ant") || strings.Contains(out, "★  ant") {
		t.Error("a campaign all on Modal shows a mark or its column")
	}
}

// Two states that share a word are each counted once in the legend.
func TestLegendCountsASharedWordOncePerState(t *testing.T) {
	src := &fakeSource{snap: Snapshot{Cells: []Cell{{ID: "a", State: Done, Word: "finished"}, {ID: "b", State: Recovered, Word: "finished"}, {ID: "c", State: Done, Word: "finished"}}}}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 100, Height: 20}, snapMsg{s: src.snap})
	if l := ansi.Strip(m.legend(0)); strings.Count(l, "2 finished") != 1 || strings.Count(l, "1 finished") != 1 {
		t.Errorf("legend %q: want 2 finished (done) and 1 finished (recovered), each once", l)
	}
}

// causesSnapshot is a campaign whose Failed list has a line for each of
// causes failures, and last one line for two units that ended without a
// result.
func causesSnapshot(causes int) Snapshot {
	s := Snapshot{Title: "Campaign c1", State: "finished", AlertsTitle: "Failed or no result"}
	for i := range causes {
		id := fmt.Sprintf("f-%02d", i+1)
		s.Cells = append(s.Cells, Cell{ID: id, State: Failed})
		s.Alerts = append(s.Alerts, Item{Unit: id, State: Failed, Text: fmt.Sprintf("failed after 2 attempts: cause %d", i+1)})
	}
	s.Cells = append(s.Cells, Cell{ID: "h-01", State: Hollow}, Cell{ID: "h-02", State: Hollow})
	s.Alerts = append(s.Alerts, Item{Unit: "h-01", State: Hollow, Text: "ended without a result", Units: []string{"h-01", "h-02"}, Group: "hollow"})
	return s
}

// The line for the units that ended without a result is always the last
// the Failed list draws: six rows hold five causes and it, and spare rows
// go to more causes above it.
func TestAlertLinesKeepTheNoResultLine(t *testing.T) {
	for _, tc := range []struct {
		name   string
		causes int
		hollow bool
		spare  int
		want   []int
	}{
		{"all fit", 5, true, 0, []int{0, 1, 2, 3, 4, 5}},
		{"six causes: five and the no-result line", 6, true, 0, []int{0, 1, 2, 3, 4, 6}},
		{"nine causes", 9, true, 0, []int{0, 1, 2, 3, 4, 9}},
		{"spare rows go to causes", 9, true, 2, []int{0, 1, 2, 3, 4, 5, 6, 9}},
		{"more spare than lines", 6, true, 5, []int{0, 1, 2, 3, 4, 5, 6}},
		{"the grid's lines took rows", 6, true, -3, []int{0, 1, 2, 3, 4, 6}},
		{"no such line: the first six", 9, false, 0, []int{0, 1, 2, 3, 4, 5}},
	} {
		s := causesSnapshot(tc.causes)
		if !tc.hollow {
			s.Alerts = s.Alerts[:tc.causes]
		}
		m := &Model{snap: s}
		if got := m.alertLines(tc.spare); !slices.Equal(got, tc.want) {
			t.Errorf("%s: lines %v, want %v", tc.name, got, tc.want)
		}
	}
}

// alertsDrawn are the Failed list's lines as the screen shows them.
func alertsDrawn(m *Model) []string {
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	var drawn []string
	for _, z := range m.zones {
		if z.kind == zAlert {
			drawn = append(drawn, strings.TrimSpace(rows[z.y0]))
		}
	}
	return drawn
}

// On screen the no-result line is drawn last though seven causes come
// before it in the list, and the keys 1–6 open the lines as numbered:
// with six rows 6 is the no-result line, not the sixth cause. With a
// spare row a sixth cause is drawn above it without a number, and 6 is
// still the no-result line, so the keyboard can always select its group.
func TestNumberKeysFollowTheLinesDrawn(t *testing.T) {
	const noResult = "□ h-01 +1"
	s := causesSnapshot(7)
	for i := range 400 { // enough units that the map leaves the lists little room
		s.Cells = append(s.Cells, Cell{ID: fmt.Sprintf("d-%03d", i+1), State: Done})
	}
	m := sizedModel(t, s, 100, 17)
	drawn := alertsDrawn(m)
	if len(drawn) != 6 || !strings.HasPrefix(drawn[4], "5 ✖ f-05") || !strings.HasPrefix(drawn[5], "6 "+noResult) || !strings.HasSuffix(drawn[5], "2 units ended without a result") {
		t.Fatalf("the Failed list draws\n%s", strings.Join(drawn, "\n"))
	}
	send(t, m, "6")
	if got := ids(m); got != "h-01 h-02" || m.detailFor != "" {
		t.Errorf("6 shows %q (open %q), want the units without a result", got, m.detailFor)
	}
	send(t, m, "esc", "5")
	if m.detailFor != "f-05" {
		t.Errorf("5 opened %q, want f-05", m.detailFor)
	}
	// Before a frame is drawn for a new snapshot the keys go by the list
	// with no spare rows.
	update(t, m, snapMsg{s: s})
	send(t, m, "esc", "6")
	if got := ids(m); got != "h-01 h-02" {
		t.Errorf("6 after a refresh shows %q", got)
	}

	m = sizedModel(t, s, 100, 19) // one spare row: a sixth cause, the no-result line after it
	drawn = alertsDrawn(m)
	if len(drawn) != 7 || !strings.HasPrefix(drawn[4], "5 ✖ f-05") || !strings.HasPrefix(drawn[5], "✖ f-06") || !strings.HasPrefix(drawn[6], "6 "+noResult) {
		t.Fatalf("with a spare row the Failed list draws\n%s", strings.Join(drawn, "\n"))
	}
	send(t, m, "6")
	if got := ids(m); got != "h-01 h-02" || m.detailFor != "" {
		t.Errorf("6 with a spare row shows %q (open %q), want the units without a result", got, m.detailFor)
	}

	causes := causesSnapshot(8) // no such line: the first six keep their keys
	causes.Alerts = causes.Alerts[:8]
	m = &Model{snap: causes}
	if got := m.alertKeys(m.alertLines(4)); !slices.Equal(got, []int{0, 1, 2, 3, 4, 5}) {
		t.Errorf("keys without a no-result line: %v", got)
	}
}
