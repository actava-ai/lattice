package setup

import (
	"fmt"
	"strings"
)

// tape is what the wizard printed for good, kept so a resize can print it
// again: a terminal re-wraps what is already on screen when its width
// changes, which tears the splash apart and throws off the count of lines
// a live frame moves back up over.
type tape struct {
	lines []string
	head  int // the header's first line in lines
	headN int // its line count; 0 until the welcome printed it
}

// sayHeader prints the welcome's header and marks where it sits, so a
// resize draws it again at the size the new width fits.
func (r *runner) sayHeader() {
	h := r.header()
	r.tape.head = len(r.tape.lines)
	for _, l := range h {
		r.say(l)
	}
	r.tape.headN = len(h)
}

// resized clears the screen and prints the run so far again at the
// terminal's new width, the header re-fitted, then frame live under it.
// The scrollback keeps what was on screen. Without a live terminal there
// is nothing to redraw.
func (r *runner) resized(frame []string) {
	if !r.env.Live {
		return
	}
	if r.tape.headN > 0 {
		t := &r.tape
		h := r.header()
		t.lines = append(t.lines[:t.head:t.head], append(h, t.lines[t.head+t.headN:]...)...)
		t.headN = len(h)
	}
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	for _, l := range r.tape.lines {
		for _, p := range r.fit(l) {
			b.WriteString(p)
			b.WriteString("\r\n")
		}
	}
	fmt.Fprint(r.env.Out, b.String())
	r.drawn = 0
	if frame != nil {
		r.paint(frame)
	}
}
