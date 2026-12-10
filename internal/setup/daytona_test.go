package setup

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// The campaigns step on Daytona: the provider question, the key (found,
// pasted, refused, skipped), sandboxes at once against the organization's
// limit, a kept or changed pool, and the review's provider line.
func TestDaytonaCampaigns(t *testing.T) {
	daytona := []rune{KeyDown, Enter} // Modal is recommended (signed in); Daytona is below it
	rest := []rune{Enter, Enter, Enter, Enter}
	newPool := "[pools.main]\nprovider = \"daytona\"\nprofile = \"claude\"\nmax = \"100\"\nlocal_agents = \"auto\"\n"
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
		{"a pasted key is checked, then kept", keys(daytona, rest), func(f *fake) {
			f.secrets = []string{"dtn_good"}
			f.limit = 200
			f.env.CheckDaytona = checkedBeforeSaved(f)
		}, newPool, []string{
			"o  Run campaigns in the cloud?\n|  Daytona",
			"*  Daytona API key\n|  hidden as you type\n|  Paste a key made at app.daytona.com/dashboard/keys\n|  with sandbox, volume, image and limits permissions.\n",
			"o  Daytona API key\n|  ********\n",
			"|  Checking the key with Daytona",
			"o  Daytona key saved\n|  ~/.lattice/daytona/key | 200 sandboxes at once on this organization",
			"o  Daytona -", "ok Daytona key  ~/.lattice/daytona/key | 200 sandboxes at once  |", "Daytona Starter", "ok sandbox binary  found",
			"|  [pools.main]", "|  + provider = \"daytona\"",
		}, nil, []string{"dtn_good"}, []string{"dtn_good"}},
		{"DAYTONA_API_KEY: no prompt", keys(daytona, rest), func(f *fake) {
			f.daytonaSrc = DaytonaKeyEnv
		}, newPool, []string{"ok Daytona key  DAYTONA_API_KEY"}, []string{"Daytona API key"}, []string{""}, nil},
		{"refused: says why, pastes again", keys(daytona, []rune{Enter}, rest), func(f *fake) {
			f.secrets = []string{"dtn_old", "dtn_new"}
			f.checkErrs = []error{ErrDaytonaRefused}
		}, newPool, []string{
			"x  Daytona refused the key.\n|  Make a new one at app.daytona.com/dashboard/keys:\n|  keys from before Daytona's current API do not work.",
			"|  Enter pastes again | s skips",
		}, nil, []string{"dtn_old", "dtn_new"}, []string{"dtn_new"}},
		{"short of scopes, skipped", keys(daytona, []rune{'s'}), func(f *fake) {
			f.secrets = []string{"dtn_x"}
			f.checkErrs = []error{DaytonaScopes{"read:limits"}}
		}, "", []string{
			"x  The key cannot create sandboxes.\n|  Make one with sandbox, volume, image and limits permissions; it lacks\n|  read:limits.",
			"! Daytona key  did not pass the check", "Campaigns left for later: lattice setup campaigns",
		}, nil, []string{"dtn_x"}, nil},
		{"an empty paste skips", daytona, func(f *fake) {
			f.secrets = []string{""}
		}, "", []string{"o  Daytona -", "! Daytona key  not found", "Campaigns left for later: lattice setup campaigns"}, nil, nil, nil},
		{"a failing DAYTONA_API_KEY is checked again, not pasted over", keys(daytona, []rune{Enter, 's'}), func(f *fake) {
			f.daytonaSrc = DaytonaKeyEnv
			f.checkErrs = []error{ErrDaytonaRefused, ErrDaytonaRefused}
		}, "", []string{
			"|  DAYTONA_API_KEY is set and is used over a pasted key: fix or unset it.",
			"|  Enter checks again | s skips",
		}, []string{"Daytona API key"}, []string{"", ""}, nil},
		{"Daytona not reached: the same key again", keys(daytona, []rune{Enter}, rest), func(f *fake) {
			f.secrets = []string{"dtn_k"}
			f.checkErrs = []error{errors.New("dial tcp: no route to host")}
		}, newPool, []string{
			"x  Could not reach Daytona: dial tcp: no route to host.\n|  Nothing was saved.",
			"|  Enter tries again | s skips",
		}, nil, []string{"dtn_k", "dtn_k"}, []string{"dtn_k"}},
		{"an organization of one sandbox is refused", keys(daytona, []rune{'s'}), func(f *fake) {
			f.secrets = []string{"dtn_k"}
			f.limit = 1
		}, "", []string{"x  Your Daytona organization runs 1 sandbox at once; a pool needs 2.\n|  One is its hub"}, nil, []string{"dtn_k"}, nil},
		{"a limit under 100 is the first choice", keys(daytona, rest), func(f *fake) {
			f.secrets = []string{"dtn_k"}
			f.limit = 50
		}, "[pools.main]\nprovider = \"daytona\"\nprofile = \"claude\"\nmax = \"50\"\nlocal_agents = \"auto\"\n",
			[]string{"Up to 50", "your organization's limit", "o  How many sandboxes at once?\n|  Up to 50"},
			[]string{"Daytona Starter", "less the hub"}, []string{"dtn_k"}, []string{"dtn_k"}},
		{"a limit of 100 is Daytona Starter", keys(daytona, rest), func(f *fake) {
			f.secrets = []string{"dtn_k"}
			f.limit = 100
		}, newPool, []string{"1 Up to 100       recommended  Daytona Starter"},
			[]string{"your organization's limit"}, []string{"dtn_k"}, []string{"dtn_k"}},
		{"a number over the limit is lowered", keys(daytona, []rune{Enter, KeyDown, Enter, Backspace, Backspace, Backspace, '2', '0', '0', Enter, Enter, Enter}), func(f *fake) {
			f.secrets = []string{"dtn_k"}
			f.limit = 60
		}, "[pools.main]\nprovider = \"daytona\"\nprofile = \"claude\"\nmax = \"60\"\nlocal_agents = \"auto\"\n",
			[]string{"1 Up to 60", "o  Sandboxes at once: 60\n|  lowered from 200: your organization runs 60 at once\n"},
			[]string{"Modal Team", "one is the hub"}, []string{"dtn_k"}, []string{"dtn_k"}},
		{"a kept pool names its provider", []rune{Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "main", Provider: "daytona", Max: 100, Local: "off"}}
		}, "", []string{"|  main | Daytona | up to 100 sandboxes", "|  Units run on Daytona only."}, nil, nil, nil},
		{"Change it moves a Modal pool to Daytona", []rune{KeyDown, Enter, KeyDown, Enter, Enter, Enter, Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "science", Max: 100, Local: "auto"}}
			f.secrets = []string{"dtn_k"}
		}, "[pools.science]\nprovider = \"daytona\"\n", []string{
			"o  Which provider?\n|  Daytona", "o  Daytona -", "|  ~ provider = \"daytona\"  was \"modal\"",
		}, []string{"carry over", "Daytona cannot run"}, []string{"dtn_k"}, []string{"dtn_k"}},
		{"a pool with GPUs stays on Modal", []rune{KeyDown, Enter, KeyDown, Enter, KeyUp, Enter, Enter, Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "science", Max: 100, Local: "auto", GPU: true}}
		}, "", []string{
			"|  x  This pool gives agents GPUs, which Daytona cannot run:\n|  keep Modal, or remove gpu and worker_gpu from the pool first.\n",
			"o  Which provider?\n|  Modal", "o  Modal -",
		}, []string{"o  Which provider?\n|  Daytona", "Daytona API key"}, nil, nil},
		{"region and secrets carried to Daytona are noted", []rune{KeyDown, Enter, KeyDown, Enter, Enter, Enter, Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "science", Max: 100, Local: "auto", Region: "us-east", Secrets: []string{"hf"}}}
			f.secrets = []string{"dtn_k"}
		}, "[pools.science]\nprovider = \"daytona\"\n", []string{
			"|  region and secrets carry over:", "|  on Daytona they name a Daytona region and project secrets.",
		}, nil, []string{"dtn_k"}, []string{"dtn_k"}},
		{"Change it moves a Daytona pool back to Modal", []rune{KeyDown, Enter, KeyUp, Enter, Enter, Enter, Enter}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "main", Provider: "daytona", Max: 50, Local: "auto"}}
		}, "[pools.main]\nprovider = \"modal\"\nmax = \"100\"\n", []string{
			"o  Which provider?\n|  Modal", "o  Modal -", "ok Modal credentials  found", "o  How many sandboxes at once?\n|  Up to 100",
		}, nil, nil, nil},
		// Review: Change something, Campaigns, Daytona instead of Modal.
		{"a provider changed from the review is checked again", keys([]rune{Enter}, rest[:3], []rune{KeyDown, Enter, Enter}, daytona, []rune{Enter, Enter}), func(f *fake) {
			f.secrets = []string{"dtn_k"}
		}, newPool, []string{"o  Run campaigns in the cloud?\n|  Modal", "o  Change which answer?\n|  Campaigns", "o  Run campaigns in the cloud?\n|  Daytona", "o  Daytona -"},
			nil, []string{"dtn_k"}, []string{"dtn_k"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.keys...)
			if tc.setup != nil {
				tc.setup(f)
			}
			f.run(t, "campaigns")
			if got := f.config(t); got != tc.want {
				t.Errorf("config.toml = %q, want %q\n%s", got, tc.want, f.out.String())
			}
			f.has(t, tc.has...)
			f.lacks(t, tc.lacks...)
			for _, k := range tc.saved {
				f.lacks(t, k) // a key typed is never on screen
			}
			if !slices.Equal(f.checked, tc.checked) || !slices.Equal(f.saved, tc.saved) {
				t.Errorf("checked %q, saved %q; want %q, %q", f.checked, f.saved, tc.checked, tc.saved)
			}
		})
	}
}

