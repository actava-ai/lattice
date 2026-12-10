package gridview

// The accounts page: A, or a click on the accounts
// line, opens it over the whole view. One entry per account in the
// registry's order: its head line, a bar per allowance window in one
// column for every entry so they compare by eye, how old the reading is,
// then why the account is not ok and the command that fixes it. The
// dashboard is a narrow pane (54 columns of a 120-column terminal), so
// nothing here is cut: a row with no room shortens its bar, then puts its
// words under it. Opening the page reads nothing: r reads the quota again
// (accounts_read.go).

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/theme"
)

// A quota bar is quotaBarW cells when every row of the page has room for
// it beside its words, quotaBarShort when one does not: the dashboard is
// 45% of the terminal, 54 columns of a 120-column one. A window's name
// takes at most quotaNameMax columns.
const (
	quotaBarW     = 20
	quotaBarShort = 10
	quotaNameMax  = 11
)

// barCells is how many of barW cells a share fills: a share above zero
// draws at least one.
func barCells(level float64, barW int) int {
	n := int(math.Round(level * float64(barW)))
	if level > 0 && n == 0 {
		n = 1
	}
	return min(n, barW)
}

// rowColor is the colour of a window's bar and words: dim once its
// reading is over an hour old, else as on the line.
func rowColor(w accounts.Window, now time.Time) string {
	if now.Sub(w.At) > accounts.StaleAfter {
		return theme.Idle
	}
	return quotaColor(w)
}

// quotaLayout is how the page sets its window rows, the same for every
// entry so the bars start in one column and share one scale: the name
// column's width, the bar's, and the columns a line may take.
type quotaLayout struct{ nameW, barW, width int }

// barCol is the column the bars start in.
func (l quotaLayout) barCol() int { return 4 + l.nameW + 2 }

// beside says words fit on a bar's own row.
func (l quotaLayout) beside(words string) bool {
	return l.barCol()+l.barW+2+lipgloss.Width(words) <= l.width
}

// rowWords are a window's words on the page: its share and reset, and
// its own age when it was read before the entry's newest reading.
func rowWords(e accounts.Entry, w accounts.Window, now time.Time) string {
	return w.Words(now) + e.WindowAge(w, now)
}

// quotaLayoutOf fits the rows of es in width columns. The bars are long
// unless a row has room for its words beside the short bar and not
// beside the long one: then every bar is short, so that row stays one
// line. A row with room beside neither goes under its bar whatever the
// length, and does not shorten the others.
func quotaLayoutOf(es []accounts.Entry, width int, now time.Time) quotaLayout {
	lay := quotaLayout{barW: quotaBarW, width: width}
	var words []string
	for _, e := range es {
		if e.Quota == nil || !accounts.Metered(e.Kind) {
			continue
		}
		for _, w := range e.Quota.Windows {
			lay.nameW = max(lay.nameW, min(lipgloss.Width(w.Name), quotaNameMax))
			if !w.Passed(now) {
				words = append(words, rowWords(e, w, now))
			}
		}
	}
	short := lay
	short.barW = quotaBarShort
	if lay.barCol()+lay.barW > width { // the long bar alone passes the pane
		return short
	}
	for _, w := range words {
		if !lay.beside(w) && short.beside(w) {
			return short
		}
	}
	return lay
}

// nbsp joins words that must stay on one line: a wrap never breaks at it.
const nbsp = "\u00a0"

// phrases is words with each phrase between commas made unbreakable, so
// a wrap breaks only after a comma: "42% used," then "resets Thu 09:00",
// never "resets Thu" then "09:00".
func phrases(words string) string {
	return strings.ReplaceAll(strings.ReplaceAll(words, " ", nbsp), ","+nbsp, ", ")
}

// under is text in color from the bars' column on, wrapped at its
// breakable spaces to the layout's width.
func (l quotaLayout) under(text, color string) []string {
	var out []string
	for _, part := range wrapText(text, max(l.width-l.barCol(), 12)) {
		out = append(out, strings.Repeat(" ", l.barCol())+fg(color).Render(strings.ReplaceAll(part, nbsp, " ")))
	}
	return out
}

// quotaRow is one window under its account: its name, its bar and its
// words. Words with no room beside the bar go on the lines under it,
// from the bar's column, broken after a comma, never cut and never
// inside a phrase. A window whose
// reset time has passed draws no bar and no share: an empty bar would
// claim 0%.
func quotaRow(e accounts.Entry, w accounts.Window, lay quotaLayout, now time.Time) []string {
	name := "    " + fg(theme.Subtext0).Render(fmt.Sprintf("%-*s", lay.nameW, clip(w.Name, lay.nameW))) + "  "
	if w.Passed(now) { // only its clock is unbreakable: the sentence is longer than a narrow pane
		clock := accounts.Clock(w.Resets, now)
		rows := lay.under(strings.Replace(w.Words(now), clock, phrases(clock), 1), theme.Idle)
		rows[0] = name + strings.TrimLeft(rows[0], " ")
		return rows
	}
	color, n, words := rowColor(w, now), barCells(w.Level(), lay.barW), rowWords(e, w, now)
	bar := name + fg(color).Render(strings.Repeat("█", n)) + fg(theme.Gone).Render(strings.Repeat("░", lay.barW-n))
	if lay.beside(words) {
		return []string{bar + "  " + fg(color).Render(words)}
	}
	return append([]string{bar}, lay.under(phrases(words), color)...)
}

