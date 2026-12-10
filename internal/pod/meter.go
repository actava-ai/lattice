package pod

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
)

// streamEvent is the part of a Claude Code stream-json line the meter
// reads (`claude -p --output-format stream-json --verbose`).
type streamEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Message struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	} `json:"message"`
	IsError  bool    `json:"is_error"`
	CostUSD  float64 `json:"total_cost_usd"`
	NumTurns int     `json:"num_turns"`
	Result   string  `json:"result"`
	// RateLimit is a rate_limit_event's rate_limit_info: how much of the
	// account's allowance is used.
	RateLimit json.RawMessage `json:"rate_limit_info"`
	// Codex's `codex exec --json`: an item, a turn's usage, or a
	// failed turn's error.
	Item struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Command  string `json:"command"`
		ExitCode *int   `json:"exit_code"`
		Message  string `json:"message"`
	} `json:"item"`
	Usage struct {
		Input  int `json:"input_tokens"`
		Cached int `json:"cached_input_tokens"`
		Output int `json:"output_tokens"`
	} `json:"usage"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

// BetweenTurns follows each result line: the run goes on if Claude has
// background work left, and ends here if not. The pod's screen shows it as
// the agent's last line until the next turn prints, so the laptop reads a
// unit between turns from it. Short, so a pane never wraps it.
const BetweenTurns = "· between turns: waiting on background work"

// MeterResult is what a metered run ended with.
type MeterResult struct {
	CostUSD float64
	Turns   int
	IsError bool
	Seen    bool // a result event arrived
	// Said is what Claude last said: its result, else its last text. On an
	// error it is the error ("API Error: 429 …", "usage limit reached|…"),
	// which the campaign reads to tell an account's limit from a failure.
	Said string
	// Tokens is a Codex run's input and output tokens: Codex reports no
	// dollar cost, so CostUSD stays 0 for it.
	Tokens int
	// Quota is the newest reading of the account's allowance Claude Code
	// gave on the stream; nil when it gave none.
	Quota *accounts.Reading
}

// QuotaFile is where the meter keeps the newest quota reading: beside
// the run's spend file.
func QuotaFile(spendFile string) string { return spendFile + ".quota" }

// Meter turns a Claude stream on in into one readable line per step on
// out, and writes the run's cost to spendFile when the result arrives,
// so the pod can report spend (`claude … | lattice pod meter`). Each
// reading of the account's quota on the stream goes to QuotaFile the
// same way, as it arrives.
func Meter(in io.Reader, out io.Writer, spendFile string) (MeterResult, error) {
	var res MeterResult
	said := "" // what Claude last said, for an error with no result text
	var quota *accounts.Reading
	warned := false // a malformed rate limit event was logged
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var ev streamEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			fmt.Fprintln(out, clip(sc.Text())) // not JSON: pass it on
			continue
		}
		switch ev.Type {
		case "assistant":
			for _, c := range ev.Message.Content {
				switch c.Type {
				case "text":
					if s := strings.TrimSpace(c.Text); s != "" {
						fmt.Fprintln(out, "● "+clip(firstLine(s)))
						said = clip(firstLine(s))
					}
				case "tool_use":
					fmt.Fprintf(out, "  → %s %s\n", c.Name, clip(string(c.Input)))
				}
			}
		case "item.completed", "turn.completed", "turn.failed":
			said = codexEvent(ev, out, &res, said)
		case "rate_limit_event":
			if r, ok := quotaEvent(ev.RateLimit, spendFile, &warned); ok {
				quota = &r
				res.Quota = quota
			}
		case "result":
			res = MeterResult{CostUSD: ev.CostUSD, Turns: ev.NumTurns, IsError: ev.IsError, Seen: true, Said: said, Quota: quota}
			if s := strings.TrimSpace(ev.Result); s != "" {
				res.Said = clip(firstLine(s))
			}
			fmt.Fprintf(out, "result: %s · %d turns · $%.4f\n", ev.Subtype, ev.NumTurns, ev.CostUSD)
			// A result ends a turn, not always the run: Claude stays up while
			// background work it started runs, and takes another turn when it
			// ends. Say so, so a live cell under "result:" reads right.
			fmt.Fprintln(out, BetweenTurns)
			if spendFile != "" {
				if err := os.WriteFile(spendFile, []byte(strconv.FormatFloat(ev.CostUSD, 'f', 6, 64)), 0o644); err != nil {
					return res, fmt.Errorf("meter: write spend: %w", err)
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return res, fmt.Errorf("meter: read stream: %w", err)
	}
	return res, nil
}

// quotaEvent is the reading in a rate_limit_event, kept in the run's
// quota file when it has one; false for an event that names no window. A
// malformed event is skipped, and logged once a run.
func quotaEvent(info json.RawMessage, spendFile string, warned *bool) (accounts.Reading, bool) {
	r, err := accounts.ClaudeReading(info, time.Now().UTC())
	if err != nil {
		if !*warned {
			slog.Debug("skipped a malformed rate limit event", "component", "pod", "err", err)
			*warned = true
		}
		return r, false
	}
	if len(r.Windows) == 0 {
		return r, false
	}
	if spendFile != "" {
		if err := writeJSON(QuotaFile(spendFile), r, true); err != nil { // beside the spend file, on local disk
			slog.Debug("keep the quota reading", "component", "pod", "err", err)
		}
	}
	return r, true
}

// codexEvent writes one Codex event as the meter's lines and folds it into
// res; it returns what Codex last said.
func codexEvent(ev streamEvent, out io.Writer, res *MeterResult, said string) string {
	switch ev.Type {
	case "item.completed":
		switch ev.Item.Type {
		case "agent_message":
			if s := strings.TrimSpace(ev.Item.Text); s != "" {
				said = clip(firstLine(s))
				fmt.Fprintln(out, "● "+said)
			}
		case "command_execution":
			code := ""
			if ev.Item.ExitCode != nil && *ev.Item.ExitCode != 0 {
				code = fmt.Sprintf(" (exit %d)", *ev.Item.ExitCode)
			}
			fmt.Fprintf(out, "  → shell %s%s\n", clip(ev.Item.Command), code)
		}
	case "turn.completed":
		res.Turns++
		res.Tokens += ev.Usage.Input + ev.Usage.Output
		res.Seen, res.Said = true, said
		fmt.Fprintf(out, "result: success · %d turns · %d tokens\n", res.Turns, res.Tokens)
	case "turn.failed":
		res.Turns++
		res.Seen, res.IsError = true, true
		res.Said = clip(firstLine(ev.Error.Message))
		fmt.Fprintf(out, "result: error · %s\n", res.Said)
	}
	return said
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 160 {
		return s[:159] + "…"
	}
	return s
}
