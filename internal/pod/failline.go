package pod

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/status"
)

// FailLine is the line of a failed agent's screen (or output log) that
// says why it failed: the last error line (a Python exception, a Go panic,
// "Error: …", "Killed", an out-of-memory note, each also behind a log's or a
// test runner's short prefix), else the last line that is neither noise
// (Noise) nor a log's chatter at INFO or DEBUG, else the last line of
// chatter (a script that logs all it says has nothing else), else
// LastLine. Campaigns group failures by this line, so a progress bar
// printed after a traceback must not stand for the traceback.
func FailLine(screen string) string {
	lines := strings.Split(status.CleanScreen(ansi.Strip(screen)), "\n")
	var plain, chatter string
	for _, l := range slices.Backward(lines) {
		s := strings.TrimSpace(strings.TrimRight(l, "\r"))
		switch {
		case Noise(s):
		case errLine(s):
			return s
		case quietLogRE.MatchString(s):
			if chatter == "" {
				chatter = s
			}
		case plain == "":
			plain = s
		}
	}
	if plain != "" {
		return plain
	}
	if chatter != "" {
		return chatter
	}
	return LastLine(ansi.Strip(screen))
}

// exitLine is the line an ended agent's output leaves: its last line when
// it exited 0; else its error line (FailLine), or its exit status when
// every line is noise, when it ended between turns with no error printed,
// or when it was cut off from outside and left only a log's chatter. A
// unit's local log is read first, as tmux loses its last output.
func (p *Pod) exitLine(ctx context.Context, agent string, code int) string {
	text := p.logTail(agent)
	if strings.TrimSpace(text) == "" {
		if pane, err := p.Tmux.Read(ctx, agent); err == nil {
			text = pane.Text
		}
	}
	if code == 0 {
		return lastOutput(text)
	}
	s := FailLine(text)
	switch {
	case Noise(s):
	case errLine(s):
		return s
	case cutOff(code) && quietLogRE.MatchString(s):
		// A server's shutdown lines say nothing of why it was stopped.
	case LastLine(ansi.Strip(text)) != BetweenTurns:
		return s
	}
	// Between turns the line above is the last turn's result, which says
	// nothing of what ended the run afterwards.
	return exitNote(code)
}

// logTail is the tail of a unit's local log ("" if none).
func (p *Pod) logTail(agent string) string {
	f, err := os.Open(p.logPath(agent))
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 4096 {
		_, _ = f.Seek(-4096, 2) // the tail is enough; a failed seek reads from the start
	}
	b, _ := io.ReadAll(f) // a short read still has the lines it got
	return string(b)
}

// Noise reports a line that never explains a failure: a progress bar, a
// redraw, a spinner, BetweenTurns, prompt chrome, tmux's dead-pane note. A
// campaign has only an agent's last line once its pod is gone, and asks
// this before it shows that line as a reason.
func Noise(line string) bool {
	s := strings.TrimSpace(line)
	switch {
	case s == "", s == BetweenTurns, strings.HasPrefix(s, "Pane is dead"):
		return true
	case strings.Contains(s, "\r"): // a redraw: a progress bar or spinner in place
		return true
	}
	return progressRE.MatchString(s) || spinnerRE.MatchString(s) || promptRE.MatchString(s)
}

// errLine reports a line that says what went wrong: the kernel's words
// (Killed, out of memory, a segmentation fault) at any log level; else,
// unless it is a log line at INFO or DEBUG, which only mentions them, one
// that starts after any tags with an exception's name, a panic or a log's
// ERROR or FATAL, or that holds an error's words.
func errLine(s string) bool {
	return errHardRE.MatchString(s) || !quietLogRE.MatchString(s) && (errHeadRE.MatchString(s) || errAnyRE.MatchString(s))
}

// cutOff says the exit status is one a run ended from outside leaves:
// timeout's 124, and 128 plus SIGKILL or SIGTERM.
func cutOff(code int) bool { return code == 124 || code == 137 || code == 143 }

// exitNote names an exit that left no line worth reading; -1 is a signal,
// as both launchers report it.
func exitNote(code int) string {
	if code < 0 {
		return "killed by a signal"
	}
	return fmt.Sprintf("exit status %d", code)
}

// tags is the short prefix a log or a test runner puts before a line's
// own words, any number of times: a parenthesised or bracketed tag
// (`(EngineCore pid=33160)`, `[rank0]:`, `[core.py:1757]`), a date or a
// clock, pytest's `E`.
const tags = `(?:(?:\([^()]{1,40}\)|\[[^\[\]]{1,40}\]|\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?Z?|\d{2}-\d{2} \d{2}:\d{2}:\d{2}|\d{2}:\d{2}:\d{2}(?:[.,]\d+)?|E {2,})[:\s]*)*`

// quietLevel is a log level that reports no failure.
const quietLevel = `(?:INFO|DEBUG|TRACE)`

var (
	// errHeadRE is a line that starts, after its tags, with what went
	// wrong: an exception's last line (`RuntimeError: …`,
	// `torch.OutOfMemoryError: …`, pytest's `E   ModuleNotFoundError: …`),
	// a Go panic, or a log line at ERROR or FATAL.
	errHeadRE = regexp.MustCompile(`^` + tags + `(?:\[?(?:ERROR|FATAL|CRITICAL)\b|[\w.]*(?:Error|Exception)\b|panic: )`)
	// errAnyRE is an error's words anywhere in a line: `Error:`/`error:`
	// (Node, git, compilers, `API Error:`), ERROR or FATAL, and the
	// shell's own words.
	errAnyRE = regexp.MustCompile(`\b[Ee]rror:|\bERROR\b|\bFATAL\b|(?i:^fatal:)|Permission denied|No such file or directory|command not found`)
	// errHardRE is what the kernel does to a process: an error whatever
	// level the line that reports it was logged at.
	errHardRE = regexp.MustCompile(`\bKilled\b|\bOOM\b|(?i:out of memory)|Segmentation fault`)
	// quietLogRE is a log line at INFO or DEBUG: the level as a token of
	// its own after the tags (`INFO 12-04 …`, `[INFO] …`, `DEBUG:root:…`),
	// not the start of a command (`DEBUG=1 python train.py`); or where
	// Python's logging (`… - fit - INFO - …`) and loguru (`… | INFO | …`)
	// put it, after the clock and the logger's name.
	quietLogRE = regexp.MustCompile(`^` + tags + `(?:\[?` + quietLevel + `(?:[\s:\]|]|$)|(?:- )?(?:[\w.]+ - )?` + quietLevel + ` - |\| ?` + quietLevel + `\s*\|)`)
	// progressRE is a progress bar: tqdm's `45%|`, a run of block
	// characters, a rate.
	progressRE = regexp.MustCompile(`\d+%\||[█▉▊▋▌▍▎▏]{2,}|\bit/s\]|\bs/it\]`)
	// spinnerRE is a line led by a braille spinner, or a lone ASCII one.
	spinnerRE = regexp.MustCompile(`^[\x{2800}-\x{28FF}]|^[|/\\-]$`)
	// promptRE is a shell or agent prompt with nothing typed.
	promptRE = regexp.MustCompile(`^[>❯›$#%»]$`)
)
