package setup

import (
	"errors"
	"strings"
	"testing"
)

// A failed check asked again is drawn in place on a live terminal, its
// hint goes once answered, and the note after it does not show the same
// failure again.
func TestRecheckInPlace(t *testing.T) {
	for _, live := range []bool{false, true} {
		f := newFake(t, Enter, Enter, 's') // Modal, check again, skip
		f.env.Live = live
		f.env.PoolBinary = func() error { return errors.New("none") }
		f.run(t, "campaigns")
		out := f.out.String()
		block := "|  x sandbox binary  not built"
		note := out[strings.Index(out, "o  Modal -"):]
		if strings.Contains(note, "sandbox binary") || !strings.Contains(note, "ok Modal credentials  found") {
			t.Errorf("live %v: the note shows the failure again:\n%s", live, note)
		}
		if !live {
			if n := strings.Count(out, block); n != 2 {
				t.Errorf("printed %d times, want once a try:\n%s", n, out)
			}
			continue
		}
		if !strings.Contains(out, "\x1b[3A\r\x1b[J"+block) {
			t.Errorf("not drawn again in place:\n%q", out)
		}
		if strings.LastIndex(out, "Enter checks again") > strings.LastIndex(out, "\x1b[J"+block) {
			t.Errorf("the hint stays once answered:\n%q", out)
		}
	}
}

// A check that passes on its second try leaves no failure on screen.
func TestRecheckPasses(t *testing.T) {
	f := newFake(t, Enter, Enter, Enter, Enter, Enter, Enter) // Modal, check again, name, max, local, save
	f.env.Live = true
	n := 0
	f.env.PoolBinary = func() error {
		if n++; n == 1 {
			return errors.New("none")
		}
		return nil
	}
	f.run(t, "campaigns")
	out := f.out.String()
	_, after, ok := strings.Cut(out, "\x1b[2A\r\x1b[J") // the block, its hint gone, erased
	if !ok || strings.HasPrefix(after, "|  x") || strings.Contains(after, "x sandbox binary") {
		t.Errorf("the failed block was not taken away:\n%q", out)
	}
	if !strings.Contains(out, "ok sandbox binary  found") {
		t.Errorf("the note lacks the binary found:\n%s", out)
	}
}