// checkedBeforeSaved is the fake's check, failing the test if the key
// was kept before Daytona took it.
func checkedBeforeSaved(f *fake) func(context.Context, string) (DaytonaAccount, error) {
	check := f.env.CheckDaytona
	return func(ctx context.Context, key string) (DaytonaAccount, error) {
		if len(f.saved) > 0 {
			f.saved = append(f.saved, "kept before its check")
		}
		return check(ctx, key)
	}
}

// The provider recommended is the one whose credentials are here.
func TestProviderRecommended(t *testing.T) {
	for _, tc := range []struct {
		name         string
		modal        bool
		daytona      string
		answer, tags string
	}{
		{"Modal signed in", true, "", "Modal", "2 Modal    recommended  Enter"},
		{"a Daytona key", false, "~/.lattice/daytona/key", "Daytona", "3 Daytona  recommended  Enter"},
		{"both: Modal", true, DaytonaKeyEnv, "Modal", "3 Daytona  key found\n"},
		{"neither", false, "", "Not now", "Not now  recommended"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, Enter)
			f.env.ModalCreds = func() bool { return tc.modal }
			f.daytonaSrc = tc.daytona
			f.run(t, "campaigns")
			f.has(t, "o  Run campaigns in the cloud?\n|  "+tc.answer, tc.tags,
				"A campaign runs many agents in cloud sandboxes, on your own Modal, Daytona\n|  or E2B account.")
		})
	}
}

