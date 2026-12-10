package findings

import (
	"fmt"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
)

// Who is the unit that wrote a finding, else (a pool's) its agent.
func (f Finding) Who() string { return who(f.Discovery) }

// WhoOf is Who for a record: its unit, else (a pool's) its agent.
func WhoOf(d pool.Discovery) string { return who(d) }

func who(d pool.Discovery) string {
	if d.Unit != "" {
		return d.Unit
	}
	return d.Agent
}

// Line is a finding as one line of text for a terminal or an agent:
// "<★|⚠| > <short id> <unit> <hh:mm> <headline>[ (evidence)]", and for a finding that is no
// longer open " — <status>: <why>". ★ marks an open high one, ⚠ a blocker.
func Line(f Finding) string {
	mark := " "
	switch {
	case f.Status == Open && f.Importance == pool.High:
		mark = "★"
	case f.Kind == KindBlocker:
		mark = "⚠"
	}
	s := fmt.Sprintf("%s %s %s %s %s", mark, f.Short, f.Who(), f.At.Local().Format("15:04"), f.Headline)
	if f.Evidence != "" {
		s += " (" + f.Evidence + ")"
	}
	return s + Withdrawn(f)
}

// Withdrawn is the " — <status>: <why>" a finding that is no longer open
// ends with; "" for an open one.
func Withdrawn(f Finding) string {
	if f.Status == Open {
		return ""
	}
	if f.Why == "" {
		return " — " + f.Status
	}
	return " — " + f.Status + ": " + f.Why
}

// Text is the lines of fs: only the open ones, or with all every one;
// limit > 0 keeps the first that many. "" when nothing is left.
func Text(fs []Finding, all bool, limit int) string {
	var b strings.Builder
	n := 0
	for _, f := range fs {
		if !all && f.Status != Open {
			continue
		}
		if limit > 0 && n >= limit {
			break
		}
		n++
		b.WriteString(Line(f) + "\n")
	}
	return b.String()
}
