// Package setup is lattice's first-run wizard: a welcome,
// quick or full setup, the checks, then one question at a time with
// arrow-key prompts and a review before config.toml is written. Steps run
// over an injected Env so tests drive every branch with no real claude,
// modal or network. Inline prompts in the scrollback, not a full-screen
// program: steps hand the terminal to claude and modal to sign in.
package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Account is a campaign account as setup sees it.
type Account struct {
	Name, Kind string
	Anthropic  bool // a Claude account (subscription token or API key)
}

// Auth is what `claude auth status --json` says: signed in, and the plan
// (subscriptionType, "max"), never the email.
type Auth struct {
	LoggedIn bool
	Plan     string
}

// Agent is one coding tool the built-in profiles run, by its command:
// copilot runs both copilot and claude-copilot.
type Agent struct {
	Command   string
	Profiles  []string
	Installed bool
	Install   string // the line that installs it; lattice never runs it
}

// Pool is a [pools.<name>] section as setup sees it.
type Pool struct {
	Name     string
	Provider string // pool.ProviderModal, ProviderDaytona or ProviderE2B; "" is Modal
	E2BPlan  string // pool.E2BHobby or pool.E2BPro, on E2B
	Max      int
	Local    string // "auto", "off" or a count
	GPU      bool   // gpu or worker_gpu is set: Daytona and E2B cannot run the pool
	Region   string
	Secrets  []string
}

// Current is what config.toml sets now, for the defaults the questions
// preselect and the edits the review lists.
type Current struct {
	Profile       string // [defaults] profile
	DefaultMode   string // [defaults] mode
	ClaudeMode    string // claude's effective mode
	ClaudeModeSet bool   // [profile.claude] sets mode
	Pools         []Pool
}

// Env is everything the wizard reads, runs and asks.
type Env struct {
	Out   io.Writer // prompts, the spinner and every line: one writer owns the cursor
	Style Style
	Live  bool       // Out redraws in place: prompts redraw, the spinner animates
	Width func() int // Out's width in cells, read at each redraw; nil: 80
	Now   func() time.Time
	Home  string // the lattice home, for setup.json
	// HomeSet: LATTICE_HOME moved the home, so a command run in another
	// terminal must name it too.
	HomeSet bool
	Config  string // config.toml
	Log     *slog.Logger

	// Key reads one keypress (Enter as '\r', the arrows as KeyUp...); an
	// error stops the run.
	Key func(ctx context.Context) (rune, error)
	// Flush drops keys typed ahead, before a prompt shows; nil: none.
	Flush func()
	// Hold keeps the terminal raw, cursor hidden, for one prompt; nil: none.
	Hold func() (release func())

	Machine func(ctx context.Context) []Item // tmux, locale, ~/.local/bin
	Claude  func(ctx context.Context) Item   // the grid's claude on PATH
	Auth    func(ctx context.Context) (Auth, error)
	// Attach runs tool ("claude" or "modal") on this terminal; Ctrl-C
	// ends only it.
	Attach func(ctx context.Context, tool string, args ...string) error
	// LiveCheck asks Haiku for one word under the user's own login: the
	// reply, or the last line of the failure (ErrSkipped on Ctrl-C).
	LiveCheck  func(ctx context.Context) (string, error)
	SetupToken func(ctx context.Context, name string) error
	// TryAccount tests secret as account name and keeps it only when
	// Claude replies; pasted lets the secret say its kind.
	TryAccount func(ctx context.Context, name, secret string, pasted bool) (string, error)
	Accounts   func() ([]Account, error)
	Codex      func() bool // codex on PATH

	Agents  func(ctx context.Context) []Agent
	Current func() (Current, error)

	ModalCreds func() bool
	ModalCLI   func() bool
	// DaytonaKey says where a Daytona key is, without reading it:
	// DaytonaKeyEnv or the key file.
	DaytonaKey func() (source string, ok bool)
	// CheckDaytona reads the key's scopes and its organization's limits;
	// key "" checks the key DaytonaKey names. A key Daytona refuses is
	// ErrDaytonaRefused, one short of scopes DaytonaScopes; any other
	// error is Daytona not reached.
	CheckDaytona func(ctx context.Context, key string) (DaytonaAccount, error)
	// SaveDaytonaKey keeps a pasted key in the key file (0600).
	SaveDaytonaKey func(key string) error
	// E2BKey says where an E2B key is, without reading it: E2BKeyEnv or
	// the key file.
	E2BKey func() (source string, ok bool)
	// CheckE2B sees that E2B takes the key; key "" checks the one E2BKey
	// names. A key E2B refuses is ErrE2BRefused, another answer
	// E2BAnswered; any other error is E2B not reached.
	CheckE2B func(ctx context.Context, key string) error
	// SaveE2BKey keeps a pasted key in the key file (0600).
	SaveE2BKey func(key string) error
	PoolBinary func() error
	SourceRepo func() (string, bool) // the lattice checkout this binary was built in
}

