package campaign

// The cause of a failure: what failed units have in common,
// so the Failed list can show 241 units that hit one limit as one line.

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
)

// FailGroup is the failed units that share a cause, in spec order. Key
// names the cause across refreshes, though Cause's words change (an
// account's reset time).
type FailGroup struct {
	Key   string
	Cause string
	Units []string
}

// UnitIDs is the set of spec's unit names, which Cause takes out.
func UnitIDs(spec Spec) map[string]bool {
	ids := make(map[string]bool, len(spec.Units))
	for _, u := range spec.Units {
		ids[u.ID] = true
	}
	return ids
}

// FailedGroups groups the units out of attempts by cause, most first; a
// tie keeps the order of each group's first unit. An account's refusals
// group by kind and account, and say the latest reset among them.
func FailedGroups(spec Spec, st *State, now time.Time) []FailGroup {
	ids := UnitIDs(spec)
	var groups []FailGroup
	at := map[string]int{}
	latest := map[string]time.Time{}
	for _, u := range spec.Units {
		us := st.Units[u.ID]
		if us.State != Failed {
			continue
		}
		c := cause(us, ids, now)
		i, ok := at[c.key]
		if !ok {
			i, at[c.key] = len(groups), len(groups)
			groups = append(groups, FailGroup{Key: c.key, Cause: c.text})
		}
		if c.until.After(latest[c.key]) {
			latest[c.key], groups[i].Cause = c.until, c.text
		}
		groups[i].Units = append(groups[i].Units, u.ID)
	}
	slices.SortStableFunc(groups, func(a, b FailGroup) int { return cmp.Compare(len(b.Units), len(a.Units)) })
	return groups
}

// Cause is why a unit's last attempt failed, said so that failures alike
// read alike: an account's refusal by its kind, account and reset time
// (`5-hour limit · acct3, resets 04:20`, the time in now's zone); anything
// else by the first clause of its note, without the prefixes every note
// carries, and with paths, times, names and ids as "…" and numbers as "N",
// but for an exit status or code. ids are the campaign's unit names, which
// are taken out even without a digit in them.
func Cause(us UnitState, ids map[string]bool, now time.Time) string {
	return cause(us, ids, now).text
}

// failCause is a cause: its words, the key that groups it, and when an
// account's limit resets (zero when it is not one, or does not say).
type failCause struct {
	key, text string
	until     time.Time
}

func cause(us UnitState, ids map[string]bool, now time.Time) failCause {
	// Names and paths are taken out first: a unit "fund-429" or a pod
	// "…-w529" is not a rate limit.
	masked := maskNames(us.Note, ids)
	if kind, until := accounts.Refusal(masked, now); kind != "" {
		text := refusalCause(kind, masked, us.Account, until, now.Location())
		return failCause{key: "refusal\x00" + kind + "\x00" + us.Account, text: text, until: until}
	}
	text := noteCause(us.Note, ids)
	return failCause{key: text, text: text}
}

// maskNames takes the paths, unit names and dashed names with a number
// in them (a pod, an agent) out of note, keeping its numbers and clocks,
// which say an account's refusal and its reset.
func maskNames(note string, ids map[string]bool) string {
	note = pathRE.ReplaceAllString(note, "${1}…")
	return tokenRE.ReplaceAllStringFunc(note, func(tok string) string {
		if ids[tok] || strings.Contains(tok, "-") && strings.ContainsAny(tok, "0123456789") && !hourRE.MatchString(tok) {
			return "…"
		}
		return tok
	})
}

// noteCause is the first clause of a note that is not a refusal, without
// its prefixes, paths, times, names and numbers.
func noteCause(note string, ids map[string]bool) string {
	note = accounts.TrimNotePrefix(note)
	if loc := clauseEndRE.FindStringIndex(note); loc != nil {
		note = note[:loc[0]]
	}
	note = pathRE.ReplaceAllString(note, "${1}…")
	note = timeRE.ReplaceAllString(note, "…")
	var b strings.Builder
	last := 0
	for _, loc := range tokenRE.FindAllStringIndex(note, -1) {
		b.WriteString(note[last:loc[0]])
		b.WriteString(maskToken(note[loc[0]:loc[1]], ids, statusRE.MatchString(note[:loc[0]])))
		last = loc[1]
	}
	b.WriteString(note[last:])
	note = strings.Join(strings.Fields(b.String()), " ")
	if note == "" {
		return "no reason given"
	}
	return note
}

// maskToken is a word of a note as a cause says it; status is whether it
// follows "status" or "code", whose number tells failures apart.
func maskToken(tok string, ids map[string]bool, status bool) string {
	switch {
	case ids[tok]:
		return "…"
	case !strings.ContainsAny(tok, "0123456789"):
		return tok
	case strings.Trim(tok, "0123456789.") == "":
		if status {
			return tok
		}
		return "N"
	}
	return "…"
}

// refusalCause is an account's refusal: the limit it hit (or "rate limit",
// "sign-in failed"), then the account and when the limit resets, if known.
func refusalCause(kind, note, account string, until time.Time, loc *time.Location) string {
	what := map[string]string{"auth": "sign-in failed", "rate": "rate limit"}[kind]
	if kind == "usage" {
		what = "usage limit"
		if m := limitRE.FindStringSubmatch(note); m != nil {
			what = strings.ToLower(m[1]) + " limit"
		}
	}
	var more []string
	if account != "" {
		more = append(more, account)
	}
	if kind == "usage" && !until.IsZero() {
		more = append(more, "resets "+until.In(loc).Format("15:04"))
	}
	if len(more) == 0 {
		return what
	}
	return what + " · " + strings.Join(more, ", ")
}

var (
	// clauseEndRE ends the first clause: a sentence, a semicolon, a dash.
	clauseEndRE = regexp.MustCompile(`[.;]\s|\s—\s|\n`)
	// pathRE is a path at the start of a word: /…, ~/…, ./…, ../….
	pathRE = regexp.MustCompile(`(^|[\s'"(=])(?:~|\.{1,2})?/[^\s:,;'"()]+`)
	// timeRE is a clock (14:05, 4:20am, 14:05:33) or a date with its time.
	timeRE = regexp.MustCompile(`(?i)\b\d{4}-\d{2}-\d{2}(?:[T ][0-9:.]+Z?)?|\b\d{1,2}:\d{2}(?::\d{2})?(?:\s*[ap]m)?\b`)
	// tokenRE is a word, a name or a number: dashes and inner dots join.
	tokenRE = regexp.MustCompile(`[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*`)
	// statusRE ends with the words an exit code follows.
	statusRE = regexp.MustCompile(`(?i)\b(?:status|code)\s*$`)
	// hourRE is "5-hour", the name of an allowance, not of a pod.
	hourRE = regexp.MustCompile(`^\d+-hour$`)
	// limitRE names the allowance a usage refusal hit.
	limitRE = regexp.MustCompile(`(?i)\b(\d+-hour|\d+ hour|weekly|daily|monthly|session|opus|sonnet|usage) limit\b`)
)
