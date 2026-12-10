package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/team"
	"github.com/actava-ai/lattice/internal/termui"
)

// writeLsRich is lattice ls on a terminal: rows in name order,
// the status as glyph and word in its colour, the last line cut to the
// width, PANE then DRIVER leaving a narrow terminal, and a legend of the
// counts. A pipe gets writeLs's columns.
func writeLsRich(out io.Writer, o *termui.Out, as []*board.Agent, teams map[string]team.Info) error {
	if len(as) == 0 {
		_, err := fmt.Fprintln(out, "No agents yet. Start one: "+o.Accent("lattice spawn <name> claude ."))
		return err
	}
	as = slices.Clone(as)
	slices.SortFunc(as, func(a, b *board.Agent) int { return strings.Compare(a.Name, b.Name) })
	withTeam := slices.ContainsFunc(as, func(a *board.Agent) bool { return teams[a.Name].Team != "" })
	withWhere := slices.ContainsFunc(as, func(a *board.Agent) bool { return a.Where != "" })
	cols := []termui.Column{{Head: "name"}}
	if withTeam {
		cols = append(cols, termui.Column{Head: "team"})
	}
	cols = append(cols, termui.Column{Head: "profile"}, termui.Column{Head: "driver", Drop: 2})
	if withWhere {
		cols = append(cols, termui.Column{Head: "where"})
	}
	cols = append(cols, termui.Column{Head: "status", Status: true}, termui.Column{Head: "for", Right: true},
		termui.Column{Head: "pane", Drop: 1}, termui.Column{Head: "last line", Flex: true})
	t := termui.Table{Cols: cols}
	counts := map[string]int{}
	for _, a := range as {
		counts[a.Status]++
		row := []string{a.Name}
		if withTeam {
			cell := ""
			if ti := teams[a.Name]; ti.Team != "" {
				cell = o.Hue(ti.Color, teamMark) + " " + ti.Team
			}
			row = append(row, cell)
		}
		row = append(row, a.Profile, a.DriverName())
		if withWhere {
			row = append(row, a.WhereName())
		}
		row = append(row, a.Status, time.Since(a.StatusSince).Round(time.Second).String(), a.PaneID, oneLine(a.LastLine))
		t.Rows = append(t.Rows, row)
	}
	if _, err := io.WriteString(out, o.Render(t)); err != nil {
		return fmt.Errorf("ls: %w", err)
	}
	_, err := fmt.Fprintln(out, "\n"+o.Legend(counts))
	return err
}

// oneLine is a screen line fit for one cell: no escapes, no control
// characters, spaces collapsed.
func oneLine(s string) string {
	s = ansi.Strip(s)
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// writeInfoRich is lattice info on a terminal: `key  value` rows aligned,
// keys dim, empty fields left out; a long value wraps under itself.
func writeInfoRich(out io.Writer, o *termui.Out, info string) {
	type kv struct{ k, v string }
	var rows []kv
	col := 0
	for line := range strings.SplitSeq(strings.TrimRight(info, "\n"), "\n") {
		k, v, ok := strings.Cut(line, ": ")
		if !ok && len(rows) > 0 { // a value that ran onto a second line
			rows[len(rows)-1].v += " " + strings.TrimSpace(line)
			continue
		}
		if strings.TrimSpace(v) == "" {
			continue
		}
		rows = append(rows, kv{k, v})
		col = max(col, ansi.StringWidth(k))
	}
	indent := strings.Repeat(" ", col+2)
	for _, r := range rows {
		if word, rest, _ := strings.Cut(r.v, " "); r.k == "status" && o.Glyph(word) != "" {
			r.v = o.Status(word) + " " + rest
		}
		lines := termui.Wrap(r.v, max(o.Width-col-2, 20))
		fmt.Fprintln(out, o.Dim(r.k)+strings.Repeat(" ", col-ansi.StringWidth(r.k)+2)+lines[0])
		for _, l := range lines[1:] {
			fmt.Fprintln(out, indent+l)
		}
	}
}

// confirm prints a command's success line: on a terminal `✓ rich`; in a
// pipe plain, as it always was ("" prints nothing there).
func confirm(plain, rich string) {
	if o := termui.New(os.Stdout); o.Rich {
		o.Confirm(os.Stdout, rich)
		return
	}
	if plain != "" {
		fmt.Println(plain)
	}
}

// capital is s with its first letter upper case, for a confirmation.
func capital(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}
