package gridview

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// The findings view: a 600-character finding is wrapped in full at 80
// columns, with its unit, time, ★ and evidence; the list takes a third of
// the rows at most; esc and tab go back; empty and filtered-empty say so.
func TestFindingsViewShowsAFindingInFull(t *testing.T) {
	src := &fakeSource{snap: endedSnapshot()}
	var words []string
	for i := 0; len(strings.Join(words, " ")) < 600; i++ {
		words = append(words, fmt.Sprintf("word%03d", i))
	}
	long := strings.Join(words, " ")
	src.snap.Recent[0].Text = long
	src.snap.Recent[0].Evidence = "/lattice/runs/c1/units/u-001/evidence.md"
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30}, snapMsg{s: src.snap})
	send(t, m, "tab")
	out := ansi.Strip(m.View())
	for _, w := range append(words, "unit u-001", "★ high", "on the volume: /lattice/runs/c1/units/u-001/evidence.md") {
		if !strings.Contains(out, w) {
			t.Errorf("findings view lacks %q:\n%s", w, out)
		}
	}
	rows := strings.Split(out, "\n")
	if len(rows) != 30 {
		t.Errorf("findings view is %d rows on 30", len(rows))
	}
	for i, l := range rows {
		if ansi.StringWidth(l) > 80 {
			t.Errorf("row %d is %d wide", i, ansi.StringWidth(l))
		}
	}
	// The list takes a third of the rows, and those the text leaves: the
	// long text keeps its rows, and none under it is empty.
	text := len(m.findingLines(src.snap.Recent[0], m.textW()))
	if n := strings.Count(out, "finding of u-0") + 1; n != max(10, 30-3-text) || rows[28] == "" { // and the long one, selected
		t.Errorf("the list shows %d findings on 30 rows beside %d lines of text, the row above the bar %q", n, text, rows[28])
	}
	send(t, m, "esc")
	if m.inList {
		t.Error("esc did not leave the findings view")
	}
	send(t, m, "/", "z", "z", "enter")
	if out := ansi.Strip(m.View()); !m.inList || !strings.Contains(out, "none match") {
		t.Errorf("/ with no match:\n%s", out)
	}
	empty := &fakeSource{snap: Snapshot{Title: "Campaign new", Cells: []Cell{{ID: "a", State: Working}}}}
	m = New(t.Context(), empty)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30}, snapMsg{s: empty.snap})
	send(t, m, "tab")
	if out := ansi.Strip(m.View()); !strings.Contains(out, "no findings yet") {
		t.Errorf("tab with no findings:\n%s", out)
	}
}

type evidenceSource struct {
	fakeSource
	reads int
}

func (e *evidenceSource) Evidence(_ context.Context, it Item) (string, error) {
	e.reads++
	return "# Evidence of " + it.Unit + "\nthe numbers", nil
}

// Evidence on this machine shows its start, read once.
func TestFindingsViewShowsTheEvidence(t *testing.T) {
	src := &evidenceSource{fakeSource: fakeSource{snap: endedSnapshot()}}
	src.snap.Recent[0].Evidence = "evidence.md"
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30}, snapMsg{s: src.snap})
	send(t, m, "tab")
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30})
	out := ansi.Strip(m.View())
	if !strings.Contains(out, "evidence: evidence.md") || !strings.Contains(out, "# Evidence of u-001") || !strings.Contains(out, "the numbers") {
		t.Errorf("evidence not shown:\n%s", out)
	}
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30})
	if src.reads != 1 {
		t.Errorf("evidence read %d times, want once", src.reads)
	}
}

// stepSource is a unit whose agent runs, with a long step log.
type stepSource struct {
	fakeSource
	log  string
	live bool
}

func (s *stepSource) Detail(_ context.Context, id string) (Detail, error) {
	return Detail{Lines: []string{"running · attempt 1"}, Files: []string{"(no summary.md yet)"}, Items: []Item{{Unit: id, State: Found, Text: "a finding"}},
		Steps: true, Log: s.log, LogAge: "12 s old", Agent: id + "-1", Live: s.live}, nil
}

func stepLog(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "step %03d: Bash ls\n", i+1)
	}
	return b.String() + "result: done"
}

