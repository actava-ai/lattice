package termui

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

func TestDetect(t *testing.T) {
	utf := map[string]string{"LANG": "en_US.UTF-8"}
	for _, c := range []struct {
		name             string
		tty              bool
		env              map[string]string
		rich, live, asci bool
	}{
		{"terminal", true, utf, true, true, false},
		{"pipe", false, utf, false, false, false},
		{"NO_COLOR", true, map[string]string{"LANG": "en_US.UTF-8", "NO_COLOR": "1"}, false, true, false},
		{"FORCE_COLOR into a pipe", false, map[string]string{"LANG": "en_US.UTF-8", "FORCE_COLOR": "1"}, true, false, false},
		{"FORCE_COLOR=0", false, map[string]string{"LANG": "en_US.UTF-8", "FORCE_COLOR": "0"}, false, false, false},
		{"FORCE_COLOR beats NO_COLOR", true, map[string]string{"LANG": "en_US.UTF-8", "NO_COLOR": "1", "FORCE_COLOR": "1"}, true, true, false},
		{"TERM=dumb", true, map[string]string{"LANG": "en_US.UTF-8", "TERM": "dumb"}, false, false, true},
		{"C locale", true, map[string]string{"LC_ALL": "C"}, true, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := detect(c.tty, 0, func(k string) string { return c.env[k] })
			if m.Rich != c.rich || m.Live != c.live || m.ASCII != c.asci {
				t.Errorf("got rich %v live %v ascii %v, want %v %v %v", m.Rich, m.Live, m.ASCII, c.rich, c.live, c.asci)
			}
			if m.Width != 80 {
				t.Errorf("width = %d, want 80 when unknown", m.Width)
			}
		})
	}
	if m := detect(false, 0, func(k string) string { return map[string]string{"COLUMNS": "132"}[k] }); m.Width != 132 {
		t.Errorf("COLUMNS: width = %d", m.Width)
	}
}

func rich(width int) *Out {
	o := With(Mode{Rich: true, Live: true, Width: width, Profile: colorprofile.TrueColor})
	o.SetLight(false)
	return o
}

func agentTable() Table {
	return Table{
		Cols: []Column{{Head: "name"}, {Head: "status", Status: true}, {Head: "for", Right: true}, {Head: "pane", Drop: 1}, {Head: "last line", Flex: true}},
		Rows: [][]string{
			{"api-auth", "waiting", "1m13s", "%12", "Approve? [y/n]"},
			{"e2e-flaky", "error", "4s", "%3", "Error: go test ./e2e/ failed (exit 1) after a very long run of tests"},
		},
	}
}

func TestTableFitsWidth(t *testing.T) {
	for _, width := range []int{140, 80, 50, 40} {
		out := rich(width).Render(agentTable())
		for l := range strings.SplitSeq(strings.TrimSuffix(out, "\n"), "\n") {
			if w := ansi.StringWidth(l); w > width && width >= 50 {
				t.Errorf("width %d: line is %d wide: %q", width, w, ansi.Strip(l))
			}
			if strings.HasSuffix(ansi.Strip(l), " ") {
				t.Errorf("width %d: trailing space: %q", width, ansi.Strip(l))
			}
		}
		plain := ansi.Strip(out)
		if width == 140 && !strings.Contains(plain, "after a very long run of tests") {
			t.Errorf("wide table cut the last line:\n%s", plain)
		}
		if width == 50 && (!strings.Contains(plain, "…") || strings.Contains(plain, "PANE")) {
			t.Errorf("narrow table should drop PANE and cut with …:\n%s", plain)
		}
		if !strings.Contains(plain, "✖ error") || !strings.Contains(plain, "NAME") {
			t.Errorf("width %d: no status cell or header:\n%s", width, plain)
		}
	}
	// "for" is right-aligned: the shorter value is padded on the left.
	if plain := ansi.Strip(rich(140).Render(agentTable())); !strings.Contains(plain, "     4s") {
		t.Errorf("FOR not right-aligned:\n%s", plain)
	}
}