// The checklist names each pool's provider and only the credentials the
// pools use, offline.
func TestDetectCampaignsProviders(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pools []Pool
		key   string
		want  []string
		lacks string
	}{
		{"no pool", nil, "", []string{"campaigns: no pool: campaigns need Modal, Daytona or E2B"}, "Modal credentials"},
		{"a Daytona pool, key found", []Pool{{Name: "main", Provider: "daytona"}}, "~/.lattice/daytona/key",
			[]string{"pools: main (Daytona)", "Daytona key: ~/.lattice/daytona/key"}, "Modal credentials"},
		{"a Daytona pool, no key", []Pool{{Name: "main", Provider: "daytona"}}, "",
			[]string{"Daytona key: not found", "-> lattice setup campaigns"}, "Modal credentials"},
		{"both", []Pool{{Name: "main"}, {Name: "d", Provider: "daytona"}}, DaytonaKeyEnv,
			[]string{"pools: main (Modal), d (Daytona)", "Modal credentials: found", "Daytona key: DAYTONA_API_KEY"}, "not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.cur.Pools = tc.pools
			f.daytonaSrc = tc.key
			f.env.DaytonaKey = func() (string, bool) { return tc.key, tc.key != "" }
			PrintItems(&f.out, f.env.Style, detectCampaigns(f.env), 120)
			f.has(t, tc.want...)
			f.lacks(t, tc.lacks)
		})
	}
}
