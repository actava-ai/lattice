package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/actava-ai/lattice/internal/lattice"
)

// One help renderer for every command: lattice --help groups the
// commands, every command's --help has the same shape, and a typo gets a
// hint instead of the whole list.

// helpPrinter writes help text: bold headings and dim descriptions on a
// colour terminal, plain text otherwise, wrapped to width.
type helpPrinter struct {
	w     io.Writer
	width int
	color bool
	link  bool // OSC-8 hyperlinks
}

// newHelpPrinter styles for w: colour only on a terminal with NO_COLOR
// unset and TERM not dumb, or with FORCE_COLOR set; the terminal's width,
// else 80, at most 100.
func newHelpPrinter(w io.Writer) helpPrinter {
	p := helpPrinter{w: w, width: 80}
	f, ok := w.(*os.File)
	tty := ok && term.IsTerminal(int(f.Fd()))
	if tty {
		if cols, _, err := term.GetSize(int(f.Fd())); err == nil && cols >= 40 {
			p.width = min(cols, 100)
		}
	}
	plain := os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb"
	p.color = tty && !plain || os.Getenv("FORCE_COLOR") != ""
	p.link = tty && os.Getenv("TERM") != "dumb"
	return p
}

func (p helpPrinter) bold(s string) string {
	if !p.color {
		return s
	}
	return "\x1b[1m" + s + "\x1b[22m"
}

func (p helpPrinter) dim(s string) string {
	if !p.color {
		return s
	}
	return "\x1b[2m" + s + "\x1b[22m"
}

func (p helpPrinter) line(s string) { fmt.Fprintln(p.w, strings.TrimRight(s, " ")) }

func (p helpPrinter) heading(s string) {
	p.line("")
	p.line(p.bold(s))
}

// para writes text wrapped to the width at indent.
func (p helpPrinter) para(text string, indent int) {
	pad := strings.Repeat(" ", indent)
	for _, l := range wrapWords(text, p.width-indent) {
		p.line(pad + l)
	}
}

// rows writes name and description pairs, the descriptions dim and lined
// up two columns after the longest name; a description too long for the
// line wraps under itself. Names longer than maxCol put the description on
// the next line.
func (p helpPrinter) rows(rows [][2]string, maxCol int) {
	col := 0
	for _, r := range rows {
		if w := ansi.StringWidth(r[0]); w <= maxCol {
			col = max(col, w)
		}
	}
	at := 2 + col + 2
	for _, r := range rows {
		desc := wrapWords(r[1], p.width-at)
		name := "  " + r[0]
		if ansi.StringWidth(r[0]) > col {
			p.line(name)
			name = ""
		}
		for i, d := range desc {
			lead := strings.Repeat(" ", at)
			if i == 0 && name != "" {
				lead = name + strings.Repeat(" ", at-ansi.StringWidth(name))
			}
			p.line(lead + p.dim(d))
		}
		if len(desc) == 0 && name != "" {
			p.line(name)
		}
	}
}

// items writes command lines, each with its description dim and indented
// under it, as the examples are.
func (p helpPrinter) items(items [][2]string) {
	for _, it := range items {
		for i, l := range wrapWords(it[0], p.width-4) {
			p.line(strings.Repeat(" ", 2+2*min(i, 1)) + l)
		}
		for _, d := range wrapWords(it[1], p.width-6) {
			p.line("      " + p.dim(d))
		}
	}
}

// usage writes synopsis lines after "Usage: lattice ", each wrapped under
// its own arguments when it is too wide.
func (p helpPrinter) usage(lines []string) {
	for i, u := range lines {
		lead := "       "
		if i == 0 {
			lead = p.bold("Usage:") + " "
		}
		cmd, args, _ := strings.Cut(u, " ")
		indent := 7 + len("lattice "+cmd+" ")
		for j, l := range wrapWords(args, p.width-indent) {
			if j == 0 {
				p.line(lead + "lattice " + cmd + " " + l)
				continue
			}
			p.line(strings.Repeat(" ", indent) + l)
		}
		if args == "" {
			p.line(lead + "lattice " + cmd)
		}
	}
}

// docsLine ends every help: where the flags and the docs are.
func (p helpPrinter) docsLine(first string) {
	url := docsURL
	if p.link {
		url = ansi.SetHyperlink(docsURL) + docsURL + ansi.ResetHyperlink()
	}
	p.line("")
	if ansi.StringWidth(first+" Docs: "+docsURL) > p.width {
		p.line(first)
		p.line("Docs: " + url)
		return
	}
	p.line(first + " Docs: " + url)
}

// writeTopHelp is lattice --help: the commands under their sections, the
// rarely used ones as one More line (all: every command with its line),
// examples, and where to read more.
func writeTopHelp(p helpPrinter, all bool) {
	head := "lattice"
	if lattice.Version != "" {
		head += " " + lattice.Version
	}
	p.line(head + ": the agent harness for scientific discovery")
	p.line("")
	p.line(p.bold("Usage:") + " lattice <command> [flags]")
	for _, sec := range helpSections {
		var rows [][2]string
		var names []string
		for _, d := range cmdDocs {
			if d.section == sec {
				rows = append(rows, [2]string{d.name, d.short})
				names = append(names, d.name)
			}
		}
		switch {
		case len(rows) == 0:
		case sec == secAll && !all:
		case sec == secMore && !all:
			p.line("")
			more := strings.Join(names, " ") + " (lattice help --all lists every command)"
			for i, l := range wrapWords(more, p.width-6) {
				lead := "      "
				if i == 0 {
					lead = p.bold("More:") + " "
				}
				p.line(lead + l)
			}
		default:
			p.heading(sec)
			p.rows(rows, 12)
		}
	}
	p.heading("Examples")
	p.items(topExamples)
	p.docsLine("Run lattice <command> --help for its flags.")
}

