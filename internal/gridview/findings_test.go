package gridview

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// A finding in full wraps at the dots between the parts of its meta line
// and at spaces, never inside a unit's name or a finding's id.
func TestFindingWrapsAtSpacesOnly(t *testing.T) {
	s := tidySnapshot()
	s.Recent[0] = Item{ID: "u-001/1", Unit: "sweep-learning-rate-001", State: Found, UnitNow: "done, attempt 1",
		Text: "the run fit-005-b beats fit-004-a on every split, see sweep-learning-rate-001 and sweep-learning-rate-002 for the 3 seeds"}
	for _, w := range []int{48, 54, 64} {
		m := tidyModel(t, s, w)
		update(t, m, tea.WindowSizeMsg{Width: w, Height: 34})
		send(t, m, "tab")
		out := ansi.Strip(m.View())
		lines := m.findingLines(s.Recent[0], m.textW())
		for _, l := range lines {
			if lipgloss.Width(l) > m.textW() {
				t.Errorf("at %d columns a line is %d wide: %q", w, lipgloss.Width(l), l)
			}
			for _, cut := range []string{"u-", "001/", "fit-", "005-", "004-", "sweep-", "learning-", "rate-", "id", "3", "attempt"} {
				if strings.HasSuffix(l, cut) {
					t.Errorf("at %d columns a line ends inside a name, an id or a count: %q", w, l)
				}
			}
		}
		whole := strings.Join(lines, " ")
		for _, name := range []string{"id u-001/1", "unit sweep-learning-rate-001", "fit-005-b", "fit-004-a", "sweep-learning-rate-002", "3 seeds", "attempt 1"} {
			if !strings.Contains(whole, name) || !strings.Contains(strings.Join(strings.Fields(out), " "), name) {
				t.Errorf("at %d columns %q is not whole on a line:\n%s", w, name, strings.Join(lines, "\n"))
			}
		}
	}
	if got := wrapWords("unit u-001 · ★ high · id u-001/1", 24); !slices.Equal(got, []string{"unit u-001 · ★ high · id", "u-001/1"}) {
		t.Errorf("wrapWords = %q", got)
	}
}

// The opened findings use the rows that are there: the list takes those
// the selected finding's text leaves, so twelve findings are all on a
// 64x34 pane; when findings remain below, the bar's position says so.
func TestFindingsListUsesItsRows(t *testing.T) {
	m := tidyModel(t, tidySnapshot(), 64)
	update(t, m, tea.WindowSizeMsg{Width: 64, Height: 34})
	send(t, m, "tab")
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	if len(rows) != 34 || rows[0] != " 12 findings, 2 flagged ★" {
		t.Fatalf("the findings view is %d rows, its title %q", len(rows), rows[0])
	}
	for i := range 12 {
		if want := fmt.Sprintf("u-%02d", i+1); !strings.Contains(rows[1+i], want) {
			t.Errorf("row %d of the list is %q, want %s", i, rows[1+i], want)
		}
	}
	if keys, pos := barOf(t, m); pos != "" || keys != "Esc back · Enter open its unit · q leave grid · ? keys" {
		t.Errorf("help bar %q with %q at its end: nothing is out of sight, so the bar keeps its keys", keys, pos)
	}
	many := tidySnapshot()
	for i := 12; i < 60; i++ {
		many.Recent = append(many.Recent, Item{ID: fmt.Sprintf("f%d", i), Unit: fmt.Sprintf("v-%02d", i), State: Done, Text: fmt.Sprintf("finding %d", i)})
	}
	m = tidyModel(t, many, 64)
	update(t, m, tea.WindowSizeMsg{Width: 64, Height: 34})
	send(t, m, "tab")
	rows = strings.Split(ansi.Strip(m.View()), "\n")
	text := len(m.findingLines(many.Recent[0], m.textW()))
	listed := 0
	for _, r := range rows[1:] {
		if strings.Contains(r, "  finding ") && !strings.HasPrefix(r, "  finding") { // a list row, not the text under the list
			listed++
		}
	}
	if want := 34 - 3 - text; listed != want || rows[32] == "" {
		t.Errorf("%d findings listed on 34 rows beside %d lines of text, want %d and no empty row above the bar (%q)", listed, text, want, rows[32])
	}
	if keys, pos := barOf(t, m); pos != "46%" || keys != "Esc back · Enter open its unit · q leave grid · ? keys" {
		t.Errorf("with findings below, the bar is %q with %q at its end, want how far down the list is beside the keys", keys, pos)
	}
	send(t, m, "G")
	if _, pos := barOf(t, m); pos != "100%" {
		t.Errorf("at the last finding the bar's position is %q", pos)
	}
}
