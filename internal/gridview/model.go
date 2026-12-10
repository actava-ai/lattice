// Package gridview is the view of a large remote lattice:
// at hundreds or thousands of agents a tile each is noise, so the
// screen shows the overall progress (a few numbers and one cell per unit),
// what went wrong, titled by its source (a campaign's Failed list), and the
// findings, flagged ones first, which tab opens over the whole
// view, f narrows to the flagged ones and / searches. Any cell opens, also over the
// whole view: its unit's state, its whole step log, its summary and its
// findings, its live screen, and an attach to its agent's session. R reads
// the report. The mouse selects and opens what the keys do (mouse.go), and
// ? lists every key of the place it is pressed in (keys.go).
// The data comes through Source; the package never talks to Modal.
package gridview

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/theme"
)

// Cell states, in the order a bucket picks the one it shows (most urgent
// first): a cell standing for many units shows its most urgent one.
const (
	Failed    = "failed"    // out of attempts
	Waiting   = "waiting"   // the agent wants an answer
	Found     = "found"     // done, with a finding flagged high
	Retrying  = "retrying"  // an attempt failed; another is coming
	Working   = "working"   // running
	Idle      = "idle"      // alive, nothing to do (a pool agent between tasks)
	Recovered = "recovered" // done after a failed attempt
	Done      = "done"
	Skipped   = "skipped" // a unit it needed failed
	Queued    = "queued"
)

// A campaign unit's states that say what its agent does between turns:
// its background work runs, or nothing has run under it for
// minutes and it waits forever; and a unit that ended done with no
// answer in its folder, no summary.md.
const (
	Background = "background"
	Stalled    = "stalled"
	Hollow     = "hollow"
)

// Order is the cell states by urgency.
var Order = []string{Failed, Waiting, Stalled, Found, Hollow, Retrying, Working, Background, Idle, Recovered, Done, Skipped, Queued}

// urgent are the states that call for a look: n jumps to them, and their
// unit's name takes the state's colour as well as its glyph, so one stands
// out among hundreds.
var urgent = []string{Failed, Waiting, Stalled, Found}

// nameColor is the colour of a unit's name in state: the state's own when
// it is urgent, else plain.
func nameColor(state, plain string) string {
	if slices.Contains(urgent, state) {
		return looks[state].Color()
	}
	return plain
}

// look is a state's glyph and colour role. Colour is never the only
// signal: every state has its own glyph.
type look struct {
	Glyph string
	Color func() string
	Word  string
}

// legendWords say a state's Word in the legend, which has room a tile
// does not.
var legendWords = map[string]string{Background: "background work", Hollow: "ended without a result"}

var looks = map[string]look{
	Failed:    {"✖", func() string { return theme.Error }, "failed"},
	Waiting:   {"●", func() string { return theme.Waiting }, "waiting"},
	Found:     {"★", func() string { return theme.Select }, "flagged"},
	Retrying:  {"▲", func() string { return theme.Stuck }, "retrying"},
	Working:   {"►", func() string { return theme.Working }, "working"},
	Idle:      {"○", func() string { return theme.Idle }, "idle"},
	Recovered: {"◆", func() string { return theme.Subtext0 }, "recovered"},
	Done:      {"■", func() string { return theme.Idle }, "done"},
	Skipped:   {"–", func() string { return theme.Gone }, "skipped"},
	Queued:    {"·", func() string { return theme.Gone }, "queued"},
	// The outlined ► and ■ say the agent is out of its turn and the unit
	// done with nothing in it; ⧗ is the local grid's stuck, no output for
	// a long time.
	Background: {"▷", func() string { return theme.Working }, "background"},
	Stalled:    {"⧗", func() string { return theme.Waiting }, "stalled"},
	Hollow:     {"□", func() string { return theme.Waiting }, "no result"},
}

// lookOf is state's look as drawn: an unknown state looks queued. Nothing
// animates: a working unit is a static ►.
func lookOf(state string) look {
	if lk, ok := looks[state]; ok {
		return lk
	}
	return looks[Queued]
}

// rank is a state's place in Order; unknown states rank last.
func rank(state string) int {
	for i, s := range Order {
		if s == state {
			return i
		}
	}
	return len(Order)
}

