package gridview

// The dashboard reads as one designed thing: one border style, a
// true header state, a Keys page and help bars that list only what works,
// one spelling per key, nothing cut without "…".

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// localSnapshot is the local agents as the grid shows them: no findings,
// no report, no accounts, two lines in the list under the map.
func localSnapshot() Snapshot {
	s := Snapshot{Title: "Local agents · 4 on this machine", Noun: "agent", AlertsTitle: "Waiting or stuck", State: PulseError, Count: 1}
	for _, c := range []Cell{{ID: "e2e-flaky", State: Failed}, {ID: "api-auth", State: Waiting}, {ID: "infra-dns", State: Working}, {ID: "docs", State: Idle}} {
		c.Agent, c.Live, c.Line = c.ID, true, c.ID+"'s last line"
		s.Cells = append(s.Cells, c)
	}
	s.Alerts = []Item{{Unit: "e2e-flaky", State: Failed, Text: "error: go test failed"}, {Unit: "api-auth", State: Waiting, Text: "waiting: Approve? [y/n]"}}
	return s
}

// No box in any frame has a rounded corner: tiles, cards and the strip are
// square, the cursor's tile a heavier square.
func TestNoRoundedCornerInAnyFrame(t *testing.T) {
	ended := endedSnapshot()
	ended.Cells = ended.Cells[:4]
	frames := map[string]*Model{"local agents": sizedModel(t, localSnapshot(), 120, 40), "an ended campaign": sizedModel(t, ended, 140, 40)}
	for _, w := range []int{54, 80, 120, 200} {
		frames[fmt.Sprint("a campaign at ", w)] = tidyModel(t, tidySnapshot(), w)
	}
	for name, m := range frames {
		out := ansi.Strip(m.View())
		if strings.ContainsAny(out, "╭╮╰╯") {
			t.Errorf("%s has a rounded corner:\n%s", name, out)
		}
		if !strings.ContainsAny(out, "┌┏") {
			t.Errorf("%s draws no box at all:\n%s", name, out)
		}
	}
}

// The header of a view of many things says its most urgent state, glyph,
// count and word, as the legend does; idle has no count.
func TestHeaderSaysTheMostUrgentState(t *testing.T) {
	for _, tc := range []struct {
		errs, waiting, stuck, working int
		want                          string
	}{
		{1, 2, 1, 3, "✖ 1 error"},
		{2, 0, 0, 0, "✖ 2 errors"},
		{0, 2, 1, 3, "● 2 waiting"},
		{0, 0, 1, 3, "⧗ 1 stuck"},
		{0, 0, 0, 3, "► 3 working"},
		{0, 0, 0, 0, "○ idle"},
	} {
		s := Snapshot{Title: "This session · since 14:12"}
		s.State, s.Count = Pulse(tc.errs, tc.waiting, tc.stuck, tc.working)
		m := sizedModel(t, s, 80, 20)
		head := ansi.Strip(strings.Split(m.View(), "\n")[0])
		if !strings.HasSuffix(head, " "+tc.want) || !strings.HasPrefix(head, " This session · since 14:12 ") {
			t.Errorf("%d %d %d %d: header %q, want the state %q", tc.errs, tc.waiting, tc.stuck, tc.working, head, tc.want)
		}
	}
}

// A narrow header drops the title's parts from the end, whole, before it
// cuts anything, and the state always stays.
func TestHeaderDropsTheClockBeforeItCuts(t *testing.T) {
	s := Snapshot{Title: "This session · since 14:12", State: PulseError, Count: 1}
	for _, tc := range []struct {
		w     int
		title string
	}{
		{60, " This session · since 14:12"},
		{38, " This session · since 14:12"},
		{37, " This session"},
		{24, " This session"},
		{20, " This se…"},
	} {
		head := ansi.Strip(strings.Split(sizedModel(t, s, tc.w, 20).View(), "\n")[0])
		if !strings.HasPrefix(head, tc.title+" ") || !strings.HasSuffix(head, "✖ 1 error") {
			t.Errorf("at %d columns the header is %q, want %q and the state", tc.w, head, tc.title)
		}
	}
}

