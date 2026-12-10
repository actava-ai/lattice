package gridview

// The reader: a report full screen (R), wrapped to the terminal and
// scrolled with the arrows, space and b, g and G, or the wheel; esc or q
// goes back (keys.go). The unit view (unit.go), the accounts page and the
// Keys page are drawn the same way.

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// reader is a page of text read in full. key is the key that closes it
// besides Esc and q: "R" for the report, and for a finding's history,
// which h opened, as it always has; "" for what's new, whose g scrolls on
// the page.
type reader struct {
	title, text, key string
	top              int
	// hang indents a wrapped line's other rows under its text, after its
	// first hang columns (what's new: under the entry, past its date).
	hang int
}

type readerMsg struct {
	text string
	err  error
}

// openReport loads the source's report into the reader.
func (m *Model) openReport() tea.Cmd {
	rp, ok := m.src.(Reporter)
	if !ok || m.snap.Report == "" {
		return nil
	}
	m.note = "opening the report…"
	ctx := m.ctx
	return func() tea.Msg {
		text, err := rp.Report(ctx)
		return readerMsg{text, err}
	}
}

func (m *Model) readerOpened(msg readerMsg) {
	m.note = ""
	if msg.err != nil {
		m.note = "report: " + msg.err.Error()
		return
	}
	m.reader = &reader{title: "Report · " + m.fullTitle(), text: msg.text, key: "R"}
}

// readerLines is the report wrapped to the screen.
func (m *Model) readerLines() []string {
	if m.reader.hang > 0 {
		return wrapHang(m.reader.text, m.textW(), m.reader.hang)
	}
	return wrapText(m.reader.text, m.textW())
}

// textW is the width text is wrapped to in a full-screen page.
func (m *Model) textW() int { return max(m.w-4, 20) }

// StripControl is s without control characters (a BEL, a backspace, a
// carriage return in mid-line), which would move the cursor or sound the
// bell when a report's text is drawn.
func StripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// wrapText is text wrapped to w columns, its blank lines kept, tabs made
// spaces and escape codes dropped: nothing is cut. A line's wrapped rows
// keep its indent, and a path breaks after a "/", not in a name.
func wrapText(text string, w int) []string { return wrapHang(text, w, -1) }

// wrapHang is wrapText with a line's other rows indented hang columns
// when its text starts there after two blanks (an entry of what's new,
// past its date), else as far as its own indent.
func wrapHang(text string, w, hang int) []string {
	var out []string
	for l := range strings.SplitSeq(strings.TrimRight(text, "\n"), "\n") {
		l = strings.TrimRight(StripControl(strings.ReplaceAll(ansi.Strip(l), "\t", "    ")), " ")
		if l == "" {
			out = append(out, "")
			continue
		}
		ind := len(l) - len(strings.TrimLeft(l, " "))
		if rs := []rune(l); hang > 1 && len(rs) > hang && string(rs[hang-2:hang]) == "  " {
			ind = hang // a column of text starts there
			if w-hang < hangMin {
				ind = 2 // too narrow a column: under the date, a little in
			}
		}
		out = append(out, wrapRows(l, w, min(ind, w/2))...)
	}
	return out
}

// hangMin is the narrowest column wrapHang hangs text in.
const hangMin = 30

// wrapRows is one line of text wrapped to w columns, its rows after the
// first indented ind columns. A row breaks at a blank or after a "/", and
// in a word only when the word is longer than a row: never at a path's
// hyphen ("claude-" / "501").
func wrapRows(l string, w, ind int) []string {
	var out []string
	pad := ""
	for rest := l; rest != ""; pad = strings.Repeat(" ", ind) {
		row := firstRow(rest, max(w-len(pad), 1))
		out = append(out, pad+strings.TrimRight(row, " "))
		rest = strings.TrimLeft(rest[len(row):], " ")
	}
	return out
}

// firstRow is the start of s that fits w columns: up to its last blank or
// "/" that fits, else w columns of it. A path's leading "/" goes with the
// path, not alone at a row's end.
func firstRow(s string, w int) string {
	if ansi.StringWidth(s) <= w {
		return s
	}
	cut, brk, width, text := 0, 0, 0, false
	for i, r := range s {
		rw := ansi.StringWidth(string(r))
		if width+rw > w {
			break
		}
		width += rw
		cut = i + len(string(r))
		switch {
		case r == ' ' && text:
			brk = i // the blank goes, at the end of the row; an indent's blanks are no break
		case r == '/' && i > 0 && s[i-1] != ' ':
			brk = cut
		}
		text = text || r != ' '
	}
	switch {
	case text && cut < len(s) && s[cut] == ' ': // a word that ends at the row's end
		brk = cut
	case brk == 0:
		brk = max(cut, len(string([]rune(s)[0])))
	}
	return s[:brk]
}

// pageRows is the rows a page's text gets: all but the title, the blank
// row under it and the help.
func (m *Model) pageRows() int { return max(m.h-3, 1) }

func (m *Model) readerScroll(d int) {
	last := max(0, len(m.readerLines())-m.pageRows())
	m.reader.top = max(0, min(m.reader.top+d, last))
}

// readerView draws the report.
func (m *Model) readerView() string {
	lines := m.readerLines()
	top := min(m.reader.top, max(0, len(lines)-m.pageRows()))
	help := []hk{{key: "esc", text: "Esc back", keep: true}, {key: "", text: "↑↓ scroll"}, {key: "", text: "Space/b page"}, {key: "g", text: "g start"}, {key: "G", text: "G end"}}
	return m.page(m.reader.title, nil, lines, top, withKeys(help), m.where(top, len(lines)))
}

// where is how far down a page of n lines from top is.
func (m *Model) where(top, n int) string { return m.whereIn(m.pageRows(), top, n) }

// whereIn is where with rows lines on screen.
func (m *Model) whereIn(rows, top, n int) string {
	if n > rows {
		return Count(min(100, (top+rows)*100/n)) + "%"
	}
	return allOfIt
}

// allOfIt is a page's position when nothing of it is out of sight.
const allOfIt = "all of it"

// page draws a full-screen page: its title, the pinned lines under it
// (a blank row when there are none), the lines from top (markdown
// headings and ── sections ── bold, file dividers dim) and the help bar,
// which ends with pos, how far the page is scrolled.
func (m *Model) page(title string, pinned, lines []string, top int, help []hk, pos string) string {
	rows := m.pageRows() - max(0, len(pinned)-1)
	head := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text)).Render(" " + title)
	var b strings.Builder
	b.WriteString(ansi.Truncate(head, m.w-1, "…") + "\n")
	for _, l := range pinned {
		b.WriteString("  " + fg(theme.Text).Render(ansi.Truncate(l, m.w-3, "…")) + "\n")
	}
	if len(pinned) == 0 {
		b.WriteString("\n")
	}
	for _, l := range lines[top:min(len(lines), top+rows)] {
		st := fg(theme.Subtext0)
		switch t := strings.TrimSpace(l); {
		case strings.HasPrefix(t, "#"), strings.HasPrefix(t, "── "):
			st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
		case strings.HasPrefix(t, "==="):
			st = fg(theme.Idle)
		}
		b.WriteString("  " + st.Render(ansi.Truncate(l, m.w-3, "")) + "\n")
	}
	for range rows - min(rows, len(lines)-top) {
		b.WriteString("\n")
	}
	return b.String() + m.helpBar(help, pos, strings.Count(b.String(), "\n"))
}
