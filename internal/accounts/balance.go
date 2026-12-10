package accounts

// Balancing: each new cell goes to the account with the most
// room: the fewest running cells for its limit, where its limit is the
// least of its Max and what rate limits have taught it. A rate limit on an
// account halves its limit; each quiet round lets one more through; a
// usage limit parks it until the time the API gave. One that gave no time
// is often a burst turned away, not a spent quota: it halves the
// limit and parks the account for ProbePark, doubled each time the probe
// is refused again, up to DefaultPark. Parks are
// kept in a file every campaign reads, since an account's quota is shared
// by every campaign that uses it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultShare is the room an account with no limit counts as having when
// loads are compared, so it is not filled past accounts that have one.
const DefaultShare = 50

// ProbePark is how long an account first rests after a usage limit that
// did not say when it resets: Claude Code says "You've hit your
// usage limit" to a burst of cells too, and the account works again within
// minutes.
const ProbePark = 5 * time.Minute

// DefaultPark is the longest a probe park grows to, doubling from
// ProbePark each time the account refuses again the same way.
const DefaultPark = time.Hour

// Balancer spreads cells over accounts.
type Balancer struct {
	Accounts []Account
	limit    map[string]int           // taught by rate limits; 0 is none yet
	parked   map[string]time.Time     // until when
	probe    map[string]time.Duration // the last probe park, until a cell is served
}

// NewBalancer balances over as.
func NewBalancer(as []Account) *Balancer {
	return &Balancer{Accounts: as, limit: map[string]int{}, parked: map[string]time.Time{}, probe: map[string]time.Duration{}}
}

// Limit is how many cells account a may run at once now; 0 is no limit.
func (b *Balancer) Limit(a Account) int {
	lim := b.limit[a.Name]
	if a.Max > 0 && (lim == 0 || a.Max < lim) {
		lim = a.Max
	}
	return lim
}

// Parked is when account name may run again, or zero.
func (b *Balancer) Parked(name string, now time.Time) time.Time {
	if t := b.parked[name]; t.After(now) {
		return t
	}
	return time.Time{}
}

// Pick is the account the next cell should run under, of those want takes
// (nil takes all), given how many cells each runs now; false when every
// such account is parked or full.
func (b *Balancer) Pick(running map[string]int, now time.Time, want func(Account) bool) (Account, bool) {
	best, found := Account{}, false
	var bestLoad float64
	for _, a := range b.Accounts { // by name: ties go to the first
		if want != nil && !want(a) || !b.Parked(a.Name, now).IsZero() {
			continue
		}
		n, lim := running[a.Name], b.Limit(a)
		if lim > 0 && n >= lim {
			continue
		}
		share := lim
		if share == 0 {
			share = DefaultShare
		}
		load := float64(n) / float64(share) // the fraction of its room in use
		if !found || load < bestLoad {
			best, bestLoad, found = a, load, true
		}
	}
	return best, found
}

// Room is how many more cells the accounts of provider take now; -1 is no
// limit. A provider with no accounts has no limit: its cells run under
// each box's own login.
func (b *Balancer) Room(running map[string]int, now time.Time, provider string) int {
	room, some := 0, false
	for _, a := range b.Accounts {
		if a.Provider() != provider {
			continue
		}
		some = true
		if !b.Parked(a.Name, now).IsZero() {
			continue
		}
		lim := b.Limit(a)
		if lim == 0 {
			return -1
		}
		room += max(0, lim-running[a.Name])
	}
	if !some {
		return -1
	}
	return room
}

// Has says whether any account runs provider's models.
func (b *Balancer) Has(provider string) bool {
	for _, a := range b.Accounts {
		if a.Provider() == provider {
			return true
		}
	}
	return false
}

// Braked is the accounts whose cells a refusal for load limited, in the
// accounts' order.
func (b *Balancer) Braked() []string {
	var out []string
	for _, a := range b.Accounts {
		if b.limit[a.Name] > 0 {
			out = append(out, a.Name)
		}
	}
	return out
}

// Refused records a round in which account name's cells were refused for
// load: its limit halves from what it ran.
func (b *Balancer) Refused(name string, running int) {
	b.limit[name] = max(1, running/2)
}

