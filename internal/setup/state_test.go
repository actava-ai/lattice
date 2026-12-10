package setup

import (
	"errors"
	"os"
	"slices"
	"testing"
	"time"
)

func TestStateRoundTrip(t *testing.T) {
	home := t.TempDir()
	if _, ok, err := LoadState(home); ok || err != nil {
		t.Fatalf("empty home: ok %v, %v", ok, err)
	}
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	st := State{CompletedAt: at, BypassAckAt: at, Wizard: WizardVersion}
	if err := SaveState(home, st); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadState(home)
	if err != nil || !ok || got.Schema != 1 || !got.CompletedAt.Equal(at) || got.Wizard != WizardVersion {
		t.Errorf("got %+v, %v, %v", got, ok, err)
	}
	fi, err := os.Stat(StatePath(home))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("setup.json mode: %v, %v", fi, err)
	}
}

func TestKeyOf(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want rune
		stop bool
	}{
		{"\r", Enter, false}, {"\n", Enter, false}, {"2", '2', false}, {"S", 'S', false}, {"q", 'q', false},
		{" ", Space, false}, {"\x7f", Backspace, false}, {"\x08", Backspace, false},
		{"\x1b", Esc, false}, {"\x1bx", Esc, false}, {"\x03", 0, true}, {"\x04", 0, true},
		{"\x1b[A", KeyUp, false}, {"\x1b[B", KeyDown, false}, {"\x1b[C", KeyRight, false}, {"\x1b[D", KeyLeft, false},
		{"\x1bOA", KeyUp, false}, {"\x1b[1;5C", KeyRight, false}, {"\x1b[3~", 0, false},
	} {
		k, _, err := keyOf([]byte(tc.in))
		if k != tc.want || errors.Is(err, ErrStop) != tc.stop {
			t.Errorf("keyOf(%q) = %q, %v", tc.in, k, err)
		}
	}
}

// Keys pasted or typed ahead arrive in one read: each is its own key.
func TestKeyOfTypedAhead(t *testing.T) {
	b := []byte("2\r\x1b[Bq\x1b")
	var got []rune
	for len(b) > 0 {
		k, n, err := keyOf(b)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, k)
		b = b[n:]
	}
	if want := []rune{'2', Enter, KeyDown, 'q', Esc}; !slices.Equal(got, want) {
		t.Errorf("keys = %q", string(got))
	}
}
