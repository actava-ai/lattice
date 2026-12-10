package setup

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/theme"
)

// ClaudeInstall is the line that installs Claude Code; lattice never runs it.
const ClaudeInstall = "npm install -g @anthropic-ai/claude-code"

const liveLabel = "Asking Claude for one short reply (Haiku)"

// SignInItem is the sign-in line for what `claude auth status` said.
func SignInItem(in bool, err error) Item {
	switch {
	case err != nil:
		return Item{Name: "Claude sign-in", Detail: "could not tell: " + err.Error(), Level: Warn}
	case in:
		return Item{Name: "Claude sign-in", Detail: "signed in", Level: OK}
	}
	return Item{Name: "Claude sign-in", Detail: "not signed in", Fix: "claude auth login", Level: Fail}
}

func detectClaude(ctx context.Context, env Env) []Item {
	it := env.Claude(ctx)
	if it.Level == Fail {
		return []Item{it}
	}
	a, err := env.Auth(ctx)
	return []Item{it, SignInItem(a.LoggedIn, err)}
}

// signedIn is "signed in (Max)": the plan, never the email.
func signedIn(a Auth) string {
	if a.Plan == "" {
		return "signed in"
	}
	return "signed in (" + strings.ToUpper(a.Plan[:1]) + a.Plan[1:] + ")"
}

// checkResult is what the spinner's checks found.
type checkResult struct {
	items  []Item
	claude Item
	asked  bool // the live check ran
	reply  string
	err    error
	took   time.Duration
}

// askChecks is the checks step: tmux, locale, PATH, Claude Code, its sign-in
// and one live Haiku reply under one spinner, then a This machine note
// of what was found. A failure first opens that item's fix flow.
func askChecks(ctx context.Context, r *runner, _ bool) error {
	var c checkResult
	_, _, _ = r.wait(ctx, "Checking this machine", func(ctx context.Context) (string, error) {
		c.items, c.claude = r.env.Machine(ctx), r.env.Claude(ctx)
		if Required(c.items) || c.claude.Level == Fail {
			return "", nil
		}
		r.loadAuth(ctx)
		if !r.auth.LoggedIn && r.authErr == nil {
			return "", nil
		}
		start := r.env.Now()
		c.asked = true
		c.reply, c.err = r.env.LiveCheck(ctx)
		c.took = r.env.Now().Sub(start)
		return "", nil
	})
	if c.asked && c.err == nil {
		r.claude = Item{Name: "Claude Code", Detail: signedIn(r.auth), Level: OK}
		r.machineNote(c.items, r.claude, Item{Name: "Claude replied in " + seconds(c.took), Level: OK})
		return nil
	}
	items, err := r.fixMachine(ctx, c.items)
	if err != nil {
		return err
	}
	if err := r.fixClaude(ctx, c.claude); err != nil {
		return err
	}
	r.loadAuth(ctx)
	r.claude, err = r.signIn(ctx, c)
	if err == nil {
		r.machineNote(items, r.claude)
	}
	return err
}

// machineNote is what the checks found: each item a line, the note's ◇
// in the colour of the worst.
func (r *runner) machineNote(items []Item, more ...Item) {
	tone := theme.Working
	var lines []string
	for _, it := range append(slices.Clone(items), more...) {
		lines = append(lines, r.st.noteItem(it)...)
		if it.Level == Warn || it.Level == Skip {
			tone = theme.Waiting
		}
	}
	r.note("This machine", tone, lines)
}

// fixClaude waits for Claude Code to be installed.
func (r *runner) fixClaude(ctx context.Context, it Item) error {
	for it.Level == Fail {
		r.space()
		r.say(r.st.failed("Claude Code is not installed"))
		r.say(r.st.rail(r.st.text(ClaudeInstall)))
		r.hint("Install it in another terminal, then Enter checks again")
		if _, err := r.key(ctx, string(Enter)); err != nil {
			return err
		}
		it = r.env.Claude(ctx)
	}
	return nil
}

// signIn handles what the spinner left: a sign-in, a failed live reply, or
// a live reply still to ask for once the machine was fixed.
func (r *runner) signIn(ctx context.Context, c checkResult) (Item, error) {
	switch {
	case c.asked && errors.Is(c.err, ErrSkipped):
		return r.skipClaude(), nil
	case c.asked:
		r.space()
		r.say(r.st.failed("Claude did not reply: " + c.reply))
		if skip, err := r.again(ctx); err != nil || skip {
			return r.skipClaude(), err
		}
		return r.claudeSignIn(ctx, true)
	case !r.auth.LoggedIn && r.authErr == nil:
		r.space()
		r.say(r.st.failed("Claude Code is not signed in"))
		if k, err := r.askKey(ctx, string(Enter)+"s", "Enter signs in (opens a browser)", "s skips"); err != nil || k == 's' {
			return r.skipClaude(), err
		}
		return r.claudeSignIn(ctx, true)
	}
	return r.claudeSignIn(ctx, false)
}

// claudeSignIn signs in when login, then asks for a live reply, until one
// comes or the user skips.
func (r *runner) claudeSignIn(ctx context.Context, login bool) (Item, error) {
	for {
		if login {
			r.space()
			r.say(r.st.dim("Signing in: claude auth login opens a browser."))
			if err := r.env.Attach(ctx, "claude", "auth", "login"); err != nil {
				r.say(r.st.failed("Sign-in cancelled"))
				if skip, err := r.again(ctx); err != nil || skip {
					return r.skipClaude(), err
				}
				continue
			}
			r.walled = true
			r.signed = append(r.signed, "Claude Code")
		}
		line, d, err := r.wait(ctx, liveLabel, r.env.LiveCheck)
		switch {
		case err == nil:
			return Item{Name: "Claude Code", Detail: "signed in, replied in " + seconds(d), Level: OK}, nil
		case errors.Is(err, ErrSkipped):
			return r.skipClaude(), nil
		}
		r.space()
		r.say(r.st.failed("Claude did not reply: " + line))
		if skip, err := r.again(ctx); err != nil || skip {
			return r.skipClaude(), err
		}
		login = true
	}
}

// again asks to sign in again or skip.
func (r *runner) again(ctx context.Context) (skip bool, err error) {
	k, err := r.askKey(ctx, string(Enter)+"s", "Enter signs in again", "s skips")
	return k == 's', err
}

func (r *runner) skipClaude() Item {
	return Item{Name: "Claude Code", Detail: "not checked", Fix: "lattice setup claude", Level: Skip}
}
