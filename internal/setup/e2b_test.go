package setup

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/actava-ai/lattice/internal/e2bx"
	"github.com/actava-ai/lattice/internal/pool"
)

// The campaigns step on E2B: the provider question, the plan, the key
// (found, pasted, refused, skipped), sandboxes at once capped by the
// plan, a kept or changed pool, and the review's provider and plan lines.
func TestE2BCampaigns(t *testing.T) {
	e2b := []rune{KeyDown, KeyDown, Enter} // Modal is recommended (signed in); E2B is two below it
	hobby, pro := []rune{Enter}, []rune{KeyDown, Enter}
	rest := []rune{Enter, Enter, Enter, Enter} // pool name, sandboxes at once, this machine, Save
	newPool := func(plan, most string) string {
		return "[pools.main]\nprovider = \"e2b\"\ne2b_plan = \"" + plan + "\"\nprofile = \"claude\"\nmax = \"" + most + "\"\nlocal_agents = \"auto\"\n"
	}
	keys := func(parts ...[]rune) []rune { return slices.Concat(parts...) }
	for _, tc := range []struct {
		name    string
		keys    []rune
		setup   func(f *fake)
		want    string
		has     []string
		lacks   []string
		checked []string
		saved   []string
	}{
		{"Hobby: a pasted key is checked, then kept", keys(e2b, hobby, rest), func(f *fake) {
			f.secrets = []string{"e2b_good"}
		}, newPool("hobby", "10"), []string{
			"o  Run campaigns in the cloud?\n|  E2B",
			"*  Which E2B plan?\n|  1 Hobby  10 sandboxes, 1 hour each  Enter\n|  2 Pro    100 sandboxes, 24 hours each\n|  An E2B key cannot read its own plan, so lattice asks:",
			"o  Which E2B plan?\n|  Hobby",
			"|  Paste a key made at console.e2b.dev/?tab=keys\n",
			"|  Checking the key with E2B",
			"o  E2B key saved\n|  ~/.lattice/e2b/key",
			"o  E2B -", "ok E2B key  ~/.lattice/e2b/key | Hobby: 10 sandboxes, 1 hour each  |", "ok sandbox binary  found",
			"1 Up to 10        recommended  E2B Hobby",
			"|  [pools.main]", "|  + provider = \"e2b\"", "|  + e2b_plan = \"hobby\"",
		}, []string{"Up to 100"}, []string{"e2b_good"}, []string{"e2b_good"}},
		{"Pro", keys(e2b, pro, rest), func(f *fake) {
			f.secrets = []string{"e2b_k"}
		}, newPool("pro", "100"), []string{"o  Which E2B plan?\n|  Pro", "1 Up to 100       recommended  E2B Pro", "Pro: 100 sandboxes, 24 hours each"},
			[]string{"Up to 10 "}, []string{"e2b_k"}, []string{"e2b_k"}},
		{"E2B_API_KEY: no prompt", keys(e2b, hobby, rest), func(f *fake) {
			f.e2bSrc = E2BKeyEnv
		}, newPool("hobby", "10"), []string{"ok E2B key  E2B_API_KEY"}, []string{"E2B API key"}, []string{""}, nil},
		{"refused: says why, pastes again", keys(e2b, hobby, []rune{Enter}, rest), func(f *fake) {
			f.secrets = []string{"e2b_old", "e2b_new"}
			f.e2bErrs = []error{ErrE2BRefused}
		}, newPool("hobby", "10"), []string{
			"x  E2B refused the key.\n|  Make a new one at console.e2b.dev/?tab=keys.\n",
			"|  Enter pastes again | s skips",
		}, nil, []string{"e2b_old", "e2b_new"}, []string{"e2b_new"}},
		{"refused, skipped", keys(e2b, hobby, []rune{'s'}), func(f *fake) {
			f.secrets = []string{"e2b_x"}
			f.e2bErrs = []error{ErrE2BRefused}
		}, "", []string{"! E2B key  did not pass the check", "Campaigns left for later: lattice setup campaigns"}, nil, []string{"e2b_x"}, nil},
		{"an empty paste skips", keys(e2b, hobby), func(f *fake) {
			f.secrets = []string{""}
		}, "", []string{"o  E2B -", "! E2B key  not found", "Campaigns left for later: lattice setup campaigns"}, nil, nil, nil},
		{"a failing E2B_API_KEY is checked again, not pasted over", keys(e2b, hobby, []rune{Enter, 's'}), func(f *fake) {
			f.e2bSrc = E2BKeyEnv
			f.e2bErrs = []error{ErrE2BRefused, ErrE2BRefused}
		}, "", []string{
			"|  E2B_API_KEY is set and is used over a pasted key: fix or unset it.",
			"|  Enter checks again | s skips",
		}, []string{"Paste your E2B"}, []string{"", ""}, nil},
		{"E2B not reached: the same key again", keys(e2b, hobby, []rune{Enter}, rest), func(f *fake) {
			f.secrets = []string{"e2b_k"}
			f.e2bErrs = []error{errors.New("dial tcp: no route to host")}
		}, newPool("hobby", "10"), []string{
			"x  Could not reach E2B: dial tcp: no route to host.\n|  Nothing was saved.",
			"|  Enter tries again | s skips",
		}, nil, []string{"e2b_k", "e2b_k"}, []string{"e2b_k"}},
		{"E2B answered: the same key again", keys(e2b, hobby, []rune{'s'}), func(f *fake) {
			f.secrets = []string{"e2b_k"}
			f.e2bErrs = []error{E2BAnswered("Internal Server Error")}
		}, "", []string{"x  E2B answered: Internal Server Error.\n|  Nothing was saved.", "|  Enter tries again | s skips"},
			nil, []string{"e2b_k"}, nil},
		{"a number over the plan is lowered", keys(e2b, hobby, []rune{Enter, KeyDown, Enter, Backspace, Backspace, Backspace, '2', '0', Enter, Enter, Enter}), func(f *fake) {
			f.secrets = []string{"e2b_k"}
		}, newPool("hobby", "10"), []string{"o  Sandboxes at once: 10\n|  lowered from 20: E2B Hobby runs 10 at once\n"},
			nil, []string{"e2b_k"}, []string{"e2b_k"}},
		{"a kept pool names its provider and plan", []rune{Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "main", Provider: "e2b", E2BPlan: "hobby", Max: 10, Local: "off"}}
		}, "", []string{"|  main | E2B Hobby | up to 10 sandboxes", "|  Units run on E2B only."}, nil, nil, nil},
		{"Change it moves a Modal pool to E2B", []rune{KeyDown, Enter, KeyDown, KeyDown, Enter, Enter, Enter, Enter, Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "science", Max: 100, Local: "auto"}}
			f.secrets = []string{"e2b_k"}
		}, "[pools.science]\nprovider = \"e2b\"\ne2b_plan = \"hobby\"\nmax = \"10\"\n", []string{
			"o  Which provider?\n|  E2B", "o  Which E2B plan?\n|  Hobby", "o  E2B -",
			"|  ~ provider = \"e2b\"  was \"modal\"", "|  + e2b_plan = \"hobby\"", "|  ~ max = \"10\"  was \"100\"",
		}, []string{"E2B cannot run"}, []string{"e2b_k"}, []string{"e2b_k"}},
		{"a pool with GPUs stays on Modal", []rune{KeyDown, Enter, KeyDown, KeyDown, Enter, KeyUp, KeyUp, Enter, Enter, Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "science", Max: 100, Local: "auto", GPU: true}}
		}, "", []string{
			"|  x  This pool gives agents GPUs, which E2B cannot run:\n|  keep Modal, or remove gpu and worker_gpu from the pool first.\n",
			"o  Which provider?\n|  Modal",
		}, []string{"Which E2B plan?", "Paste your E2B"}, nil, nil},
		{"a kept pool's plan is recommended; another plan rewrites it", []rune{KeyDown, Enter, Enter, KeyDown, Enter, Enter, Enter, Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "main", Provider: "e2b", E2BPlan: "hobby", Max: 10, Local: "auto"}}
			f.e2bSrc = "~/.lattice/e2b/key"
		}, "[pools.main]\ne2b_plan = \"pro\"\nmax = \"100\"\n", []string{
			"|  1 Hobby  recommended  10 sandboxes, 1 hour each  Enter",
			"|  ~ e2b_plan = \"pro\"  was \"hobby\"", "|  ~ max = \"100\"  was \"10\"",
		}, []string{"~ provider"}, []string{""}, nil},
		// Review: Change something, E2B plan, Pro: sandboxes at once is
		// asked again under the new plan.
		{"a plan changed from the review asks sandboxes at once again", keys(e2b, hobby, rest[:3], []rune{KeyDown, Enter, KeyDown, Enter, KeyDown, Enter, Enter, Enter}), func(f *fake) {
			f.secrets = []string{"e2b_k"}
		}, newPool("pro", "100"), []string{
			"o  Change which answer?\n|  E2B plan", "o  Which E2B plan?\n|  Pro", "o  How many sandboxes at once?\n|  Up to 100",
		}, nil, []string{"e2b_k"}, []string{"e2b_k"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.keys...)
			if tc.setup != nil {
				tc.setup(f)
			}
			check := f.env.CheckE2B
			f.env.CheckE2B = func(ctx context.Context, key string) error {
				if len(f.e2bSaved) > 0 {
					f.e2bSaved = append(f.e2bSaved, "kept before its check")
				}
				return check(ctx, key)
			}
			f.run(t, "campaigns")
			if got := f.config(t); got != tc.want {
				t.Errorf("config.toml = %q, want %q\n%s", got, tc.want, f.out.String())
			}
			f.has(t, tc.has...)
			f.lacks(t, tc.lacks...)
			if !slices.Equal(f.e2bChecked, tc.checked) || !slices.Equal(f.e2bSaved, tc.saved) {
				t.Errorf("checked %q, saved %q; want %q, %q", f.e2bChecked, f.e2bSaved, tc.checked, tc.saved)
			}
		})
	}
}