// steps are the parts `lattice setup <step>` runs one of.
var steps = map[string][]string{
	"claude":    {"checks"},
	"agents":    {"agents", "profile", "permissions"},
	"campaigns": {"campaigns", "plan", "provider", "pool", "max", "local"},
	"accounts":  {"accounts"},
}

// Steps names the steps `lattice setup <step>` runs one of.
func Steps() []string { return []string{"claude", "agents", "campaigns", "accounts"} }

// Check is every step's checklist, for `lattice setup --check`.
func Check(ctx context.Context, env Env) []Item {
	out := env.Machine(ctx)
	out = append(out, detectClaude(ctx, env)...)
	out = append(out, detectCampaigns(env)...)
	return append(out, detectAccount(env)...)
}

// Result says how a run ended.
type Result struct {
	OpenGrid bool // the user asked for the grid
	Stopped  bool // the user stopped
}

type runner struct {
	env    Env
	st     Style
	state  State
	cur    Current
	curErr error
	full   bool // every question, not quick setup
	single bool // lattice setup <step>

	auth     Auth
	authErr  error
	authRead bool
	agents   []Agent
	ans      answers
	asked    []string // the questions answered, in order
	walled   bool     // the question did what Esc cannot undo
	claude   Item     // the Claude Code line of Next steps
	signed   []string // what was signed in, for a stop

	gap   bool     // the last line printed was no spacer
	drawn int      // live frame lines on screen
	last  []string // the frame printed last, without a live terminal
	tape  tape     // what was printed for good, for a resize

	sec  string          // the section shown last
	seen map[string]bool // the sections shown
	// counted are the sections the counter counts, fixed at the first
	// divider.
	counted []string

	shown map[string]bool // checks whose failure stays on screen above the note
}

// say prints a line, wrapped to the terminal's width; gap notes that the
// next block needs a │ spacer above it.
func (r *runner) say(s string) {
	for _, l := range r.fit(s) {
		fmt.Fprintln(r.env.Out, l)
	}
	r.tape.lines = append(r.tape.lines, s)
	r.gap = s != "" && s != r.st.rail("") && s != r.st.top("")
}

// space starts a block: one │ line after the one before, never two.
func (r *runner) space() {
	if r.gap {
		r.say(r.st.rail(""))
	}
}

func (r *runner) item(it Item) {
	for _, l := range r.st.item(it) {
		r.say(l)
	}
}

// note prints a note box as its own block.
func (r *runner) note(title, tone string, lines []string) {
	r.space()
	for _, l := range r.st.box(title, tone, lines, r.width()) {
		r.say(l)
	}
}

// fact prints a finished thing the way an answer collapses: `◇  title`
// over `│  text`.
func (r *runner) fact(title, text string) {
	r.space()
	for _, l := range r.st.answered(title, text) {
		r.say(l)
	}
}

// hint is a fix flow's key line; keys typed ahead are dropped first.
func (r *runner) hint(p ...string) { r.flush(); r.say(r.st.hint(p...)) }

// flush drops keys typed ahead: called before a prompt shows, so a key
// meant for an earlier screen never answers it.
func (r *runner) flush() {
	if r.env.Flush != nil {
		r.env.Flush()
	}
}

// loadAuth asks claude auth status once a run.
func (r *runner) loadAuth(ctx context.Context) {
	if !r.authRead {
		r.auth, r.authErr = r.env.Auth(ctx)
		r.authRead = true
	}
}

// Run runs the wizard (name "") or the one step named.
func Run(ctx context.Context, env Env, name string) (Result, error) {
	if name != "" && steps[name] == nil {
		return Result{}, fmt.Errorf("no setup step %q: want %s", name, strings.Join(Steps(), ", "))
	}
	st, _, err := LoadState(env.Home)
	if err != nil && env.Log != nil {
		env.Log.Warn("setup.json", "err", err)
	}
	r := &runner{env: env, st: env.Style, state: st, single: name != "", full: name != ""}
	r.cur, r.curErr = env.Current()
	if env.Agents != nil {
		r.agents = env.Agents(ctx)
	}
	if name != "" {
		return r.one(ctx, name)
	}
	return r.wizard(ctx)
}

