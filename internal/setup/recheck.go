package setup

import (
	"context"
	"slices"
	"strings"
	"unicode"
)

// recheck shows a failed check's lines with its key hint and reads a key
// in keys (Enter as '\r', letters in any case). Where the
// terminal is live the block is drawn in place, over itself with "Still
// missing" in its hint when the check fails again, and the hint goes once
// a key answers it; keepCheck or dropCheck then ends the block. Without a
// live terminal each try prints the block again. Lines nil is a hint
// alone, under what is printed above.
func (r *runner) recheck(ctx context.Context, lines []string, keys string, hint ...string) (rune, error) {
	r.flush()
	frame := append(slices.Clone(lines), r.st.hint(hint...))
	if !r.env.Live {
		if len(lines) > 0 {
			r.space()
		}
		for _, l := range frame {
			r.say(l)
		}
		return r.key(ctx, keys)
	}
	switch {
	case len(lines) > 0 && r.drawn == 0:
		r.space()
	case len(lines) > 0: // the same block again: say the check ran
		frame[len(frame)-1] = r.st.hint(append([]string{"Still missing"}, hint...)...)
	}
	r.paint(frame)
	k, err := r.readKey(ctx, keys, frame)
	r.paint(lines)
	return k, err
}

// readKey is key for a block drawn live: a resize draws frame again.
func (r *runner) readKey(ctx context.Context, keys string, frame []string) (rune, error) {
	for {
		k, err := r.env.Key(ctx)
		if err != nil {
			return 0, ErrStop
		}
		if k == KeyResize {
			r.resized(frame)
			continue
		}
		if k = unicode.ToLower(k); strings.ContainsRune(keys, k) {
			return k, nil
		}
	}
}

// keepCheck leaves a rechecked block on screen for good, its hint gone,
// and notes the check named as shown, so the note after it does not show
// the same failure again. A hint alone (lines nil) is already gone: there
// is nothing to keep. Without a live terminal the block was printed for
// good when shown.
func (r *runner) keepCheck(lines []string, name string) {
	if r.env.Live && len(lines) > 0 {
		r.settle(lines)
	}
	if name != "" {
		if r.shown == nil {
			r.shown = map[string]bool{}
		}
		r.shown[name] = true
	}
}

// dropCheck takes a rechecked block away once its check passes: the note
// after it says so.
func (r *runner) dropCheck() {
	if r.env.Live && r.drawn > 0 {
		r.paint(nil)
	}
	r.drawn, r.last = 0, nil
}

// askKey is a hint whose line goes once a key in keys answers it.
func (r *runner) askKey(ctx context.Context, keys string, hint ...string) (rune, error) {
	k, err := r.recheck(ctx, nil, keys, hint...)
	r.keepCheck(nil, "")
	return k, err
}
