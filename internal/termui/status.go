package termui

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/theme"
)

// look is a status as drawn: its glyph, an ASCII stand-in, and its colour.
type look struct {
	glyph, ascii string
	color        func() string
	dim          bool // idle and gone recede: the word is dim too
}

// looks are the agent statuses from the house style, then the states of a
// campaign and of its units, as the dashboard draws them.
var looks = map[string]look{
	"working":  {"►", ">", func() string { return theme.Working }, false},
	"waiting":  {"●", "*", func() string { return theme.Waiting }, false},
	"error":    {"✖", "x", func() string { return theme.Error }, false},
	"stuck":    {"⧗", "z", func() string { return theme.Stuck }, false},
	"idle":     {"○", "o", func() string { return theme.Idle }, true},
	"gone":     {"·", ".", func() string { return theme.Gone }, true},
	"queued":   {"‖", "=", func() string { return theme.Idle }, true},
	"starting": {"▸", ">", func() string { return theme.Working }, false},
	// a campaign's units
	"running": {"►", ">", func() string { return theme.Working }, false},
	"pending": {"·", ".", func() string { return theme.Idle }, true},
	"done":    {"■", "#", func() string { return theme.Idle }, true},
	"failed":  {"✖", "x", func() string { return theme.Error }, false},
	"skipped": {"–", "-", func() string { return theme.Gone }, true},
	// a campaign
	"finished":       {"■", "#", func() string { return theme.Idle }, true},
	"stopped":        {"■", "#", func() string { return theme.Idle }, true},
	"paused":         {"‖", "=", func() string { return theme.Waiting }, false},
	"budget":         {"●", "*", func() string { return theme.Waiting }, false},
	"runner stopped": {"●", "*", func() string { return theme.Waiting }, false},
}

// attention orders statuses for a legend: what needs the user first.
var attention = []string{"error", "failed", "waiting", "stuck", "runner stopped", "budget", "working", "running", "starting", "queued", "pending", "paused", "idle", "done", "skipped", "finished", "stopped", "gone"}

// Glyph is a status's glyph, coloured; "" for a word it doesn't know.
func (o *Out) Glyph(status string) string {
	lk, ok := looks[status]
	if !ok {
		return ""
	}
	g := lk.glyph
	if o.ASCII {
		g = lk.ascii
	}
	return o.paint(lk.color(), false, g)
}

// Status is a status cell: glyph and word in the status's colour. On a
// light ground waiting's yellow word is unreadable, so only its glyph is
// coloured there. A word it doesn't know is left as it is.
func (o *Out) Status(status string) string {
	lk, ok := looks[status]
	if !ok {
		return status
	}
	word := status
	if !lk.dim && (lk.color() != theme.Waiting || !o.Light()) {
		word = o.paint(lk.color(), false, word)
	} else if lk.dim {
		word = o.Dim(word)
	}
	return o.Glyph(status) + " " + word
}

// StatusWidth is the cells a status cell takes.
func StatusWidth(status string) int {
	if _, ok := looks[status]; !ok {
		return len(status)
	}
	return len(status) + 2
}

// Legend is the closing count line of a table: `✖ 1 error  ● 2 waiting`,
// most urgent first, zero counts left out.
func (o *Out) Legend(counts map[string]int) string {
	var parts []string
	seen := map[string]bool{}
	add := func(s string) {
		if n := counts[s]; n > 0 && !seen[s] {
			seen[s] = true
			parts = append(parts, o.Glyph(s)+" "+o.legendWord(s, n))
		}
	}
	for _, s := range attention {
		add(s)
	}
	var rest []string
	for s := range counts {
		if !seen[s] && counts[s] > 0 {
			rest = append(rest, s)
		}
	}
	slices.Sort(rest)
	for _, s := range rest {
		parts = append(parts, fmt.Sprintf("%d %s", counts[s], s))
	}
	return strings.Join(parts, "  ")
}

func (o *Out) legendWord(s string, n int) string {
	text := fmt.Sprintf("%d %s", n, s)
	lk := looks[s]
	if lk.dim {
		return o.Dim(text)
	}
	if lk.color() == theme.Waiting && o.Light() {
		return text
	}
	return o.paint(lk.color(), false, text)
}

// Confirm prints a one-line confirmation, `✓ Closed docs`, on a rich
// writer only: a script reading the output sees what it saw before.
func (o *Out) Confirm(w io.Writer, text string) {
	if !o.Rich {
		return
	}
	fmt.Fprintln(w, o.LevelGlyph(OK)+" "+text)
}