// E2B is recommended when its key is here and neither Modal's sign-in
// nor a Daytona key is.
func TestE2BRecommended(t *testing.T) {
	for _, tc := range []struct {
		name         string
		modal        bool
		daytona, e2b string
		answer, rows string
	}{
		{"an E2B key", false, "", E2BKeyEnv, "E2B", "4 E2B      recommended  Enter"},
		{"Daytona's key first", false, "~/.lattice/daytona/key", "~/.lattice/e2b/key", "Daytona", "4 E2B      key found\n"},
		{"Modal first", true, "", "~/.lattice/e2b/key", "Modal", "4 E2B      key found\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, Enter)
			f.env.ModalCreds = func() bool { return tc.modal }
			f.daytonaSrc, f.e2bSrc = tc.daytona, tc.e2b
			if tc.answer == "E2B" {
				f.keys = append(f.keys, Enter) // the plan; the run then ends on no more input
			}
			_, _ = Run(t.Context(), f.env, "campaigns")
			f.has(t, "o  Run campaigns in the cloud?\n|  "+tc.answer, tc.rows)
		})
	}
}

// The checklist names an E2B pool with its plan and the E2B key's source.
func TestDetectCampaignsE2B(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		want      []string
	}{
		{"key found", "~/.lattice/e2b/key", []string{"pools: main (E2B Hobby)", "E2B key: ~/.lattice/e2b/key"}},
		{"no key", "", []string{"E2B key: not found", "-> lattice setup campaigns"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.cur.Pools = []Pool{{Name: "main", Provider: "e2b", E2BPlan: "hobby"}}
			f.e2bSrc = tc.key
			PrintItems(&f.out, f.env.Style, detectCampaigns(f.env), 120)
			f.has(t, tc.want...)
			f.lacks(t, "Modal credentials", "Daytona key")
		})
	}
}

// The plans setup offers are e2bx's, the limits a pool is fitted to.
func TestE2BPlansAreE2bx(t *testing.T) {
	if len(e2bPlans) != len(e2bx.Plans) {
		t.Fatalf("setup offers %d plans, e2bx knows %d", len(e2bPlans), len(e2bx.Plans))
	}
	for v, p := range e2bx.Plans {
		if got := e2bPlanOf(v); got.value != v || got.max != p.Concurrent || got.label != p.Name {
			t.Errorf("plan %s: setup %+v, e2bx %+v", v, got, p)
		}
	}
	if h := e2bPlanOf(pool.E2BPro).hint; h != "100 sandboxes, 24 hours each" {
		t.Errorf("Pro hint %q", h)
	}
}
