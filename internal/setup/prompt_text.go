package setup

import (
	"unicode"

	"github.com/actava-ai/lattice/internal/theme"
)

// textPrompt reads a typed answer; the default shows dim until the first
// key and Enter keeps it. Every printable key is text here, q included.
type textPrompt struct {
	def   string
	buf   []rune
	valid func(string) string // what is wrong with an answer, "" for nothing
	err   string
}

func (p *textPrompt) key(k rune, _ bool) outcome {
	switch {
	case k == Enter:
		if p.valid != nil {
			if p.err = p.valid(p.answer()); p.err != "" {
				return stay
			}
		}
		return done
	case k == Backspace:
		if len(p.buf) > 0 {
			p.buf = p.buf[:len(p.buf)-1]
		}
	case unicode.IsPrint(k) && !unicode.Is(unicode.Co, k):
		p.buf = append(p.buf, k)
	}
	p.err = ""
	return stay
}

func (p *textPrompt) lines(s Style, live bool) []string {
	var line string
	switch {
	case !live && len(p.buf) == 0:
		line = s.idle(p.def)
	case !live:
		line = s.text(string(p.buf))
	case len(p.buf) == 0:
		line = s.accent(s.g("caret")) + s.idle(p.def)
	default:
		line = s.text(string(p.buf)) + s.accent(s.g("caret"))
	}
	out := []string{line}
	if p.err != "" {
		out = append(out, s.fg(theme.Error, false, p.err))
	}
	return out
}

func (p *textPrompt) hint(_ Style, _ bool) []string {
	if len(p.buf) == 0 && p.def != "" {
		return []string{"Enter keeps " + p.def}
	}
	return []string{"Enter done"}
}

func (p *textPrompt) answer() string {
	if len(p.buf) == 0 {
		return p.def
	}
	return string(p.buf)
}

// confirmPrompt is yes or no: ←/→ move, y or n answers at once. said
// is how a yes reads once answered ("Yes, without asking"); "" is Yes.
type confirmPrompt struct {
	yes  bool
	said string
}

func (p *confirmPrompt) key(k rune, _ bool) outcome {
	switch unicode.ToLower(k) {
	case Enter:
		return done
	case 'y':
		p.yes = true
		return done
	case 'n':
		p.yes = false
		return done
	case KeyLeft, KeyRight, 'h', 'l', '\t':
		p.yes = !p.yes
	}
	return stay
}

func (p *confirmPrompt) lines(s Style, _ bool) []string {
	row := func(label string, on bool) string {
		if on {
			return s.accent(s.g("on")) + " " + s.text(label)
		}
		return s.idle(s.g("off") + " " + label)
	}
	return []string{row("No", !p.yes) + "  " + row("Yes", p.yes)}
}

func (p *confirmPrompt) hint(s Style, _ bool) []string {
	return []string{s.g("leftright") + " or y/n", "Enter choose"}
}

func (p *confirmPrompt) answer() string {
	if p.yes && p.said != "" {
		return p.said
	}
	if p.yes {
		return "Yes"
	}
	return "No"
}
