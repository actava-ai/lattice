package accounts

// Reading a quota out of what the tools print. Claude Code says
// it on its stream (`claude -p --output-format stream-json`, a
// rate_limit_event line); Codex writes it to the rollout file of a saved
// run (a token_count event). Every field is optional in both: a reading
// holds the windows that were there.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// claudeWindow is one window of Claude Code's rate_limit_info.
type claudeWindow struct {
	Utilization *float64 `json:"utilization"` // 0 to 1
	ResetsAt    *float64 `json:"resetsAt"`    // unix seconds
	Status      string   `json:"status"`
}

// claudeLimits is rate_limit_info: the window the event is about at the
// top, and under unifiedWindows every window Claude Code knows.
type claudeLimits struct {
	claudeWindow
	Type    string                  `json:"rateLimitType"`
	Windows map[string]claudeWindow `json:"unifiedWindows"`
}

// claudeNames are Claude Code's window types in plain words: short (the
// page's name column is 11 wide) and without a comma, which the accounts
// line puts between an account and its window.
var claudeNames = map[string]string{
	"five_hour":                  FiveHour,
	"seven_day":                  Week,
	"seven_day_opus":             "Opus week",
	"seven_day_sonnet":           "Sonnet week",
	"seven_day_overage_included": "week+extra",
	"overage":                    "extra usage",
}

// ClaudeReading is the reading in a rate_limit_event's rate_limit_info,
// taken at at: every window under unifiedWindows, and the one named at
// the top when it is not among them. A window says something only with a
// share, or when it refuses calls; a reading may hold none.
func ClaudeReading(info []byte, at time.Time) (Reading, error) {
	var l claudeLimits
	if err := json.Unmarshal(info, &l); err != nil {
		return Reading{}, fmt.Errorf("rate limit event: %w", err)
	}
	r := Reading{At: at}
	add := func(kind string, cw claudeWindow) {
		w := Window{Name: claudeName(kind), Status: cw.Status, At: at}
		switch {
		case cw.Utilization != nil:
			w.Used = max(*cw.Utilization, 0)
		case cw.Status == Rejected:
			w.Used = 1
		default:
			return // no share: nothing to say of it
		}
		if cw.ResetsAt != nil {
			w.Resets = unixTime(*cw.ResetsAt)
		}
		r.Windows = append(r.Windows, w)
	}
	for _, kind := range slices.Sorted(maps.Keys(l.Windows)) {
		add(kind, l.Windows[kind])
	}
	if _, ok := l.Windows[l.Type]; !ok && l.Type != "" {
		add(l.Type, l.claudeWindow)
	}
	sortWindows(r.Windows)
	return r, nil
}

// claudeName is a window type's name; one lattice does not know keeps
// its own words, without the underscores and without a comma.
func claudeName(kind string) string {
	if n, ok := claudeNames[kind]; ok {
		return n
	}
	return strings.NewReplacer("_", " ", ",", " ").Replace(kind)
}

func unixTime(sec float64) time.Time { return time.Unix(int64(sec), 0).UTC() }

// codexWindow is one window of a Codex rollout's rate_limits.
type codexWindow struct {
	UsedPercent *float64 `json:"used_percent"` // 0 to 100
	Minutes     *float64 `json:"window_minutes"`
	ResetsAt    *float64 `json:"resets_at"` // unix seconds
}

// codexLine is the part of a rollout line the reading is in.
type codexLine struct {
	Type    string `json:"type"`
	Payload struct {
		Type       string `json:"type"`
		RateLimits *struct {
			Primary   *codexWindow `json:"primary"`
			Secondary *codexWindow `json:"secondary"`
			Plan      string       `json:"plan_type"`
		} `json:"rate_limits"`
	} `json:"payload"`
}

// CodexReading is the reading in a Codex rollout file (the JSON lines of
// one saved run), taken at at: the rate limits of its last token_count
// event that carries any. false when no line does.
func CodexReading(rollout io.Reader, at time.Time) (Reading, bool) {
	var r Reading
	found := false
	sc := bufio.NewScanner(rollout)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var l codexLine
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.Type != "event_msg" || l.Payload.Type != "token_count" || l.Payload.RateLimits == nil {
			continue
		}
		rl := l.Payload.RateLimits
		r, found = Reading{At: at, Plan: rl.Plan}, true
		for _, cw := range []*codexWindow{rl.Primary, rl.Secondary} {
			if cw == nil || cw.UsedPercent == nil {
				continue
			}
			w := Window{Name: codexName(cw.Minutes), Used: max(*cw.UsedPercent, 0) / 100, At: at}
			if cw.ResetsAt != nil {
				w.Resets = unixTime(*cw.ResetsAt)
			}
			r.Windows = append(r.Windows, w)
		}
	}
	sortWindows(r.Windows)
	return r, found
}

// codexName names a window by its length: 300 minutes is the 5-hour one,
// 10080 the week, anything else "N h" or, in whole days, "N d".
func codexName(minutes *float64) string {
	if minutes == nil {
		return "limit"
	}
	switch m := int(math.Round(*minutes)); {
	case m == 300:
		return FiveHour
	case m == 10080:
		return Week
	case m >= 1440 && m%1440 == 0:
		return fmt.Sprintf("%d d", m/1440)
	default:
		return fmt.Sprintf("%d h", int(math.Round(float64(m)/60)))
	}
}