func TestWrap(t *testing.T) {
	got := Wrap("~/.local/bin is not on PATH, so lattice won't run", 20)
	want := []string{"~/.local/bin is not", "on PATH, so lattice", "won't run"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
	if got := Wrap("at /a/very/long/path/name ok", 10); strings.Join(got, "|") != "at|/a/very/lo|ng/path/na|me ok" {
		t.Errorf("long word: %q", got)
	}
	if got := Wrap("", 10); got != nil {
		t.Errorf("empty: %q", got)
	}
}

func TestWriteChecksHangingIndent(t *testing.T) {
	o := With(Mode{Width: 50})
	var b bytes.Buffer
	o.WriteChecks(&b, []Section{{Title: "System", Checks: []Check{
		{Name: "tmux", Level: OK, Detail: "tmux 3.6a"},
		{Name: "PATH", Level: Warn, Detail: "~/.local/bin is not on PATH, so lattice and the agent CLIs there won't run", Fix: `export PATH="$HOME/.local/bin:$PATH"`},
	}}})
	want := `System
  ✓ tmux  tmux 3.6a
  ! PATH  ~/.local/bin is not on PATH, so lattice
          and the agent CLIs there won't run
          → export PATH="$HOME/.local/bin:$PATH"

! 1 warning
  1. export PATH="$HOME/.local/bin:$PATH"
`
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

// Not on a terminal Progress prints nothing: the command's own output
// says what happened, and an agent reading it gets no extra lines.
func TestProgressPlain(t *testing.T) {
	var b bytes.Buffer
	err := Progress(t.Context(), &b, &Task{"Starting pool demo", "Started pool demo"}, func(context.Context) error { return nil })
	if err != nil || b.Len() != 0 {
		t.Errorf("err %v, out %q", err, b.String())
	}
	boom := errors.New("token expired")
	err = Progress(t.Context(), &b, &Task{"Starting pool demo", "Started pool demo"}, func(context.Context) error { return boom })
	if !errors.Is(err, boom) || b.Len() != 0 {
		t.Errorf("err %v, out %q", err, b.String())
	}
}

func TestProgressNested(t *testing.T) {
	var outer, inner bytes.Buffer
	ran := false
	_ = Progress(t.Context(), &outer, &Task{"Outer", "Outer done"}, func(ctx context.Context) error {
		return Progress(ctx, &inner, &Task{"Inner", "Inner done"}, func(context.Context) error { ran = true; return nil })
	})
	if !ran || inner.Len() != 0 || outer.Len() != 0 {
		t.Errorf("ran %v, inner %q, outer %q", ran, inner.String(), outer.String())
	}
}

func TestTimes(t *testing.T) {
	for d, want := range map[time.Duration]string{
		4200 * time.Millisecond: "4.2s", 12300 * time.Millisecond: "12s", 65 * time.Second: "1m05s",
	} {
		if got := endTime(d); got != want {
			t.Errorf("endTime(%s) = %q, want %q", d, got, want)
		}
	}
	o := With(Mode{Width: 80})
	if got := o.spinLine(1, "Starting", 500*time.Millisecond); got != "◐ Starting" {
		t.Errorf("under 1s: %q", got)
	}
	if got := o.spinLine(1, "Starting", 16*time.Second); got != "◐ Starting  16s · Ctrl-C stops" {
		t.Errorf("after 15s: %q", got)
	}
}

func TestStatusAndLegend(t *testing.T) {
	o := rich(80)
	if got := ansi.Strip(o.Status("working")); got != "► working" {
		t.Errorf("status = %q", got)
	}
	if got := o.Status("mystery"); got != "mystery" {
		t.Errorf("unknown status = %q", got)
	}
	got := ansi.Strip(o.Legend(map[string]int{"idle": 1, "error": 1, "working": 2, "waiting": 1}))
	if want := "✖ 1 error  ● 1 waiting  ► 2 working  ○ 1 idle"; got != want {
		t.Errorf("legend = %q, want %q", got, want)
	}
	// On a light ground waiting's word stays in the terminal's colour.
	o = rich(80)
	o.SetLight(true)
	if s := o.Status("waiting"); !strings.HasSuffix(s, " waiting") {
		t.Errorf("light waiting = %q", s)
	}
	if plain := With(Mode{Width: 80}); plain.Status("error") != "✖ error" {
		t.Errorf("plain status = %q", plain.Status("error"))
	}
}
