package setup

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// option is one row of a select or multi-select.
type option struct {
	value, label string
	hint         string // dim, after the label: on the cursor row only where the rows redraw
	tag          string // dim, right after the label on every row ("installed")
	rec          bool   // preselected, tagged "recommended"
}

// optionRows lays the rows out in columns: mark(i), the label (Text on
// the cursor row, dim on the others where the rows redraw), its tag, then
// the hint. enter marks the row Enter picks where rows are read by digit;
// there every row shows its hint.
func optionRows(s Style, opts []option, cur int, live, enter bool, mark func(i int) string) []string {
	tag := func(o option) string {
		if o.rec {
			return "recommended"
		}
		return o.tag
	}
	lw, tw := 0, 0
	for _, o := range opts {
		lw, tw = max(lw, lipgloss.Width(o.label)), max(tw, lipgloss.Width(tag(o)))
	}
	out := make([]string, len(opts))
	for i, o := range opts {
		label := s.text(o.label)
		if live && i != cur {
			label = s.idle(o.label)
		}
		cols := []string{label, s.idle(tag(o))}
		pad := []int{lw - lipgloss.Width(o.label), tw - lipgloss.Width(tag(o))}
		if o.hint != "" && (!live || i == cur) {
			cols = append(cols, s.idle(o.hint))
		}
		if enter && !live && i == cur {
			cols = append(cols, s.idle("Enter"))
		}
		out[i] = mark(i) + joinCols(cols, pad)
	}
	return out
}

// joinCols joins non-empty columns two spaces apart, each padded by pad
// when a column follows it.
func joinCols(cols []string, pad []int) string {
	last := len(cols) - 1
	for last >= 0 && cols[last] == "" {
		last--
	}
	var b strings.Builder
	for i := 0; i <= last; i++ {
		b.WriteString(cols[i])
		if i < last && i < len(pad) {
			b.WriteString(strings.Repeat(" ", pad[i]))
		}
		if i < last && (cols[i] != "" || (i < len(pad) && pad[i] > 0)) {
			b.WriteString("  ")
		}
	}
	return b.String()
}

// move steps the cursor up or down a list of n, wrapping.
func move(cur, n int, k rune) int {
	switch k {
	case KeyUp, 'k':
		return (cur - 1 + n) % n
	case KeyDown, 'j':
		return (cur + 1) % n
	}
	return cur
}

// digit is the row a digit key names, -1 for none.
func digit(k rune, n int) int {
	if k >= '1' && k <= '9' && int(k-'1') < n {
		return int(k - '1')
	}
	return -1
}

// selectPrompt picks one row: arrows or j/k and Enter; digits without a
// live terminal.
type selectPrompt struct {
	opts   []option
	cur    int
	refuse func(value string) []string // why a row cannot be chosen, nil for none
	why    []string                    // the refusal shown under the rows
}

// newSelect preselects def, else the recommended row, else the first.
func newSelect(opts []option, def string) *selectPrompt {
	p := &selectPrompt{opts: opts}
	for i, o := range opts {
		if o.rec && p.cur == 0 {
			p.cur = i
		}
	}
	for i, o := range opts {
		if def != "" && o.value == def {
			p.cur = i
		}
	}
	return p
}

func (p *selectPrompt) key(k rune, live bool) outcome {
	p.why = nil
	if i := digit(k, len(p.opts)); i >= 0 && !live {
		p.cur, k = i, Enter
	}
	if k == Enter {
		if p.refuse != nil {
			if p.why = p.refuse(p.value()); len(p.why) > 0 {
				return stay
			}
		}
		return done
	}
	p.cur = move(p.cur, len(p.opts), k)
	return stay
}

func (p *selectPrompt) lines(s Style, live bool) []string {
	rows := optionRows(s, p.opts, p.cur, live, true, func(i int) string {
		switch {
		case !live:
			return s.text(fmt.Sprint(i+1)) + " "
		case i == p.cur:
			return s.accent(s.g("on")) + " "
		}
		return s.idle(s.g("off")) + " "
	})
	for i, l := range p.why {
		if i == 0 {
			l = s.failed(l)
		} else {
			l = s.idle(l)
		}
		rows = append(rows, l)
	}
	return rows
}

func (p *selectPrompt) hint(s Style, live bool) []string {
	if !live {
		return []string{fmt.Sprintf("1-%d or Enter", len(p.opts))}
	}
	return []string{s.g("updown") + " move", "Enter choose"}
}

func (p *selectPrompt) answer() string { return p.opts[p.cur].label }
func (p *selectPrompt) value() string  { return p.opts[p.cur].value }

// multiPrompt ticks any rows: space ticks, a ticks all, Enter is done;
// digits tick without a live terminal.
type multiPrompt struct {
	opts []option
	on   []bool
	cur  int
}

func newMulti(opts []option, on []bool) *multiPrompt {
	p := &multiPrompt{opts: opts, on: make([]bool, len(opts))}
	copy(p.on, on)
	return p
}

func (p *multiPrompt) key(k rune, live bool) outcome {
	switch {
	case k == Enter:
		return done
	case k == Space:
		p.on[p.cur] = !p.on[p.cur]
	case k == 'a':
		all := true
		for _, v := range p.on {
			all = all && v
		}
		for i := range p.on {
			p.on[i] = !all
		}
	case !live && digit(k, len(p.opts)) >= 0:
		p.cur = digit(k, len(p.opts))
		p.on[p.cur] = !p.on[p.cur]
	default:
		p.cur = move(p.cur, len(p.opts), k)
	}
	return stay
}

func (p *multiPrompt) lines(s Style, live bool) []string {
	return optionRows(s, p.opts, p.cur, live, false, func(i int) string {
		g := s.g("untick")
		if p.on[i] {
			g = s.g("tick")
		}
		switch {
		case !live:
			return s.text(fmt.Sprint(i+1)) + " " + s.text(g) + " "
		case i == p.cur:
			return s.accent(g) + " "
		case p.on[i]:
			return s.text(g) + " "
		}
		return s.idle(g) + " "
	})
}

func (p *multiPrompt) hint(s Style, live bool) []string {
	if !live {
		return []string{fmt.Sprintf("1-%d ticks", len(p.opts)), "a all", "Enter done"}
	}
	return []string{s.g("updown") + " move", "Space tick", "a all", "Enter done"}
}

func (p *multiPrompt) values() []string {
	var out []string
	for i, o := range p.opts {
		if p.on[i] {
			out = append(out, o.value)
		}
	}
	return out
}

func (p *multiPrompt) answer() string {
	var out []string
	for i, o := range p.opts {
		if p.on[i] {
			out = append(out, o.label)
		}
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, ", ")
}