// Cell is one unit or agent.
type Cell struct {
	ID    string
	State string
	Line  string // its latest update: the agent's last screen line, else its answer's headline
	Agent string // the agent of its running or last attempt
	Live  bool   // that agent is running: a big tile shows its screen
	Word  string // the word its tile shows for its state, when not the state's own ("stopped")
	Local bool   // it runs (or last ran) on this laptop, not in a sandbox
	// Alert draws the name in the Error colour and counts the cell for n,
	// though its state is not Failed: a running campaign with failed units.
	Alert bool
	// Bar, when set, is a one-line progress bar a tile draws first, and
	// Brief the text under it (Line when empty): a running campaign on the
	// home view.
	Bar   *Progress
	Brief string
	// BriefShort is Brief without its least needed part ("of $150"), which
	// a tile too narrow for Brief shows instead of cutting it.
	BriefShort string
	// Ran, when set, is how long a running unit's attempt has run ("41m")
	// and Limit the time it is given, when it has a limit ("2h"): its tile
	// and line show "41m of 2h" after its state's word. Over says it is
	// past the limit: the time takes the Waiting colour and, on a tile,
	// the place of the word, which its legend item keeps (clock.go).
	Ran, Limit string
	Over       bool
	// Use is what runs under a running unit's agent, the least telling
	// first ("3 processes, 340% CPU, GPU 92%"): a boxed tile says it in
	// its bottom border, and drops its parts from the left when narrow
	// (clock.go).
	Use string
	// Site, when set, is the campaign the cell stands for on the grid's
	// home: its tile and the record under the map (home.go).
	Site *Site
	// Unit, when set, is the campaign unit the cell stands for: its tile's
	// foot and its record under the map (bands.go).
	Unit *UnitInfo
}

// nameColor is the colour of the cell's name: the Error colour for an
// Alert, else its state's (see nameColor).
func (c Cell) nameColor(plain string) string {
	if c.Alert {
		return looks[Failed].Color()
	}
	return nameColor(c.State, plain)
}

// urgent says n stops at the cell.
func (c Cell) urgent() bool { return c.Alert || slices.Contains(urgent, c.State) }

// LocalMark marks a unit on this laptop beside its name: its state keeps
// its own glyph and colour.
const LocalMark = "⌂"

// Stat is one card: a label and a figure. States are the cell states the
// card stands for: a click on it shows only those units; a card
// without them is not clickable. Warn follows the value after a comma in
// the Waiting colour ("heading for $163"), and Note sits in the card's
// bottom border, right-aligned, as a tile's border carries its work's use
// ("$1.93 a unit").
type Stat struct {
	Label, Value string
	States       []string
	Warn, Note   string
}

// Item is one line of the alerts or findings list.
type Item struct {
	ID    string // the finding's id, shown in its detail
	Unit  string // the cell it belongs to, so it opens
	State string // its look: Failed, Waiting, Found, or Done for a plain finding
	At    time.Time
	Text  string
	Local bool // its unit runs on this laptop
	// Evidence is the path of the file a finding cites, on the volume.
	Evidence string
	// Status is empty for an open item; a finding that no longer stands
	// says so ("superseded", "retracted", "dismissed") and Why says why.
	// It is listed dimmed, never ★.
	Status, Why string
	// Kind is the finding's kind; a KindBlocker shows ⚠ before its headline.
	Kind string
	// Units, when it holds more than one, are the units the line stands
	// for: a group of the Failed list, Unit its first and Text its cause.
	// Opening it shows them through the filter.
	Units []string
	// Group names a Failed line's cause across refreshes, though its words
	// change (a reset time); Text stands in when it is empty.
	Group string
	// UnitNow is the finding's unit's state now ("done, attempt 1"), for
	// its detail: a blocker its unit got past says so.
	UnitNow string
	// more and member are a line of the findings a unit (perunit.go): the
	// unit's other findings, and a finding listed under its unit's line.
	more   int
	member bool
}

// KindBlocker is the Item.Kind of a finding that says the unit is stuck.
const KindBlocker = "blocker"

// headline is the text of it as shown, ⚠ first for a blocker.
func (it Item) headline(text string) string {
	if it.Kind == KindBlocker {
		return "⚠ " + text
	}
	return text
}

// withdrawn is text with why it no longer stands: "· <status>: <why>", or
// "· <why>" when the why already says it (superseded, replaced by).
func (it Item) withdrawn(text string) string {
	if strings.HasPrefix(it.Why, "superseded") || strings.HasPrefix(it.Why, "replaced by") {
		return text + " · " + it.Why
	}
	return text + " · " + it.Status + ": " + it.Why
}