// ? lists only the keys that work in the view it was opened from: the local
// agents have no findings, report, accounts or units to run again, and two
// numbered lines; a pool's agents have findings, none yet or some.
func TestKeysPageListsOnlyWhatWorks(t *testing.T) {
	pool := localSnapshot()
	pool.Title, pool.Findings = "Pool demo · 2 sandboxes", true
	poolEmpty := pool
	pool.Recent = []Item{{Unit: "docs", State: Found, Text: "a finding"}}
	for _, tc := range []struct {
		name       string
		snap       Snapshot
		want, gone []string
	}{
		{"the local agents", localSnapshot(), []string{"Enter ", "n ", "1-2 ", "r ", "g ", "? ", "q or Ctrl-C"},
			[]string{"t ", "f ", "/ ", "R ", "A ", "Tab ", "Esc ", "1-6", "1 to"}},
		{"a pool with findings", pool, []string{"Enter ", "1-2 ", "Tab ", "f ", "/ ", "g "}, []string{"t ", "R ", "A "}},
		{"a pool with none yet", poolEmpty, []string{"Tab ", "f ", "/ "}, []string{"t ", "R "}},
		{"an empty home", homeSnap(nil), []string{"A ", "g ", "? "}, []string{"/ ", "e ", "f ", "Tab ", "t ", "R "}},
		{"a home", homeSnap(threeSites()), []string{"Enter ", "n ", "/ ", "A "}, []string{"e ", "f ", "t ", "R "}},
	} {
		m := sizedModel(t, tc.snap, 80, 40)
		m.View()
		send(t, m, "?")
		page := ansi.Strip(m.View())
		for _, want := range tc.want {
			if !strings.Contains(page, "  "+want) {
				t.Errorf("%s: the Keys page lacks %q:\n%s", tc.name, want, page)
			}
		}
		for _, gone := range tc.gone {
			if strings.Contains(page, "  "+gone) {
				t.Errorf("%s: the Keys page lists %q, which does nothing here:\n%s", tc.name, gone, page)
			}
		}
	}
}

// A key that does nothing here says so on the help bar, before ? keys,
// until a tick at least flashFor later.
func TestAKeyThatDoesNothingSaysSo(t *testing.T) {
	m := sizedModel(t, localSnapshot(), 120, 40)
	now := time.Date(2026, 12, 8, 14, 12, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	for _, tc := range []struct{ key, says string }{{"R", "R: no report here"}, {"tab", "Tab: no list to read here"}, {"A", "A: no accounts here"}, {"t", "t: nothing here runs again"}} {
		send(t, m, tc.key)
		if bar := lastRow(m.View()); !strings.HasPrefix(bar, tc.says+" · ") || !strings.Contains(bar, "? keys") || m.reader != nil || m.inList || m.acctOpen {
			t.Errorf("%s: the help bar is %q, want %q then ? keys, and nothing opened", tc.key, bar, tc.says)
		}
	}
	narrow := sizedModel(t, localSnapshot(), 32, 24)           // the dashboard at 80x24
	narrow.onQuit = func(context.Context) error { return nil } // in the grid: "q leave grid"
	send(t, narrow, "R")
	if bar := lastRow(narrow.View()); bar != "R: no report here · ? keys" {
		t.Errorf("at 32 columns the flash's bar is %q, want ? keys after it", bar)
	}
	tick := func() { m.Update(tickMsg{from: m}) } // what the tick asks for next is not run: it waits an hour
	tick()
	if m.note == "" {
		t.Error("a tick right away took the flash away")
	}
	now = now.Add(flashFor)
	tick()
	if m.note != "" {
		t.Errorf("a tick %s later left %q", flashFor, m.note)
	}
	m.note = "attached to docs" // not a flash: the tick leaves it
	tick()
	if m.note == "" {
		t.Error("the tick took away a note that was not a flash")
	}
}

// notKeys are spellings of keys the dashboard no longer uses: one name a
// key everywhere.
var notKeys = []string{"⏎", "esc", "tab", "ctrl+c", "^C", "pgdn", "pgup", "space", "⌥", "M-", "Alt+", "h j k l", "k j", " to 6", "up/down", "enter", "home", "end"}

// Every help bar and every key column of every Keys page names its keys
// one way.
func TestKeysAreNamedOneWay(t *testing.T) {
	check := func(where, keys string) {
		for _, bad := range notKeys {
			if strings.Contains(keys, bad) {
				t.Errorf("%s names a key %q: %q", where, bad, keys)
			}
		}
	}
	for name, tc := range helpBars(t) {
		bar, _ := barOf(t, tc.m)
		for item := range strings.SplitSeq(bar, " · ") {
			check("the help bar of "+name, helpKey(item))
		}
	}
	for p, m := range placedAll(t, 120) {
		for _, b := range m.binds(p) {
			check(fmt.Sprint("the Keys page of place ", p), b.show)
		}
	}
	for _, keys := range []string{"Esc or Tab back", "Enter open", "Space/b scroll", "↑↓ move", "q leave grid"} {
		if helpKey(keys) == "" {
			t.Errorf("%q has no key", keys)
		}
	}
	for _, words := range []string{"its agent has ended", "type to search the findings"} {
		if k := helpKey(words); k != "" {
			t.Errorf("%q reads as the key %q", words, k)
		}
	}
}

// A long path wraps after a "/", never inside a name, and its rows keep the
// line's indent.
func TestWrapKeepsWholePathSegments(t *testing.T) {
	for _, tc := range []struct {
		text string
		w    int
		want []string
	}{
		{"waiting for 41s · fake · /private/tmp/claude-501/s/797741939981/scratchpad/work", 30,
			[]string{"waiting for 41s · fake ·", "/private/tmp/claude-501/s/", "797741939981/scratchpad/work"}},
		{"  evidence: /Users/me/.fleet/local/acclocal/units/work-001/evidence.txt", 30,
			[]string{"  evidence: /Users/me/.fleet/", "  local/acclocal/units/", "  work-001/evidence.txt"}},
		{"plain words wrap at their blanks as before", 20, []string{"plain words wrap at", "their blanks as", "before"}},
	} {
		if got := wrapText(tc.text, tc.w); !slices.Equal(got, tc.want) {
			t.Errorf("wrapText(%q, %d)\n got %q\nwant %q", tc.text, tc.w, got, tc.want)
		}
	}
}

// A view opened from the home hands the terminal's size back when esc
// leaves it: the home is drawn whole, its header on the first row.
func TestBackFromADrilledViewTakesItsSize(t *testing.T) {
	h := &homeSrc{fakeSource: fakeSource{snap: Snapshot{Title: "This session · since 14:12", Cells: []Cell{{ID: "a", State: Done}}}}, closed: map[string]int{}}
	root := New(t.Context(), h)
	var m tea.Model = root
	m, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 50})
	m = run(m, root.fetch())
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = run(m, cmd)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24}) // the terminal changed while a was open
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	if m != root || len(rows) != 24 || !strings.HasPrefix(rows[0], " This session") {
		t.Errorf("back on the home: %d rows, the first %q; want 24, the header", len(rows), rows[0])
	}
}

