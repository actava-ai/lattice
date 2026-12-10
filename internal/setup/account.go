package setup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/theme"
)

func anthropicAccount(as []Account) (Account, bool) {
	i := slices.IndexFunc(as, func(a Account) bool { return a.Anthropic })
	if i < 0 {
		return Account{}, false
	}
	return as[i], true
}

func detectAccount(env Env) []Item {
	as, err := env.Accounts()
	if err != nil {
		return []Item{{Name: "campaign account", Detail: err.Error(), Level: Warn}}
	}
	if a, ok := anthropicAccount(as); ok {
		return []Item{{Name: "campaign account", Detail: a.Name + " (" + a.Kind + ")", Level: OK}}
	}
	return []Item{{Name: "campaign account", Detail: "none", Fix: "lattice setup accounts", Level: Warn}}
}

// accountName is "me", or the next free me-2, me-3...
func accountName(as []Account) string {
	taken := map[string]bool{}
	for _, a := range as {
		taken[a.Name] = true
	}
	name := "me"
	for n := 2; taken[name]; n++ {
		name = fmt.Sprintf("me-%d", n)
	}
	return name
}

// askAccounts is the accounts step: the Claude accounts campaign units run
// under, each kept only once a test call under it replies. Every account
// added is a wall for Esc: it is stored.
func askAccounts(ctx context.Context, r *runner, back bool) error {
	as, err := r.env.Accounts()
	if err != nil {
		r.item(Item{Name: "campaign accounts", Detail: err.Error(), Fix: "lattice accounts ls", Level: Warn})
		return nil //nolint:nilerr // an unreadable registry is shown with its fix; the run goes on
	}
	r.signedNote(as)
	for {
		_, has := anthropicAccount(as)
		v, err := r.choose(ctx, "Add a Claude account for campaigns", []option{
			{value: "signin", label: "Sign in with a Claude subscription", hint: "opens a browser", rec: !has},
			{value: "paste", label: "Paste an API key or token"},
			{value: "done", label: "Done", rec: has},
		}, "", frame{back: back && !r.walled})
		if err != nil || v == "done" {
			return err
		}
		name, err := r.typed(ctx, "Account name", accountName(as), func(s string) string {
			if !accounts.ValidName(s) {
				return "Want lowercase letters, digits and -, starting with a letter."
			}
			return ""
		}, frame{notes: []string{"Campaigns pick accounts by this name."}, back: true})
		if errors.Is(err, errBack) {
			continue
		}
		if err != nil {
			return err
		}
		ok, err := r.signAccount(ctx, name, v == "paste")
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		r.walled = true
		r.ans.added = append(r.ans.added, name)
		r.signed = append(r.signed, "account "+name)
		as = append(as, Account{Name: name, Anthropic: true})
		more, err := r.confirm(ctx, "Add another account?", false, frame{})
		if err != nil || !more {
			return err
		}
	}
}

// kindSaid is an account kind as the Signed in note says it.
var kindSaid = map[string]string{
	accounts.OAuth: "subscription", accounts.APIKey: "API key", accounts.ChatGPT: "ChatGPT for Codex",
	accounts.OpenAIKey: "OpenAI API key for Codex",
}

// signedNote lists the accounts already signed in, one a line, and the
// command for an OpenAI account when codex is on PATH.
func (r *runner) signedNote(as []Account) {
	w := 0
	for _, a := range as {
		w = max(w, len(a.Name))
	}
	var lines []string
	for _, a := range as {
		kind := kindSaid[a.Kind]
		if kind == "" {
			kind = a.Kind
		}
		lines = append(lines, r.st.text(a.Name)+strings.Repeat(" ", w-len(a.Name))+"  "+r.st.idle(kind))
	}
	if r.env.Codex != nil && r.env.Codex() {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, r.st.idle("OpenAI for Codex: lattice accounts add <name> --codex"))
	}
	switch {
	case len(as) > 0:
		r.note("Signed in", theme.Working, lines)
	case len(lines) > 0:
		r.note("Accounts", theme.Idle, lines)
	}
}

// signAccount gets one secret and tests it; false asks again.
func (r *runner) signAccount(ctx context.Context, name string, paste bool) (bool, error) {
	q := "Token or API key for " + name
	if !paste {
		r.space()
		r.say(r.st.rail(r.st.idle("A browser opens: sign in there as the account you want for " + name + ".")))
		if err := r.env.SetupToken(ctx, name); err != nil {
			r.space()
			r.say(r.st.failed("Sign-in cancelled"))
			return false, nil //nolint:nilerr // a cancelled sign-in asks again
		}
		q = "Token claude setup-token printed"
	}
	secret, err := r.secret(ctx, q)
	if err != nil {
		return false, err
	}
	if secret == "" {
		return false, nil
	}
	line, d, err := r.wait(ctx, liveLabel, func(ctx context.Context) (string, error) {
		return r.env.TryAccount(ctx, name, secret, paste)
	})
	switch {
	case err == nil:
		r.fact("Account "+name+" added", "Claude replied in "+seconds(d))
		return true, nil
	case errors.Is(err, ErrSkipped):
		r.space()
		r.item(Item{Name: "check skipped", Detail: "the account was not kept", Level: Skip})
	default:
		r.space()
		r.say(r.st.failed("Claude did not reply: " + line))
	}
	return false, nil
}
