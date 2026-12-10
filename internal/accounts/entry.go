package accounts

// An account as the user reads it: its state, its
// quota and, for an API key, what lattice spent under it. `lattice
// accounts ls`, its --json, the grid and the MCP tool all read Entries, so
// they never disagree.

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Entry is one account now. Quota is nil until something read it; Spend
// is set for an Anthropic API key.
type Entry struct {
	Status
	Quota *Quota `json:"quota,omitempty"`
	Spend *Spend `json:"spend,omitempty"`
}

// MachineNote says who uses this machine's own Claude login, under the
// entry that stands for it.
const MachineNote = "Claude in the grid's left pane and the agents you start on this machine use this login. " +
	"A campaign's units never do: a campaign with goal units starts only once an account is signed in (lattice accounts add NAME), and its units run under that."

// Entries is every signed-in account in the registry's order, with its
// state given parks and use, its quota record and its spend. With none
// signed in, one entry named ThisMachine stands for the local Claude login.
func Entries(home string, use Usage, spend map[string]Spend, now time.Time) ([]Entry, error) {
	as, err := Load(home)
	if err != nil {
		return nil, err
	}
	parks, err := LoadParks(home)
	if err != nil {
		return nil, err
	}
	quota, err := LoadQuota(home)
	if err != nil { // the readings cannot be read: the accounts' state still shows
		quotaUnreadable(quotaPath(home), err)
		quota = nil
	}
	sts := Statuses(home, as, parks, use, now)
	if len(as) == 0 {
		sts = []Status{{Name: ThisMachine, Kind: Machine, KindName: KindName(Machine), State: StateOK}}
	}
	out := make([]Entry, 0, len(sts))
	for _, s := range sts {
		e := Entry{Status: s}
		if q, ok := quota[s.Name]; ok && Metered(s.Kind) {
			e.Quota = &q
		}
		if s.Kind == APIKey {
			sp := spend[s.Name]
			e.Spend = &sp
		}
		out = append(out, e)
	}
	return out, nil
}

// Limit is the entry's cap in words: "cap 20", "no cap".
func (e Entry) Limit() string {
	if e.Max > 0 {
		return fmt.Sprintf("cap %d", e.Max)
	}
	return "no cap"
}

// spend is the entry's spend, zero when none was counted.
func (e Entry) spend() Spend {
	if e.Spend == nil {
		return Spend{}
	}
	return *e.Spend
}

// PayLine is an API key's one line of quota.
func (e Entry) PayLine() string { return PayAsYouGo(e.Kind, e.spend()) }

// FailedLine is "the last read failed 1 min ago: <what the tool said>",
// or "" when the last read worked.
func (e Entry) FailedLine(now time.Time) string {
	if e.Quota == nil || e.Quota.FailedAt.IsZero() {
		return ""
	}
	return "the last read failed " + Ago(now.Sub(e.Quota.FailedAt)) + ": " + e.Quota.Failed
}

// WindowAge is ", read 2 h ago" for a window read before the entry's
// newest reading, which did not name it; "" for one that reading named.
func (e Entry) WindowAge(w Window, now time.Time) string {
	if e.Quota == nil || !w.At.Before(e.Quota.At) || w.Passed(now) {
		return ""
	}
	return ", read " + Ago(now.Sub(w.At))
}

// testHint is the command that reads the entry's quota.
func (e Entry) testHint() string {
	if e.Kind == Machine {
		return "lattice accounts test"
	}
	return "lattice accounts test " + e.Name
}

// QuotaLines are the entry's quota in plain words, a fact a line: each
// window, then how old the reading is; an API key's spend; or that it was
// never read and what reads it.
func (e Entry) QuotaLines(now time.Time) []string {
	if !Metered(e.Kind) {
		return []string{e.PayLine()}
	}
	var out []string
	switch {
	case !e.Quota.Read():
		out = append(out, "quota not read yet: "+e.testHint()+" reads it")
	default:
		for _, w := range e.Quota.Windows {
			out = append(out, w.Name+": "+w.Words(now)+e.WindowAge(w, now))
		}
		if len(e.Quota.Windows) == 0 {
			out = append(out, NoQuota)
		}
		out = append(out, "read "+Ago(now.Sub(e.Quota.At)))
	}
	if l := e.FailedLine(now); l != "" {
		out = append(out, l)
	}
	return out
}

// tool is the campaign tool the entry's kind runs.
func (e Entry) tool() string {
	if kinds[e.Kind] == OpenAI {
		return "codex"
	}
	return "claude"
}

// listWidth is how wide `lattice accounts ls` lets a line under an
// account grow before it wraps.
const listWidth = 100

// ListLines is what `lattice accounts ls` prints: a line per account
// (name, kind in plain words, tool, cells running, cap, state), and under
// it its quota, then why it is not ok and what fixes it, each indented
// and wrapped at listWidth columns.
func ListLines(es []Entry, now time.Time) []string {
	var out []string
	for _, e := range es {
		if e.Kind == Machine {
			out = append(out, fmt.Sprintf("%-16s no account signed in: the Claude login of this machine", e.Name))
		} else {
			out = append(out, fmt.Sprintf("%-16s %-19s %-6s %3d running  %-8s  %s", e.Name, KindName(e.Kind), e.tool(), e.Running, e.Limit(), e.Word(now)))
		}
		under := e.QuotaLines(now)
		if e.Kind == Machine {
			under = append(under, MachineNote)
		}
		for _, l := range append(under, e.Reason, e.Fix) {
			for _, part := range wrapWords(l, listWidth-4) {
				out = append(out, "    "+part)
			}
		}
	}
	return out
}

// wrapWords is text in lines of at most width runes, broken between
// words; a word longer than a line keeps a line to itself. None for "".
func wrapWords(text string, width int) []string {
	var out []string
	line := ""
	for word := range strings.FieldsSeq(text) {
		switch {
		case line == "":
			line = word
		case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) <= width:
			line += " " + word
		default:
			out, line = append(out, line), word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}
