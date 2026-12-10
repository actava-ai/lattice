package gridview

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// campaignModel is a band snapshot drawn at w×h, inside the grid (so the
// help bar is the grid's).
func campaignModel(t *testing.T, s Snapshot, w, h int) *Model {
	t.Helper()
	src := &bandSrc{fakeSource{snap: s}}
	m := inGrid(New(t.Context(), src))
	update(t, m, tea.WindowSizeMsg{Width: w, Height: h}, snapMsg{s: s})
	return m
}

// campaignCases are the mockups A to F: F is A's Results page with
// research-009's findings unfolded.
func campaignCases() []struct {
	name string
	m    func(t *testing.T, w, h int) *Model
} {
	plain := func(s func() Snapshot, cursor string) func(t *testing.T, w, h int) *Model {
		return func(t *testing.T, w, h int) *Model {
			t.Helper()
			m := campaignModel(t, s(), w, h)
			m.goUnit(cursor)
			return m
		}
	}
	return []struct {
		name string
		m    func(t *testing.T, w, h int) *Model
	}{
		{"A ant-nextweek, finished, cursor on synthesis", plain(antSnap, "synthesis")},
		{"B kinase-screen, running, cursor on assay-006", plain(assaySnap, "assay-006")},
		{"C go-1.23, finished with 6 failed, cursor on migrate-020", plain(migrateSnap, "migrate-020")},
		{"D filings-10k, running, cursor on analyse-004", plain(pipelineSnap, "analyse-004")},
		{"F ant-nextweek's Results, research-009 unfolded", func(t *testing.T, w, h int) *Model {
			t.Helper()
			m := campaignModel(t, antSnap(), w, h)
			update(t, m, tea.KeyMsg{Type: tea.KeyTab}, tea.KeyMsg{Type: tea.KeyEnter})
			return m
		}},
	}
}

// TestCampaignPreview draws the campaign mockups at 100x45 and 60x30 and
// fails on a row wider than its pane or a frame taller. With -v it prints
// them: go test ./internal/gridview -run TestCampaignPreview -v
func TestCampaignPreview(t *testing.T) {
	for _, tc := range campaignCases() {
		for _, size := range [][2]int{{100, 45}, {60, 30}} {
			w, h := size[0], size[1]
			out := ansi.Strip(tc.m(t, w, h).View())
			checkFrame(t, tc.name, out, w, h)
			t.Logf("\n── %s, %dx%d %s\n%s", tc.name, w, h, strings.Repeat("─", 20), out)
		}
	}
}

// checkFrame fails on a frame taller than h rows or a row wider than w-1.
func checkFrame(t *testing.T, name, out string, w, h int) {
	t.Helper()
	rows := strings.Split(out, "\n")
	if len(rows) > h {
		t.Errorf("%s at %dx%d: %d rows", name, w, h, len(rows))
	}
	for i, r := range rows {
		if ansi.StringWidth(r) > w-1 {
			t.Errorf("%s at %dx%d: row %d is %d wide: %q", name, w, h, i, ansi.StringWidth(r), r)
		}
	}
}