// Quiet records a round without refusals: one more may run, and well clear
// of where it was refused the taught limit goes.
func (b *Balancer) Quiet(name string, running int) {
	if lim := b.limit[name]; lim > 0 {
		if lim+1 > running*2+8 {
			delete(b.limit, name)
		} else {
			b.limit[name] = lim + 1
		}
	}
}

// Park rests account name until.
func (b *Balancer) Park(name string, until time.Time) { b.parked[name] = until }

// Probe parks account name after a usage limit that gave no reset time:
// for ProbePark the first time, then twice the last probe each
// time it refuses again once that ended, up to DefaultPark. A refusal while
// it rests is the same burst ending: false, and nothing changes.
func (b *Balancer) Probe(name string, now time.Time) (time.Time, bool) {
	if !b.Parked(name, now).IsZero() {
		return time.Time{}, false
	}
	d := ProbePark
	if last := b.probe[name]; last > 0 {
		d = min(2*last, DefaultPark)
	}
	b.probe[name] = d
	b.parked[name] = now.Add(d)
	return now.Add(d), true
}

// Served records a cell under account name that finished: its next probe
// park starts at ProbePark again.
func (b *Balancer) Served(name string) { delete(b.probe, name) }

// Merge takes the parks from the shared file, which holds every park
// (this campaign's and others'), so an account unparked there runs again.
func (b *Balancer) Merge(parks map[string]Park) {
	b.parked = make(map[string]time.Time, len(parks))
	for name, p := range parks {
		b.parked[name] = p.Until
	}
}

// Park is one account at rest, and why.
type Park struct {
	Until time.Time `json:"until"`
	Why   string    `json:"why,omitempty"`
}

func parksPath(home string) string { return filepath.Join(dir(home), "parked.json") }

// LoadParks is the accounts at rest, from every campaign.
func LoadParks(home string) (map[string]Park, error) {
	b, err := os.ReadFile(parksPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Park{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("accounts: %w", err)
	}
	out := map[string]Park{}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("accounts: %s: %w", parksPath(home), err)
	}
	return out, nil
}

// SavePark adds one park to the shared file, keeping the later of two;
// parks past their time are dropped.
func SavePark(home, name string, p Park, now time.Time) error {
	parks, err := LoadParks(home)
	if err != nil {
		return err
	}
	if old, ok := parks[name]; !ok || p.Until.After(old.Until) {
		parks[name] = p
	}
	for n, q := range parks {
		if !q.Until.After(now) {
			delete(parks, n)
		}
	}
	b, err := json.MarshalIndent(parks, "", "  ")
	if err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	return writeFile(parksPath(home), b)
}

// Unpark lets account name run again, in every campaign.
func Unpark(home, name string) error {
	parks, err := LoadParks(home)
	if err != nil {
		return err
	}
	if _, ok := parks[name]; !ok {
		return fmt.Errorf("account %s is not resting", name)
	}
	delete(parks, name)
	b, err := json.MarshalIndent(parks, "", "  ")
	if err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	return writeFile(parksPath(home), b)
}

// AuthPark is how long an account whose sign-in fails rests: until the
// user signs it in again (lattice accounts add) or unparks it.
const AuthPark = 24 * time.Hour

// Refusal is what a failed cell's last words say about its account:
// "auth" for a sign-in that no longer works, "usage" for a quota that
// resets later (with when, if it said; zero when it did not, which
// Balancer.Probe parks for), "rate" for load to back off from, "" for the
// cell's own failure.
func Refusal(note string, now time.Time) (kind string, until time.Time) {
	n := strings.ToLower(note)
	// An agent's own turn limit is the unit's failure, not an account's quota.
	nl := turnLimitRE.ReplaceAllString(n, " ")
	switch {
	case strings.Contains(n, "failed to authenticate") || strings.Contains(n, "api error: 401") ||
		strings.Contains(n, "invalid api key") || strings.Contains(n, "token is invalid") || strings.Contains(n, "token has expired") ||
		strings.Contains(n, "invalid_api_key") || strings.Contains(n, "401 unauthorized") || strings.Contains(n, "refresh token") ||
		strings.Contains(n, "log in again") || strings.Contains(n, "token_expired"): // the last four: Codex
		return "auth", now.Add(AuthPark)
	case strings.Contains(n, "usage limit") || strings.Contains(nl, "limit reached") || strings.Contains(n, "out of extra usage") ||
		strings.Contains(n, "insufficient_quota") || hitLimitRE.MatchString(n) && !strings.Contains(n, "rate limit"):
		return "usage", resetTime(note, now)
	case strings.Contains(n, "rate limit") || strings.Contains(n, "rate_limit") ||
		strings.Contains(n, "overloaded") || statusCodeRE.MatchString(n):
		return "rate", time.Time{}
	}
	return "", time.Time{}
}