// A unit's answer is headed once: its file's own divider is the heading.
func TestUnitHeadsItsSummaryOnce(t *testing.T) {
	m := sizedModel(t, tidySnapshot(), 80, 30)
	m.detail, m.detailFor = &Detail{Lines: []string{"done, attempt 1"}, Files: []string{"=== summary.md ===", "pi ~= 3.14", "", "=== notes.md ===", "a note"}}, "u-01"
	out := ansi.Strip(m.View())
	if strings.Count(out, "summary.md") != 1 || !strings.Contains(out, "── summary.md ──") || !strings.Contains(out, "=== notes.md ===") {
		t.Errorf("the unit's answer:\n%s", out)
	}
}

// With no live screen to show, a tile is as tall as its line needs, not
// the screen: four ended units on a tall pane do not stretch.
func TestTilesAreNoTallerThanTheirLines(t *testing.T) {
	s := endedSnapshot()
	s.Cells = s.Cells[:4]
	m := sizedModel(t, s, 140, 50)
	if lay := m.layout(); lay.Mode != ModeTile || lay.TileH != boxTileH {
		t.Errorf("tiles of one line are %d rows (%s), want the shortest box, %d", lay.TileH, lay.Mode, boxTileH)
	}
	s.Cells[0].Live = true // a live screen fills a tall tile
	if lay := sizedModel(t, s, 140, 50).layout(); lay.TileH <= 5 {
		t.Errorf("a live unit's tile is %d rows", lay.TileH)
	}
}

// g on the map opens what's new as a page, Esc goes back; in the findings
// g still goes to the first.
func TestGOpensWhatsNew(t *testing.T) {
	was := readChanges
	t.Cleanup(func() { readChanges = was })
	readChanges = func() (string, error) {
		return "lattice v1 · 1 new\n2026-12-08  ✦  The dashboard reads as one designed thing, its keys named one way everywhere", nil
	}
	m := tidyModel(t, tidySnapshot(), 60)
	send(t, m, "g")
	out := ansi.Strip(m.View())
	if m.reader == nil || !strings.HasPrefix(out, " "+changesTitle) || !regexp.MustCompile(`\n {17}\S`).MatchString(out) {
		t.Fatalf("g on the map:\n%s", out)
	}
	send(t, m, "g") // on the page g goes to the start, it does not close it
	if m.reader == nil {
		t.Error("g closed what's new")
	}
	send(t, m, "esc")
	if m.reader != nil {
		t.Error("esc left what's new open")
	}
	send(t, m, "tab", "down", "g")
	if m.reader != nil || !m.inList || m.listSel != 0 {
		t.Errorf("g in the findings: reader %v, selected %d", m.reader != nil, m.listSel)
	}
}

// On the dashboard's narrowest pane no row passes its edge: a list line
// too long for it ends in "…".
func TestNarrowListLinesEndInAnEllipsis(t *testing.T) {
	s := localSnapshot()
	s.Alerts[0].Text = "error: ✖ Error: go mod tidy failed (exit 1)"
	m := sizedModel(t, s, 32, 24)
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	for i, r := range rows {
		if w := ansi.StringWidth(r); w > 31 {
			t.Errorf("row %d is %d wide on 32 columns: %q", i, w, r)
		}
	}
	at := slices.IndexFunc(rows, func(r string) bool { return strings.Contains(r, "e2e-flaky") && strings.HasPrefix(r, " 1 ") })
	if at < 0 || !strings.HasSuffix(rows[at], "…") {
		t.Errorf("the alert line is cut without an ellipsis:\n%s", strings.Join(rows, "\n"))
	}
}