// wizard is a whole run: welcome, questions, review, Next steps.
func (r *runner) wizard(ctx context.Context) (Result, error) {
	how, err := r.welcome(ctx)
	if err != nil || how == "keep" {
		// Any way out of the first question counts as Keep my setup.
		r.state.Wizard = WizardVersion
		if serr := r.saveState(); serr != nil {
			return Result{}, serr
		}
		if err != nil {
			r.end(r.st.text(stopLine))
			return Result{Stopped: true}, nil //nolint:nilerr // a stop at the welcome is an answer, not a failure
		}
		r.end(r.st.text("Kept your setup."))
		return Result{OpenGrid: true}, nil
	}
	r.full = how == "full"
	qs := r.questions(nil)
	if err := r.walk(ctx, qs, 0, nil); err != nil {
		return r.stopped(err)
	}
	if res, ok, err := r.review(ctx, qs); !ok || err != nil {
		return res, err
	}
	r.state.Wizard = WizardVersion
	r.state.CompletedAt = r.env.Now().UTC()
	if err := r.saveState(); err != nil {
		return Result{}, err
	}
	return r.nextSteps(ctx)
}

// one runs `lattice setup <step>`: its questions and, when they changed
// config.toml, its review.
func (r *runner) one(ctx context.Context, name string) (Result, error) {
	r.say(r.st.top("lattice setup " + name))
	qs := r.questions(steps[name])
	if name == "accounts" {
		r.ans.campaigns = "any" // the step asks whether or not a pool is set up
	}
	if err := r.walk(ctx, qs, 0, nil); err != nil {
		return r.stopped(err)
	}
	if res, ok, err := r.review(ctx, qs); !ok || err != nil {
		return res, err
	}
	r.end(r.st.text("Done."))
	return Result{}, r.saveState()
}

// stopLine is what a stopped run ends on.
const stopLine = "Setup stopped. Nothing written to config.toml."

// stopped ends a run stopped after the welcome: nothing was written.
func (r *runner) stopped(err error) (Result, error) {
	if !errors.Is(err, ErrStop) {
		return Result{}, err
	}
	r.end(r.st.text(stopLine))
	if len(r.signed) > 0 {
		r.say("   " + r.st.idle("Signed in: "+strings.Join(r.signed, ", ")))
	}
	return Result{Stopped: true}, r.saveState()
}

func (r *runner) saveState() error { return SaveState(r.env.Home, r.state) }

// question is one screen of the run. An action does things (checks,
// sign-ins); Esc never goes back into one.
type question struct {
	id, label string
	section   string // the group it is shown under (sections.go)
	action    bool
	when      func(r *runner) bool
	ask       func(ctx context.Context, r *runner, back bool) error
}

// walk asks qs from i in order, those whose when holds. Esc goes back to
// the question answered before, as far as the last one that walled (a
// sign-in, an account added). only, when set, skips questions it rejects.
func (r *runner) walk(ctx context.Context, qs []question, i int, only func(question) bool) error {
	var hist []int
	for i < len(qs) {
		q := qs[i]
		if (q.when != nil && !q.when(r)) || (only != nil && !only(q)) {
			i++
			continue
		}
		if only == nil {
			r.enter(q.section)
		}
		r.walled = false
		err := q.ask(ctx, r, len(hist) > 0)
		if errors.Is(err, errBack) && len(hist) > 0 {
			i, hist = hist[len(hist)-1], hist[:len(hist)-1]
			continue
		}
		if err != nil {
			return err
		}
		if !slices.Contains(r.asked, q.id) {
			r.asked = append(r.asked, q.id)
		}
		switch {
		case r.walled:
			hist = nil
		case !q.action:
			hist = append(hist, i)
		}
		i++
	}
	return nil
}

// seconds is d as "3s".
func seconds(d time.Duration) string { return fmt.Sprintf("%ds", int(d.Round(time.Second).Seconds())) }

// wait runs fn behind one status line on Out: a spinner and
// the seconds so far, redrawn every 100 ms where Out is live, printed once
// where it is not.
func (r *runner) wait(ctx context.Context, label string, fn func(context.Context) (string, error)) (string, time.Duration, error) {
	start := r.env.Now()
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		s, err := fn(ctx)
		ch <- res{s, err}
	}()
	r.space()
	if !r.env.Live {
		r.say(r.st.rail(r.st.text(label)))
		v := <-ch
		return v.s, r.env.Now().Sub(start), v.err
	}
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for i := 0; ; i++ {
		select {
		case v := <-ch:
			fmt.Fprint(r.env.Out, "\r\x1b[K")
			return v.s, r.env.Now().Sub(start), v.err
		case <-t.C:
			el := r.env.Now().Sub(start)
			line := r.st.spinner(i) + "  " + r.st.text(label) + "  " + r.st.idle(seconds(el))
			if el >= 15*time.Second {
				line += r.st.idle(r.st.sep() + "Ctrl-C skips")
			}
			fmt.Fprint(r.env.Out, "\r"+ansi.Truncate(line, r.width()-1, "")+"\x1b[K")
		}
	}
}