var (
	// epochRE is "usage limit reached|1764547200".
	epochRE = regexp.MustCompile(`\|(\d{10})\b`)
	// clockRE is "resets 3pm", "resets at 3:30 pm", "try again at 3pm",
	// "resets 4:20am (UTC)" and "resets Dec 5, 9am (Europe/London)": an
	// optional date, the clock, and the zone in brackets when there is one,
	// in the case the note gives it (zone names are case-sensitive).
	clockRE = regexp.MustCompile(`(?i)(?:resets?(?: at)?|try again at) (?:(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.? (\d{1,2}),? (?:at )?)?(\d{1,2})(?::(\d{2}))?\s*(am|pm)(?:\s*\(([A-Za-z0-9_/+-]+)\))?`)
	// hitLimitRE is Claude Code's "You've hit your 5-hour limit" (weekly,
	// Opus ...), which names no "usage limit". Only the allowance words it
	// uses, so a context window or another API's limit is not taken for one.
	hitLimitRE = regexp.MustCompile(`you(?:'ve| have)? hit your (?:(?:usage|session|daily|weekly|monthly|opus|sonnet|\d+-hour|\d+ hour) )*limit\b`)
	months     = "janfebmaraprmayjunjulaugsepoctnovdec"
	// turnLimitRE is an agent's own turn limit, which no account sets. It
	// and statusCodeRE read the lowercased note.
	turnLimitRE = regexp.MustCompile(`\b(?:max(?:imum)?[ _-]?)?turns? limit\b`)
	// statusCodeRE is a 429 or 529 said as an HTTP status: after "api
	// error", "status", "status_code=", "http/1.1", "error code" and the
	// like, after "with", "got", "received" or "returned", in brackets,
	// before its reason phrase, alone as the note or as its last word after
	// a colon. Not inside a path, a name or a longer number ("fund-429",
	// "w529", "exit status 1529").
	statusCodeRE = regexp.MustCompile(`\b(?:api error|status(?:[ _]code)?|http(?:/[\d.]+)?|error(?: code)?)\s*[:=]?\s*(?:429|529)\b|\b(?:with|got|received|returned)\s+(?:429|529)\b|\((?:429|529)\)|(?:^|[^\w/.-])(?:429 too many|529 overloaded)|^\s*(?:failed:\s*)?(?:429|529)\b|:\s*(?:429|529)\s*$`)
)

// resetTime is when a usage limit ends, from what the note says; zero
// when it does not say.
func resetTime(note string, now time.Time) time.Time {
	if m := epochRE.FindStringSubmatch(note); m != nil {
		if s, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			if t := time.Unix(s, 0); t.After(now) {
				return t
			}
		}
	}
	m := clockRE.FindStringSubmatch(note)
	if m == nil {
		return time.Time{}
	}
	h, _ := strconv.Atoi(m[3])
	mi, _ := strconv.Atoi(m[4])
	switch ampm := strings.ToLower(m[5]); {
	case ampm == "pm" && h < 12:
		h += 12
	case ampm == "am" && h == 12:
		h = 0
	}
	at := now.In(noteZone(m[6]))
	if m[1] == "" { // a clock alone: today, else tomorrow
		t := time.Date(at.Year(), at.Month(), at.Day(), h, mi, 0, 0, at.Location())
		if !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return t
	}
	day, _ := strconv.Atoi(m[2])
	month := time.Month(strings.Index(months, strings.ToLower(m[1]))/3 + 1)
	t := time.Date(at.Year(), month, day, h, mi, 0, 0, at.Location())
	if !t.After(now) { // "resets Jan 2" asked in December
		t = t.AddDate(1, 0, 0)
	}
	return t
}

// noteZone is the time zone a refusal names after its clock ("(UTC)",
// "(America/Los_Angeles)"), else this machine's: Claude Code gives the
// reset in the account's zone, which is often not the laptop's.
func noteZone(name string) *time.Location {
	if name == "" {
		return time.Local
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.Local // a zone it cannot name: the laptop's, as before
}
