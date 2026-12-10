package setup

import (
	"context"
	"strings"
	"unicode"
)

// secretPrompt reads a key or token: one dot per character as
// it is typed or pasted, so a paste is seen to have landed, and once
// answered eight dots and the last four characters, so the screen never
// says how long the key is or more of it than a key page shows. Enter on
// nothing skips.
type secretPrompt struct {
	buf   []rune
	ascii bool
}

func (p *secretPrompt) key(k rune, _ bool) outcome {
	switch {
	case k == Enter:
		return done
	case k == Backspace:
		if len(p.buf) > 0 {
			p.buf = p.buf[:len(p.buf)-1]
		}
	case unicode.IsPrint(k) && !unicode.Is(unicode.Co, k):
		p.buf = append(p.buf, k)
	}
	return stay
}

func (p *secretPrompt) dot() string {
	if p.ascii {
		return "*"
	}
	return "•"
}

func (p *secretPrompt) lines(s Style, live bool) []string {
	if !live {
		return []string{s.idle("hidden as you type")} // one frame, however many keys
	}
	return []string{s.text(strings.Repeat(p.dot(), len(p.buf))) + s.accent(s.g("caret"))}
}

func (p *secretPrompt) hint(_ Style, live bool) []string {
	switch {
	case !live:
		return []string{"Enter checks it", "Enter on nothing skips"}
	case len(p.buf) == 0:
		return []string{"Enter skips"}
	}
	return []string{"Enter checks it"}
}

// answer is the key as the answered question shows it, never the key.
func (p *secretPrompt) answer() string {
	v := p.value()
	switch {
	case v == "":
		return "skipped"
	case len([]rune(v)) < 16: // too short to show any of it
		return strings.Repeat(p.dot(), 8)
	}
	r := []rune(v)
	return strings.Repeat(p.dot(), 8) + string(r[len(r)-4:])
}

func (p *secretPrompt) value() string { return strings.TrimSpace(string(p.buf)) }

// secret asks for a key or token under question q, notes dim under it;
// "" is a skip. The terminal is held raw for the whole read, live or not,
// so echo never comes back on between two keys of a secret.
func (r *runner) secret(ctx context.Context, q string, notes ...string) (string, error) {
	if !r.env.Live && r.env.Hold != nil { // a live prompt holds it itself
		release := r.env.Hold()
		defer release()
	}
	p := &secretPrompt{ascii: r.st.ascii}
	if err := r.ask(ctx, q, p, frame{notes: notes}); err != nil {
		return "", err
	}
	return p.value(), nil
}
