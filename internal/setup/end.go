package setup

import (
	"context"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// nextRow is one Next steps row: what was set, or what was left and the
// command that does it later.
type nextRow struct {
	done              bool
	name, detail, cmd string
}

// left is a row for what was left for later, with its command.
func left(name, cmd string) nextRow {
	return nextRow{name: name, detail: "left for later", cmd: cmd}
}

// nextRows are the Next steps rows for this run.
func (r *runner) nextRows() []nextRow {
	out := []nextRow{{done: r.claude.Level == OK, name: "Claude Code", detail: r.claude.Detail, cmd: r.claude.Fix}}
	if r.ans.perm != "" {
		profile := r.ans.profile
		if profile == "" {
			profile = r.cur.Profile
		}
		row := nextRow{done: true, name: "Local agents", detail: permSaid(r.ans.perm)}
		if profile != "" {
			row.name, row.detail = "Default agent", profile+", "+row.detail
		}
		out = append(out, row)
	}
	for _, a := range r.agents {
		if !a.Installed && slices.Contains(r.ans.agents, a.Command) {
			out = append(out, nextRow{name: a.Command, detail: "not installed", cmd: a.Install})
		}
	}
	switch {
	case r.ans.newPool():
		out = append(out, nextRow{done: true, name: "Campaigns", detail: providerName(r.ans.provider) + ", pool " + r.ans.pool})
	case r.ans.campaigns == "keep":
		p := r.cur.Pools[0]
		out = append(out, nextRow{done: true, name: "Campaigns", detail: providerName(p.Provider) + ", pool " + p.Name})
	default:
		return append(out, left("Campaigns", "lattice setup campaigns"))
	}
	as, _ := r.env.Accounts()
	if a, ok := anthropicAccount(as); ok || len(r.ans.added) > 0 {
		name := a.Name
		if len(r.ans.added) > 0 {
			name = strings.Join(r.ans.added, ", ")
		}
		return append(out, nextRow{done: true, name: "Accounts", detail: name})
	}
	return append(out, left("Accounts", "lattice setup accounts"))
}

// nextLines are the rows in two columns, the names padded to the longest,
// a command after its row's detail.
func (r *runner) nextLines(rows []nextRow) []string {
	w, gw := 0, 0
	glyph := func(s nextRow) string {
		if s.done {
			return r.st.glyph(OK)
		}
		return r.st.glyph(Skip)
	}
	for _, s := range rows {
		w, gw = max(w, lipgloss.Width(s.name)), max(gw, lipgloss.Width(glyph(s)))
	}
	var lines []string
	for _, s := range rows {
		g := glyph(s)
		line := g + strings.Repeat(" ", gw-lipgloss.Width(g)+1) + r.st.text(s.name) + strings.Repeat(" ", w-lipgloss.Width(s.name)) + "  " + r.st.idle(s.detail)
		if s.cmd != "" {
			line += "  " + r.st.fixLine(s.cmd)
		}
		lines = append(lines, line)
	}
	return lines
}

// tips are things to try in the grid.
var tips = []string{
	"Type a task into Claude on the left; it starts the agents.",
	"Alt-arrows move between panes; Alt-z zooms one.",
}

// nextSteps is the last screen: a Next steps note of what was set and what
// was left with its command, two tips, then the outro: Enter opens the
// grid and q quits.
func (r *runner) nextSteps(ctx context.Context) (Result, error) {
	lines := append(r.nextLines(r.nextRows()), "")
	for _, t := range tips {
		lines = append(lines, r.st.idle(t))
	}
	r.note("Next steps", theme.Working, lines)
	r.flush()
	r.end(r.st.bold("Ready.") + " " + r.st.text("Enter opens the grid"+r.st.sep()+"q quits"))
	k, err := r.key(ctx, string(Enter)+"q")
	return Result{OpenGrid: err == nil && k == Enter}, nil
}

// end closes the rail: `└  text`, a │ line above it.
func (r *runner) end(text string) {
	r.space()
	r.say(r.st.closing(text))
}
