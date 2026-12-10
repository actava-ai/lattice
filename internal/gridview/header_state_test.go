package gridview

import (
	"testing"

	"github.com/actava-ai/lattice/internal/theme"
)

// A campaign stopped by its provider's time limit reads as such, in the
// colour of a stop that waits on the user, not as running.
func TestStateWordTimeUp(t *testing.T) {
	m := &Model{snap: Snapshot{State: "stopped: E2B Hobby hour"}}
	word, color := m.stateWord(false)
	if word != "● stopped: E2B Hobby hour" || color != theme.Waiting {
		t.Errorf("stateWord = %q in %q; want the stop in Waiting", word, color)
	}
}
