package main

// A campaign's accounts: the start refuses one whose goal units would
// have no account of the user's own, and cells are spread over those
// signed in.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// errNoAccount refuses a campaign whose Claude cells would have no account
// of the user's own. A pool's Modal Secret is shared by everyone
// in the Modal workspace, so it is never the fallback.
var errNoAccount = errors.New("campaign: no Claude account signed in: its goal units would run under no key of yours. Sign in your own with `lattice accounts add <name>` (or `--api-key`), check it with `lattice accounts test`, then start the campaign again")

// errNoOpenAI is the same for Codex units: a pool Secret's
// OPENAI_API_KEY is never the fallback either.
var errNoOpenAI = errors.New("campaign: no OpenAI account signed in: its Codex units would run under no key of yours. Sign in your own with `lattice accounts add <name> --codex` (or `--codex --api-key`), check it with `lattice accounts test <name>`, then start the campaign again")

// signedIn reports which providers the user signed an account in for; an
// unreadable registry counts as none, so the campaign stops with how to
// sign one in.
func signedIn() func(provider string) bool {
	as, _ := accounts.Load(logx.Home())
	return func(provider string) bool {
		for _, a := range as {
			if a.Provider() == provider {
				return true
			}
		}
		return false
	}
}

// needAccount is nil when the campaign can start: every goal unit's tool
// has an account of its provider signed in. Shell units need none.
func needAccount(spec campaign.Spec, has func(provider string) bool) error {
	for _, u := range spec.Units {
		if u.Goal == "" {
			continue
		}
		switch p := accounts.ProviderOf(u.Tool); {
		case p == accounts.OpenAI && !has(p):
			return errNoOpenAI
		case p == accounts.Anthropic && !has(p):
			return errNoAccount
		}
	}
	return nil
}

// useAccounts spreads the campaign's cells over the user's accounts when
// any are signed in: the runner balances them, and every worker
// pod started from now on holds their secrets. It returns them for the
// local box; none leaves every cell on its box's own login.
//
// A ChatGPT login goes to worker pods only as a copy fresh
// enough that Codex never refreshes it there (accounts.ShipFor, counted
// from the copy's own last refresh); the local box uses the login itself.
func useAccounts(ctx context.Context, r *campaign.Runner, c *poolctl.Ctl) (map[string]string, error) {
	home := logx.Home()
	as, err := accounts.Load(home)
	if err != nil || len(as) == 0 {
		return nil, err
	}
	env, err := accounts.Env(home, as)
	if err != nil {
		return nil, err
	}
	shipped := map[string]time.Time{} // ChatGPT logins copied to pods: when each copy was refreshed
	podEnv := maps.Clone(env)
	for _, a := range as {
		if a.Kind != accounts.ChatGPT {
			continue
		}
		if at, err := accounts.LastRefresh(home, a.Name); err == nil && accounts.Shippable(home, a, time.Now()) {
			shipped[a.Name] = at
		} else {
			delete(podEnv, a.Var())
			fmt.Printf("account %s: its Codex login is too old to copy to the pool's sandboxes; its units run on this machine until Codex refreshes it\n", a.Name)
		}
	}
	if err := c.SetCellEnv(ctx, podEnv); err != nil {
		return nil, err
	}
	r.Accounts = accounts.NewBalancer(as)
	r.Stale = c.Stale // a pod from before an account was added or signed in again
	r.Ships = func(a accounts.Account) bool {
		if a.Kind != accounts.ChatGPT {
			return true
		}
		at, ok := shipped[a.Name]
		return ok && time.Since(at) < accounts.ShipFor
	}
	maps.Copy(env, accounts.HomeEnv(home, as))
	return env, nil
}