// Snapshot is everything the screen shows at one moment.
type Snapshot struct {
	Title string // "Campaign c1125"; the header never cuts its first part
	// Where follows the title after two spaces, dim: where a campaign runs,
	// its clauses parted by commas ("pool science, 3 worker pods"). Narrow,
	// whole clauses go from its end.
	Where string
	State string // running, finished, stopped, budget, runner stopped, or a Pulse state
	// Count, when above 0, is how many things are in State, said before
	// its word: the home view's "✖ 1 error" (Pulse).
	Count int
	// StateNote follows the state word: what holds a running campaign back
	// ("paused, no new starts", "12 at once (cap 24)"); StateHeld draws
	// them in the Waiting colour: no new units start.
	StateNote string
	StateHeld bool
	Stats     []Stat
	// Progress, while a campaign runs, are its progress lines: under 160
	// columns, or when its cards cannot show their values whole, they
	// stand in place of the cards.
	Progress *Progress
	// Summary, when set, stands in place of the cards: an ended campaign's
	// outcome, which no longer changes, its groups parted by " · ". A pane
	// too narrow for it on one line wraps it at those, never cutting it.
	Summary string
	// Outcome, when set, is the ended campaign's numbers, which a map of
	// bands fits to one line in place of Summary (outcome.go).
	Outcome *Outcome
	// Note, when set, stands in place of the cards of a view with nothing
	// to count (an empty home); it wraps at its words.
	Note string
	// Facts, when set, are what the cards say in plain words, one fact
	// each ("3 campaigns", "1 running"): under 160 columns, or when the
	// cards cannot show a label or a value whole, they stand in place of
	// the cards on as many lines as they need, commas between them.
	// Progress, when set, comes first.
	Facts []string
	// Report is the report's title, when there is one to read (R): one
	// line above the map. NoReport, when there is none, says why
	// on that line ("no report: verify did not run").
	Report, NoReport string
	Cells            []Cell
	// Bands, when set, draw the map as a lattice: a band a group of units,
	// top to bottom from the inputs, the cells of each a range of Cells in
	// order (bands.go).
	Bands []Band
	// Alerts is the list above the findings: what went wrong, as its
	// source sees it. AlertsTitle heads it ("Alerts" when empty), named
	// after what it holds: "Failed" for a campaign.
	Alerts      []Item
	AlertsTitle string
	Recent      []Item
	Taken       time.Time
	// Noun is what one cell stands for ("unit" when empty); RecentTitle
	// heads the Recent list ("Findings" when empty).
	Noun, RecentTitle string
	// Findings says Recent holds findings, so f, / and Tab work even with
	// none yet: a pool's view. A campaign's view (Noun "unit") always has
	// them; the home's list is of campaigns.
	Findings bool
	// TileH, when set, is the most rows a tile takes: cells with a line or
	// two to show stay small instead of filling the screen.
	TileH int
	// Hint follows the legend while the cells all fit: where to find what
	// the view leaves out.
	Hint string
	// Now, while a campaign runs, puts its units working, waiting or
	// retrying in a strip of tiles above the map.
	Now bool
	// Accounts, when set, are the signed-in accounts (or this machine's
	// own login, with none), each with its state and quota, on a line
	// under the progress lines or cards and A's page.
	Accounts []accounts.Entry
	// Rules, when set, are a running campaign's time limits and pause
	// rules, one each ("units overtime at 2h"): the Keys page
	// lists them.
	Rules []string
	// Stale says the source could not reach what it reads live, so the
	// cells are as it last read them: the header says so in a line of its
	// own in place of the snapshot's age, and r asks a Reconnector to try
	// again.
	Stale bool
	// Home, when set, draws the view as the grid's home: the campaigns as
	// sites of a lattice, the selected one's record under it (home.go).
	Home *Home
}

// Detail is one unit opened.
type Detail struct {
	// Lines are the state line first (state · attempt (fails) · spend ·
	// box · account), which the view keeps under its title while the log
	// scrolls, then the last failure, goal and notes.
	Lines []string
	// Now, when set, is a line the view keeps under the state line: how
	// long a running unit has run and what runs under its agent.
	Now   string
	Files []string // its summary.md, or what else the source has to show
	// FilesTitle heads Files ("summary.md" when empty).
	FilesTitle string
	Items      []Item // its findings
	// Steps says the source keeps a step log for the unit, so having none
	// yet is shown; Log is that log (progress.log: tool calls, the agent's
	// own sentences, result: lines) and LogAge how old it is ("12 s old").
	Steps  bool
	Log    string
	LogAge string
	Agent  string // the agent of its running or last attempt
	Live   bool   // the agent is running: peek and attach work
	Screen string // filled by a peek
	// PeekAt is when Screen was taken, so the view says how old it is.
	PeekAt time.Time
}

// Source is where a view's data comes from: a campaign or a pool.
type Source interface {
	Snapshot(ctx context.Context) (Snapshot, error)
	Detail(ctx context.Context, cell string) (Detail, error)
	Peek(ctx context.Context, agent string) (string, error)
	// Attach is the command that joins agent's session in this terminal.
	Attach(agent string) *exec.Cmd
	// Every is how often to refresh.
	Every() time.Duration
}

// Evidencer is a Source that can show the start of a finding's evidence
// file when it is on this machine; text is "" when it is not.
type Evidencer interface {
	Evidence(ctx context.Context, it Item) (text string, err error)
}

// Historian is a Source that can say a finding's history (h): its replace
// chain and every change aimed at it, one line each, oldest first.
type Historian interface {
	History(ctx context.Context, id string) ([]string, error)
}

// Reconnector is a Source that can lose its live connection (Snapshot.Stale):
// r asks it to try again at its next snapshot.
type Reconnector interface {
	Reconnect()
}

// Reporter is a Source with a report to read in full (R): a campaign's
// REPORT.md once its final units have written it.
type Reporter interface {
	Report(ctx context.Context) (string, error)
}
