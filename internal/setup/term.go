package setup

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/actava-ai/lattice/internal/sysx"
)

// Keys a read returns besides printable runes. The arrows
// are private-use runes, so no typed character is mistaken for one.
const (
	Enter     = '\r'
	Esc       = '\x1b'
	Space     = ' '
	Backspace = '\x7f'
	KeyUp     = ''
	KeyDown   = ''
	KeyRight  = ''
	KeyLeft   = ''
	// KeyResize is no key: the terminal changed size, so the screen is
	// drawn again.
	KeyResize = ''
)

// Term reads keypresses from a terminal.
type Term struct {
	in, out *os.File
	held    bool
	pending []byte         // keys typed or pasted ahead, read with an earlier one
	reading chan read      // the read in flight, kept when a resize ends a Key early
	resize  chan os.Signal // the terminal's size changed (SIGWINCH)
}

// read is one read of the terminal's input.
type read struct {
	b   []byte
	err error
}

// NewTerm reads keys from in; out is where the cursor is hidden while a
// prompt holds the terminal. A resize reads as KeyResize; signals that
// arrive while one is pending are folded into it.
func NewTerm(in, out *os.File) *Term {
	t := &Term{in: in, out: out, resize: make(chan os.Signal, 1)}
	sysx.NotifyResize(t.resize)
	return t
}

// Flush drops what was typed ahead, before a prompt is shown: a key meant
// for an earlier screen never answers this one.
func (t *Term) Flush() {
	t.pending = nil
	flushInput(int(t.in.Fd()))
}

// Hold keeps the terminal raw and the cursor hidden for a whole prompt,
// so a held arrow never echoes between two reads; release restores both
// and is safe to call more than once.
func (t *Term) Hold() (release func()) {
	fd := int(t.in.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return func() {}
	}
	t.held = true
	fmt.Fprint(t.out, "\x1b[?25l")
	return func() {
		if !t.held {
			return
		}
		t.held = false
		fmt.Fprint(t.out, "\x1b[?25h")
		term.Restore(fd, old) //nolint:errcheck // best effort: nothing to do if the terminal is gone
	}
}

// Key reads one keypress, in raw mode for the read unless a prompt holds
// the terminal, also stopping on SIGINT or SIGTERM. Ctrl-C, Ctrl-D and
// the end of input stop; Esc, the arrows, space and backspace are keys,
// and a resize is KeyResize. A read cut short by a resize stays in flight
// for the next Key, so no keypress is lost to a second reader.
func (t *Term) Key(ctx context.Context) (rune, error) {
	if len(t.pending) > 0 {
		k, n, err := keyOf(t.pending)
		t.pending = t.pending[n:]
		return k, err
	}
	fd := int(t.in.Fd())
	if !t.held {
		old, err := term.MakeRaw(fd)
		if err != nil {
			return 0, fmt.Errorf("raw terminal: %w", err)
		}
		defer term.Restore(fd, old) //nolint:errcheck // best effort: nothing to do if the terminal is gone
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if t.reading == nil {
		ch := make(chan read, 1)
		go func() {
			b := make([]byte, 64)
			n, err := t.in.Read(b)
			ch <- read{b[:n], err}
		}()
		t.reading = ch
	}
	select {
	case <-ctx.Done():
		return 0, ErrStop
	case <-t.resize:
		return KeyResize, nil
	case rd := <-t.reading:
		t.reading = nil
		if rd.err != nil || len(rd.b) == 0 {
			return 0, ErrStop
		}
		k, n, err := keyOf(rd.b)
		t.pending = rd.b[n:]
		return k, err
	}
}

// arrows maps the last byte of CSI and SS3 arrow sequences to a key.
var arrows = map[byte]rune{'A': KeyUp, 'B': KeyDown, 'C': KeyRight, 'D': KeyLeft}

// keyOf maps the first keypress in b to a key and says how many bytes it
// took. An escape sequence other than an arrow reads as 0.
func keyOf(b []byte) (rune, int, error) {
	switch b[0] {
	case 0x03, 0x04:
		return 0, len(b), ErrStop
	case '\r', '\n':
		return Enter, 1, nil
	case 0x7f, 0x08:
		return Backspace, 1, nil
	case 0x1b:
		if len(b) == 1 || (b[1] != '[' && b[1] != 'O') {
			return Esc, 1, nil
		}
		for i := 2; i < len(b); i++ {
			if b[i] >= 0x40 && b[i] <= 0x7e {
				if k, ok := arrows[b[i]]; ok {
					return k, i + 1, nil
				}
				return 0, i + 1, nil
			}
		}
		return 0, len(b), nil
	}
	k, n := utf8.DecodeRune(b)
	return k, n, nil
}
