package accounts

// An account's state as the user sees it: what `lattice accounts
// ls` prints and the grid's accounts strip shows, from one function so the
// two never disagree. Only names, kinds, counts and lattice's own words
// leave here; what a tool said is passed through Said, which takes out
// anything that looks like a secret.

import (
	"regexp"
	"strings"
	"time"
)

// Account states, from the one in the way least to the one most.
const (
	StateOK      = "ok"
	StateSlowed  = "slowed"     // a rate limit halved how many cells it runs
	StateLocal   = "local only" // a ChatGPT login too old to copy to a sandbox
	StateResting = "resting"    // a usage limit: it runs again when it resets
	StateParked  = "parked"     // its sign-in failed: it waits for the user
)

// States are the account states in that order.
var States = []string{StateOK, StateSlowed, StateLocal, StateResting, StateParked}

// Status is one account now: who it is, how busy, its state and, when it
// is not ok, why and the command that fixes it ("" when nothing needs
// doing).
type Status struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// KindName is the kind as the user knows it ("Claude subscription"),
	// beside its key for a script that reads `lattice accounts ls --json`.
	KindName string    `json:"kind_name,omitempty"`
	Running  int       `json:"running"`
	Max      int       `json:"max,omitempty"`
	State    string    `json:"state"`
	Until    time.Time `json:"until,omitzero"` // when a resting or parked account runs again
	Reason   string    `json:"reason,omitempty"`
	Fix      string    `json:"fix,omitempty"`
}

// Usage is how the campaigns use the accounts now: the cells each runs
// over every campaign, and the accounts a running campaign's rate-limit
// brake halved.
type Usage struct {
	Running map[string]int
	Braked  map[string]bool
}

// Statuses is the state of each of as, given the shared parks and use.
func Statuses(home string, as []Account, parks map[string]Park, use Usage, now time.Time) []Status {
	out := make([]Status, 0, len(as))
	for _, a := range as {
		s := Status{Name: a.Name, Kind: a.Kind, KindName: KindName(a.Kind), Running: use.Running[a.Name], Max: a.Max, State: StateOK}
		switch p, ok := parks[a.Name]; {
		case ok && p.Until.After(now):
			s.rest(a, p, now)
		case use.Braked[a.Name]:
			s.State = StateSlowed
			s.Reason = "a rate limit halved how many cells it runs; each quiet round lets one more through, so it needs nothing from you"
		case !Shippable(home, a, now):
			s.State = StateLocal
			s.Reason = "its ChatGPT login was last refreshed 7 or more days ago, so sandboxes get no copy of it; its units run on this machine until Codex refreshes it"
			s.Fix = signIn(a) + " signs it in afresh"
		}
		out = append(out, s)
	}
	return out
}

// rest is s for a park: parked when its sign-in failed, else resting.
func (s *Status) rest(a Account, p Park, now time.Time) {
	s.Until, s.State = p.Until, StateResting
	switch kind, reset := Refusal(p.Why, now); {
	case kind == "auth":
		s.State, s.Reason = StateParked, "its sign-in failed"
		s.Fix = signIn(a) + " signs it in again; lattice accounts unpark " + a.Name + " tries it as it is"
	case kind == "usage" && reset.IsZero():
		s.Reason = "it refused cells without saying when its limit resets, often a burst turned away, so lattice tries it again then"
		s.Fix = "lattice accounts unpark " + a.Name + " tries it now"
	case kind == "usage":
		s.Reason = "it reached its usage limit"
		s.Fix = "lattice accounts unpark " + a.Name + " lets it run before then"
	default:
		s.Reason = "a campaign rested it"
		s.Fix = "lattice accounts unpark " + a.Name + " lets it run now"
	}
	if said := Said(p.Why); said != "" {
		s.Reason += "; it said: " + said
	}
}

// signIn is the command that signs account a in again.
func signIn(a Account) string {
	return "lattice accounts add " + a.Name + map[string]string{
		APIKey: " --api-key", ChatGPT: " --codex", OpenAIKey: " --codex --api-key",
	}[a.Kind]
}

// When is when s runs again, on this machine's clock: "18:05" today,
// else "Dec 7 18:05".
func (s Status) When(now time.Time) string {
	t, now := s.Until.Local(), now.Local()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}

// Word is the state as a few words: "resting until 18:05".
func (s Status) Word(now time.Time) string {
	if s.Until.IsZero() {
		return s.State
	}
	return s.State + " until " + s.When(now)
}

// KindName is an account kind as the user knows it.
func KindName(kind string) string {
	if n, ok := kindNames[kind]; ok {
		return n
	}
	return kind
}

var kindNames = map[string]string{OAuth: "Claude subscription", APIKey: "Claude API key", ChatGPT: "ChatGPT login", OpenAIKey: "OpenAI key", Machine: "Claude login"}

// saidMax is the most of what a tool said that Said keeps, in runes.
const saidMax = 160

// Said is what a failed cell's tool said, from a park's note: without the
// prefixes lattice puts before it, on one line, clipped, and with anything
// shaped like a token or key replaced by "…", so a note that quoted one
// never shows it.
func Said(note string) string {
	note = strings.Join(strings.Fields(TrimNotePrefix(note)), " ")
	note = secretRE.ReplaceAllString(note, "…")
	if r := []rune(note); len(r) > saidMax {
		note = string(r[:saidMax-1]) + "…"
	}
	return note
}

// TrimNotePrefix is a failure's note without the prefixes every note
// carries whatever went wrong: the view's count of attempts, the runner's
// and lattice's words.
func TrimNotePrefix(note string) string {
	for {
		rest := notePrefixRE.ReplaceAllString(note, "")
		if rest == note {
			return note
		}
		note = rest
	}
}

var (
	notePrefixRE = regexp.MustCompile(`(?i)^\s*(?:failed after \d+ attempts?|failed|lattice|fleet|claude did not finish cleanly|the agent did not finish cleanly)\s*:\s*`)
	// secretRE is a key or token: an sk- key, a JWT, a bearer token, or
	// any run of 24 or more letters, digits and base64 or URL characters.
	secretRE = regexp.MustCompile(`(?i)\bbearer\s+\S+|sk-[A-Za-z0-9_-]{4,}|\beyJ[A-Za-z0-9_.-]+|[A-Za-z0-9_+/=.-]{24,}`)
)
