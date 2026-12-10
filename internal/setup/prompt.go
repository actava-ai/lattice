package setup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// outcome is what a key did to a prompt.
type outcome int

const (
	stay outcome = iota // still asking
	done                // answered
)

// prompt is one question's state machine: keys in, frame
// rows out, no terminal. live says the frame redraws in place; without it
// rows are numbered and read by digit.
type prompt interface {
	key(k rune, live bool) outcome
	lines(s Style, live bool) []string
	hint(s Style, live bool) []string
	answer() string
}

// errBack is a question left with Esc: the one before it is asked again.
var errBack = errors.New("back")

// frame is what a prompt shows besides its own rows: dim notes under
// them, and whether Esc goes back.
type frame struct {
	notes []string
	back  bool
}

// ask shows p under question q until it is answered, then collapses it to
// `◇  q` over `│  answer`. While it is asked its rail is in the accent.
// Esc returns errBack when f.back, a stop ErrStop.
func (r *runner) ask(ctx context.Context, q string, p prompt, f frame) error {
	r.flush()
	r.space()
	live := r.env.Live
	if live && r.env.Hold != nil {
		release := r.env.Hold()
		defer release()
	}
	draw := func() []string {
		out := []string{r.st.asking(q)}
		for _, l := range p.lines(r.st, live) {
			out = append(out, r.st.live(l))
		}
		for _, n := range f.notes {
			out = append(out, r.st.live(r.st.idle(n)))
		}
		h := p.hint(r.st, live)
		if f.back {
			h = append(h, "Esc back")
		}
		out = append(out, r.st.live(r.st.idle(strings.Join(h, r.st.sep()))))
		if live {
			out = append(out, r.st.accent(r.st.g("end")))
		}
		return out
	}
	r.show(draw())
	for {
		k, err := r.env.Key(ctx)
		if err != nil {
			r.cancel(q, p.answer())
			return ErrStop
		}
		if k == KeyResize {
			r.resized(draw())
			continue
		}
		if k == Esc {
			if f.back {
				r.clear()
				return errBack
			}
			continue
		}
		if p.key(k, live) == done {
			r.collapse(q, p.answer())
			return nil
		}
		r.show(draw())
	}
}

// show draws a frame: in place where the terminal is live, else printed
// again only when it changed.
func (r *runner) show(lines []string) {
	if !r.env.Live {
		if slices.Equal(lines, r.last) {
			return
		}
		r.last = lines
		for _, l := range lines {
			for _, p := range r.fit(l) {
				fmt.Fprintln(r.env.Out, p)
			}
		}
		return
	}
	r.paint(lines)
}

// paint redraws the live frame over the last one: every line wrapped to
// the terminal's width and counted, so the count of lines to go back up
// holds.
func (r *runner) paint(lines []string) {
	var b strings.Builder
	if r.drawn > 0 {
		fmt.Fprintf(&b, "\x1b[%dA", r.drawn)
	}
	b.WriteString("\r\x1b[J")
	n := 0
	for _, l := range lines {
		for _, p := range r.fit(l) {
			b.WriteString(p)
			b.WriteString("\r\n")
			n++
		}
	}
	fmt.Fprint(r.env.Out, b.String())
	r.drawn = n
}

// width is Out's width in cells, read now; 80 when unknown.
func (r *runner) width() int {
	if r.env.Width != nil {
		if n := r.env.Width(); n > 1 {
			return n
		}
	}
	return 80
}

// clear takes the live frame away, for a question left with Esc.
func (r *runner) clear() {
	if r.env.Live && r.drawn > 0 {
		r.paint(nil)
	}
	r.drawn, r.last = 0, nil
}

// collapse replaces the frame with the answered lines.
func (r *runner) collapse(q, a string) { r.settle(r.st.answered(q, a)) }

// cancel replaces the frame with the question stopped on, `■  q` over the
// answer it was on: no live question stays drawn above the stop line.
func (r *runner) cancel(q, a string) { r.settle(r.st.cancelled(q, a)) }

// settle replaces the live frame with lines printed for good.
func (r *runner) settle(lines []string) {
	if r.env.Live {
		r.paint(lines)
	} else {
		for _, l := range lines {
			for _, p := range r.fit(l) {
				fmt.Fprintln(r.env.Out, p)
			}
		}
	}
	r.tape.lines = append(r.tape.lines, lines...)
	r.drawn, r.last, r.gap = 0, nil, true
}

// key reads keypresses until one in keys (Enter as '\r', letters in any
// case), for the fix flows' Enter-or-s questions. A stop, or a read error
// such as the end of input, stops the run.
func (r *runner) key(ctx context.Context, keys string) (rune, error) {
	for {
		k, err := r.env.Key(ctx)
		if err != nil {
			return 0, ErrStop
		}
		if k == KeyResize {
			r.resized(nil)
			continue
		}
		if k = unicode.ToLower(k); strings.ContainsRune(keys, k) {
			return k, nil
		}
	}
}

// choose asks a select and returns the value picked.
func (r *runner) choose(ctx context.Context, q string, opts []option, def string, f frame) (string, error) {
	return r.chooseOnly(ctx, q, opts, def, f, nil)
}

// chooseOnly is choose where refuse says why a row cannot be chosen: the
// lines show under the rows and the question stays.
func (r *runner) chooseOnly(ctx context.Context, q string, opts []option, def string, f frame, refuse func(string) []string) (string, error) {
	p := newSelect(opts, def)
	p.refuse = refuse
	if err := r.ask(ctx, q, p, f); err != nil {
		return "", err
	}
	return p.value(), nil
}

// pick asks a multi-select and returns the values ticked.
func (r *runner) pick(ctx context.Context, q string, opts []option, on []bool, f frame) ([]string, error) {
	p := newMulti(opts, on)
	if err := r.ask(ctx, q, p, f); err != nil {
		return nil, err
	}
	return p.values(), nil
}

// typed asks a text question; valid says what is wrong with an answer.
func (r *runner) typed(ctx context.Context, q, def string, valid func(string) string, f frame) (string, error) {
	p := &textPrompt{def: def, valid: valid}
	if err := r.ask(ctx, q, p, f); err != nil {
		return "", err
	}
	return p.answer(), nil
}

// confirm asks yes or no.
func (r *runner) confirm(ctx context.Context, q string, def bool, f frame) (bool, error) {
	p := &confirmPrompt{yes: def}
	if err := r.ask(ctx, q, p, f); err != nil {
		return false, err
	}
	return p.yes, nil
}