// quotaRows are an entry's quota: a row per window and the reading's
// age, an API key's spend, or that it was never read. While a read of it
// runs, a static "reading…" stands where the age was.
func (m *Model) quotaRows(e accounts.Entry, lay quotaLayout, now time.Time) []string {
	dim, wrap := fg(theme.Idle), lay.width-4
	if !accounts.Metered(e.Kind) {
		return indent(e.PayLine(), wrap, theme.Subtext0)
	}
	var out []string
	if e.Quota.Read() {
		for _, w := range e.Quota.Windows {
			out = append(out, quotaRow(e, w, lay, now)...)
		}
		if len(e.Quota.Windows) == 0 {
			out = append(out, "    "+fg(theme.Subtext0).Render(accounts.NoQuota))
		}
	}
	switch {
	case m.acctReading[e.Name]:
		out = append(out, "    "+dim.Render("reading…"))
	case e.Quota.Read():
		out = append(out, "    "+dim.Render("read "+accounts.Ago(now.Sub(e.Quota.At))))
	default: // wrapped, not cut by the pane's edge
		out = append(out, indent("quota not read yet, r reads it", wrap, theme.Idle)...)
	}
	return append(out, indent(e.FailedLine(now), wrap, theme.Idle)...)
}

// acctHead is an entry's head: its glyph and name, its kind, its cells
// and cap, and its state, with " · " between them on one line. On a pane
// too narrow for that, the cells and the state go on a second line,
// indented under the name; narrower still, each part that has no room
// starts a line. None is cut.
func acctHead(e accounts.Entry, width int, now time.Time) []string {
	lk := acctLook(e.State)
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	sub := fg(theme.Subtext0)
	parts := []string{fg(lk.Color()).Render(lk.Glyph) + " " + bold.Render(e.Name), sub.Render(accounts.KindName(e.Kind))}
	if e.Kind != accounts.Machine { // no campaign unit runs under this machine's login: no cells, no cap
		parts = append(parts, sub.Render(fmt.Sprintf("%d running, %s", e.Running, e.Limit())))
	}
	parts = append(parts, fg(lk.Color()).Render(e.Word(now)))
	sep := sub.Render(" · ")
	one, first, second := strings.Join(parts, sep), strings.Join(parts[:2], sep), "    "+strings.Join(parts[2:], sep)
	switch {
	case lipgloss.Width(one) <= width:
		return []string{one}
	case lipgloss.Width(first) <= width && lipgloss.Width(second) <= width:
		return []string{first, second}
	}
	out := []string{parts[0]}
	for _, p := range parts[1:] {
		if last := &out[len(out)-1]; lipgloss.Width(*last)+3+lipgloss.Width(p) <= width {
			*last += sep + p
			continue
		}
		out = append(out, "    "+p)
	}
	return out
}

// acctLines are the accounts page's lines: an entry per account, its
// head, its quota, then why it is not ok and what fixes it, wrapped.
func (m *Model) acctLines() []string {
	es := m.snap.Accounts
	if len(es) == 0 {
		return []string{fg(theme.Subtext0).Render("no accounts to show")}
	}
	now, width := m.acctNow(), max(m.textW(), 20)
	lay, w := quotaLayoutOf(es, width, now), width-4
	var out []string
	for i, e := range es {
		if i > 0 {
			out = append(out, "")
		}
		out = append(out, acctHead(e, width, now)...)
		out = append(out, m.quotaRows(e, lay, now)...)
		if e.Kind == accounts.Machine {
			out = append(out, indent(accounts.MachineNote, w, theme.Subtext0)...)
		}
		out = append(out, indent(e.Reason, w, theme.Subtext0)...)
		out = append(out, indent(e.Fix, w, theme.Text)...)
	}
	return out
}

// indent is text wrapped to w columns, each line indented under its
// account's name; none for no text.
func indent(text string, w int, color string) []string {
	if text == "" {
		return nil
	}
	var out []string
	for _, l := range wrapText(text, w) {
		out = append(out, "    "+fg(color).Render(l))
	}
	return out
}

// acctTitle heads the page: how many accounts are signed in, or that
// there is only this machine's own login.
func (m *Model) acctTitle() string {
	n := 0
	for _, e := range m.snap.Accounts {
		if e.Kind != accounts.Machine {
			n++
		}
	}
	if n == 0 { // this machine's own login is listed, and is not "signed in"
		return "Accounts · this machine only"
	}
	return fmt.Sprintf("Accounts · %d signed in", n)
}

// acctView draws the accounts page.
func (m *Model) acctView() string {
	lines := m.acctLines()
	top := min(m.acctTop, max(0, len(lines)-m.pageRows()))
	// esc first and kept the longest, then the way to every key; the hint
	// to r shortens before anything else goes, and where the page is
	// scrolled to, at the right end, is the first to go.
	help := []hk{{key: "esc", text: "Esc back", keep: true}, {text: "↑↓ scroll"}}
	help = append(help, m.readHelp(max(m.w-2, 1)-helpWidth(withKeys(help)))...)
	return m.page(m.acctTitle(), nil, lines, top, withKeys(help), m.where(top, len(lines)))
}

func (m *Model) acctScroll(d int) {
	last := max(0, len(m.acctLines())-m.pageRows())
	m.acctTop = max(0, min(m.acctTop+d, last))
}