// A unit opens over the whole view: its state, findings, summary and its
// whole step log; while its agent runs it follows the end, unless the
// user scrolled up, and scrolling to the end follows again.
func TestUnitViewFollowsTheStepLog(t *testing.T) {
	src := &stepSource{fakeSource: fakeSource{snap: endedSnapshot()}, log: stepLog(100), live: true}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30}, snapMsg{s: src.snap})
	_, cmd := m.key("enter")
	update(t, m, cmd())
	out := ansi.Strip(m.View())
	if !strings.Contains(out, "result: done") || !strings.Contains(out, "step 100") || strings.Contains(out, "step 050") {
		t.Fatalf("a running unit does not open at the end of its step log:\n%s", out)
	}
	if n := len(strings.Split(out, "\n")); n != 30 {
		t.Errorf("unit view is %d rows on 30", n)
	}
	send(t, m, "pgup")
	out = ansi.Strip(m.View())
	if strings.Contains(out, "result: done") {
		t.Fatalf("pgup did not scroll up:\n%s", out)
	}
	src.log = stepLog(120)
	update(t, m, snapMsg{s: src.snap})                                      // a refresh reloads the unit
	page := func(s string) string { return s[:strings.LastIndex(s, "\n")] } // the text, not the help's percentage
	if out2 := ansi.Strip(m.View()); page(out2) != page(out) {
		t.Errorf("a refresh moved a view scrolled up:\n%s", out2)
	}
	send(t, m, "G")
	if out := ansi.Strip(m.View()); !strings.Contains(out, "step 120") {
		t.Errorf("G did not go to the end:\n%s", out)
	}
	src.log = stepLog(130)
	update(t, m, snapMsg{s: src.snap})
	if out := ansi.Strip(m.View()); !strings.Contains(out, "step 130") {
		t.Errorf("at the end the view does not follow:\n%s", out)
	}
	send(t, m, "g")
	out = ansi.Strip(m.View())
	for _, want := range []string{"running · attempt 1", "── findings (1) ──", "★ a finding", "── summary.md ──", "── step log · 12 s old ──", "p peek"} {
		if !strings.Contains(out, want) {
			t.Errorf("the top of the unit view lacks %q:\n%s", want, out)
		}
	}
}

// An ended unit opens at the top; one with no step log says so.
func TestUnitViewOfAnEndedUnit(t *testing.T) {
	src := &stepSource{fakeSource: fakeSource{snap: endedSnapshot()}}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30}, snapMsg{s: src.snap})
	_, cmd := m.key("enter")
	update(t, m, cmd())
	out := ansi.Strip(m.View())
	for _, want := range []string{"running · attempt 1", "(no step log yet)", "its agent has ended"} {
		if !strings.Contains(out, want) {
			t.Errorf("unit view lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "p peek") {
		t.Error("an ended unit offers peek")
	}
}

// A view following a running agent keeps the end it reached on screen
// when the agent ends.
func TestUnitViewKeepsTheEndWhenTheAgentEnds(t *testing.T) {
	src := &stepSource{fakeSource: fakeSource{snap: endedSnapshot()}, log: stepLog(100), live: true}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30}, snapMsg{s: src.snap})
	_, cmd := m.key("enter")
	update(t, m, cmd())
	m.View()
	src.live = false
	update(t, m, snapMsg{s: src.snap})
	if out := ansi.Strip(m.View()); !strings.Contains(out, "result: done") || strings.Contains(out, "── findings") {
		t.Errorf("the agent ended and the view left the end:\n%s", out)
	}
}

// Evidence found only on the volume is read again after a refresh: the
// results may have come home.
func TestRemoteEvidenceIsReadAgainAfterARefresh(t *testing.T) {
	src := &remoteEvidence{fakeSource: fakeSource{snap: endedSnapshot()}}
	src.snap.Recent[0].Evidence = "ev.md"
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30}, snapMsg{s: src.snap})
	send(t, m, "tab")
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 30})
	if out := ansi.Strip(m.View()); !strings.Contains(out, "on the volume: ev.md") {
		t.Fatalf("remote evidence:\n%s", out)
	}
	src.home = true
	update(t, m, snapMsg{s: src.snap})
	if out := ansi.Strip(m.View()); !strings.Contains(out, "it came home") {
		t.Errorf("evidence that came home is not shown after a refresh:\n%s", out)
	}
}

type remoteEvidence struct {
	fakeSource
	home bool
}

func (r *remoteEvidence) Evidence(context.Context, Item) (string, error) {
	if r.home {
		return "it came home", nil
	}
	return "", nil
}

// A finding that no longer stands is listed in the unit view with why and
// never with the ★ of a flagged one.
func TestUnitViewListsAWithdrawnFindingWithWhy(t *testing.T) {
	m := &Model{w: 80, h: 30, detail: &Detail{Items: []Item{
		{Unit: "a", State: Done, Text: "old claim", Status: "superseded", Why: "superseded by attempt 2"},
		{Unit: "a", State: Found, Text: "live claim"},
	}}}
	out := ansi.Strip(strings.Join(m.unitLines(), "\n"))
	if !strings.Contains(out, "old claim · superseded by attempt 2") || strings.Contains(out, "★ old claim") || !strings.Contains(out, "★ live claim") {
		t.Errorf("unit view:\n%s", out)
	}
}

// A withdrawn finding says how it was withdrawn, unless its why already
// says it; a withdrawn blocker keeps its ⚠ in the unit view.
func TestWithdrawnFindingNamesItsStatus(t *testing.T) {
	m := &Model{w: 100, h: 30, detail: &Detail{Items: []Item{
		{Unit: "a", State: Done, Kind: KindBlocker, Text: "no gpu", Status: "retracted", Why: "wrong pod"},
		{Unit: "a", State: Done, Text: "old", Status: "superseded", Why: "replaced by f2"},
		{Unit: "a", State: Done, Text: "bad", Status: "dismissed", Why: "fixed"},
	}}}
	out := ansi.Strip(strings.Join(m.unitLines(), "\n"))
	for _, want := range []string{"⚠ no gpu · retracted: wrong pod", "old · replaced by f2", "bad · dismissed: fixed"} {
		if !strings.Contains(out, want) {
			t.Errorf("unit view lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "superseded: replaced") {
		t.Errorf("status doubled:\n%s", out)
	}
}