// writeCmdHelp is one command's help: usage, what it does, its
// subcommands, its flags (from fs, when there is one) and examples.
func writeCmdHelp(p helpPrinter, d cmdDoc, fs *flag.FlagSet) {
	usage := d.usage
	if len(usage) == 0 {
		usage = []string{d.name + " <command> ..."}
	}
	p.usage(usage)
	if d.about != "" {
		p.line("")
		p.para(capitalize(d.about), 0)
	}
	subs := d.subs
	if d.subsFrom != "" {
		subs = usageSubs(d.subsFrom, d.name)
	}
	if len(subs) > 0 {
		p.heading("Commands")
		if longest(subs) <= 30 {
			p.rows(subs, 30)
		} else {
			p.items(subs)
		}
	}
	if fs != nil && hasFlags(fs) {
		p.heading("Flags")
		p.rows(flagRows(fs), 24)
	}
	if len(d.examples) > 0 {
		p.heading("Examples")
		p.items(d.examples)
	}
	next := "Run lattice --help for every command."
	if d.subsFrom != "" {
		next = "Run lattice " + d.name + " <command> --help for one command."
	}
	p.docsLine(next)
}

// writeSubHelp is the help of one subcommand of a group with a usage text
// of its own, such as lattice campaign run --help.
func writeSubHelp(p helpPrinter, d cmdDoc, sub, example string) {
	var mine [][2]string
	for _, s := range usageSubs(d.subsFrom, d.name) {
		if w, _, _ := strings.Cut(s[0], " "); w == sub {
			mine = append(mine, s)
		}
	}
	var usage []string
	for _, s := range mine {
		usage = append(usage, d.name+" "+s[0])
	}
	p.usage(usage)
	for _, s := range mine {
		p.line("")
		p.para(capitalize(s[1]), 0)
	}
	if example != "" {
		ex, why, _ := strings.Cut(example, "   (")
		p.heading("Example")
		p.items([][2]string{{ex, strings.TrimSuffix(why, ")")}})
	}
	p.docsLine("Run lattice " + d.name + " --help for every " + d.name + " command.")
}

// capitalize starts a sentence written for a list line.
func capitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func longest(rows [][2]string) int {
	n := 0
	for _, r := range rows {
		n = max(n, ansi.StringWidth(r[0]))
	}
	return n
}

func hasFlags(fs *flag.FlagSet) bool {
	n := 0
	fs.VisitAll(func(*flag.Flag) { n++ })
	return n > 0
}

// flagRows are fs's flags as help shows them: --name (or -n) and the kind
// of value it takes, then what it does and its default.
func flagRows(fs *flag.FlagSet) [][2]string {
	var rows [][2]string
	fs.VisitAll(func(fl *flag.Flag) {
		kind, usage := flag.UnquoteUsage(fl)
		name := "--" + fl.Name
		if len(fl.Name) == 1 {
			name = "-" + fl.Name
		}
		if kind != "" {
			name += " " + kind
		}
		if def := fl.DefValue; !slices.Contains([]string{"", "false", "0", "0s"}, def) {
			if kind == "string" {
				def = fmt.Sprintf("%q", def)
			}
			usage += " (default " + def + ")"
		}
		rows = append(rows, [2]string{name, usage})
	})
	return rows
}

// wrapWords breaks text into lines at most width wide, at spaces; a word
// wider than width gets a line of its own.
func wrapWords(text string, width int) []string {
	width = max(width, 20)
	var lines []string
	cur := ""
	for w := range strings.FieldsSeq(text) {
		switch {
		case cur == "":
			cur = w
		case ansi.StringWidth(cur)+1+ansi.StringWidth(w) <= width:
			cur += " " + w
		default:
			lines = append(lines, cur)
			cur = w
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// splitUsage splits a usage text written as "usage: lattice x ...", more
// "lattice x" lines, then prose, into its synopsis lines (after "lattice ")
// and the prose as one paragraph.
func splitUsage(text string) ([]string, string) {
	var syn, prose []string
	for l := range strings.Lines(text) {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "usage:"))
		if s, ok := strings.CutPrefix(t, "lattice "); ok && len(prose) == 0 {
			syn = append(syn, s)
			continue
		}
		prose = append(prose, t)
	}
	return syn, strings.Join(prose, " ")
}

// usageSubs reads the subcommands of a group's usage text: each line
// indented two spaces is a synopsis (after "lattice <name> ", if written)
// and, two spaces on, what it does; deeper lines go on with that.
func usageSubs(text, name string) [][2]string {
	var subs [][2]string
	for i, l := range slices.Collect(strings.Lines(text)) {
		l = strings.TrimRight(l, "\n")
		indented := strings.HasPrefix(l, "  ")
		deeper := strings.HasPrefix(l, "   ")
		switch {
		case i == 0 || !indented && l != "":
		case deeper && len(subs) > 0:
			s := &subs[len(subs)-1]
			s[1] = strings.TrimSpace(s[1] + " " + strings.TrimSpace(l))
		case indented && !deeper:
			t := strings.TrimPrefix(strings.TrimSpace(l), "lattice "+name+" ")
			syn, desc, _ := strings.Cut(t, "  ")
			subs = append(subs, [2]string{syn, strings.TrimSpace(desc)})
		}
	}
	return subs
}
