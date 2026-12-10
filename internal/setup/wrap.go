package setup

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// wrapHang wraps a styled line to w cells at spaces, each line after the
// first indented by hang cells, so a fix command or a detail goes on under
// where it started instead of being cut. A word longer than a
// line is broken. Every line it returns closes its own colour.
func wrapHang(s string, w, hang int) []string {
	w = max(w, 1)
	if hang > w/2 {
		hang = min(hang, 4) // a lead that leaves no room: indent a little
	}
	var out []string
	pad := ""
	for {
		lim := max(w-len(pad), 1)
		if ansi.StringWidth(s) <= lim {
			return append(out, pad+s)
		}
		fw := breakAt(ansi.Strip(s), lim)
		if a := arrowAt(ansi.Strip(s)); a > 0 && a <= lim {
			fw = a // a fix goes on a line of its own rather than split
		}
		first := ansi.Truncate(s, fw, "")
		out = append(out, pad+closed(strings.TrimRight(first, " ")))
		s = ansi.TruncateLeft(s, fw, "")
		plain := ansi.Strip(s)
		s = ansi.TruncateLeft(s, len(plain)-len(strings.TrimLeft(plain, " ")), "")
		if strings.TrimSpace(ansi.Strip(s)) == "" {
			return out
		}
		pad = strings.Repeat(" ", hang)
	}
}

// breakAt is how many cells of plain go on a line of lim cells: up to the
// last space that fits, so a word (a URL, a flag) stays whole; a word
// longer than the line is broken at lim. Hyphens are no break: they are
// part of commands.
func breakAt(plain string, lim int) int {
	w, last, text := 0, 0, false
	for _, r := range plain {
		rw := ansi.StringWidth(string(r))
		if w+rw > lim {
			if r == ' ' && text {
				return w
			}
			break
		}
		if r == ' ' && text {
			last = w
		}
		text = text || r != ' '
		w += rw
	}
	if last > 0 {
		return last
	}
	return max(w, 1)
}

// arrowAt is where a fix arrow starts after text on the line, in cells
// before the space ahead of it; 0 when there is none.
func arrowAt(plain string) int {
	for _, m := range []string{" " + glyphs["fix"][0] + " ", " " + glyphs["fix"][1] + " "} {
		if i := strings.Index(plain, m); i > 0 && strings.TrimSpace(plain[:i]) != "" {
			return ansi.StringWidth(plain[:i])
		}
	}
	return 0
}

// closed ends a piece of a wrapped line with a reset when it carries
// colour, so the colour never runs into the border or the rail after it.
func closed(s string) string {
	if strings.Contains(s, "\x1b[") {
		return s + "\x1b[0m"
	}
	return s
}

// hangOf is where a line's wrapped lines start, in cells: under the text
// after a fix arrow, after the first two-space gap (a checklist line's
// "! name  detail"), else under the line's own indent.
func hangOf(plain string) int {
	lead := len(plain) - len(strings.TrimLeft(plain, " "))
	rest := plain[lead:]
	for _, m := range []string{glyphs["fix"][0] + " ", glyphs["fix"][1] + " "} {
		if strings.HasPrefix(rest, m) {
			return lead + ansi.StringWidth(m)
		}
	}
	if i := strings.Index(rest, "  "); i > 0 {
		gap := len(rest[i:]) - len(strings.TrimLeft(rest[i:], " "))
		return lead + ansi.StringWidth(rest[:i]) + gap
	}
	return lead
}

// fit is a line as it goes on screen at the terminal's width: a rail line
// too wide wraps with its │ and indent on every piece; a question, a fact
// or the closing line wraps under its text, along the rail but for the
// closing line. A line that fits is itself.
func (r *runner) fit(line string) []string {
	w := r.width() - 1
	if ansi.StringWidth(line) <= w {
		return []string{line}
	}
	plain := ansi.Strip(line)
	bar := r.st.g("bar") + "  "
	if !strings.HasPrefix(plain, bar) {
		more := closed(r.st.rail("")) + "  "
		if strings.HasPrefix(plain, r.st.g("end")) {
			more = "   "
		}
		parts := wrapHang(line, w, 3)
		for i := 1; i < len(parts); i++ {
			parts[i] = more + strings.TrimPrefix(parts[i], "   ")
		}
		return parts
	}
	pw := ansi.StringWidth(bar)
	lead := closed(ansi.Truncate(line, pw, ""))
	parts := wrapHang(ansi.TruncateLeft(line, pw, ""), w-pw, hangOf(plain[len(bar):]))
	for i := range parts {
		parts[i] = lead + parts[i]
	}
	return parts
}
