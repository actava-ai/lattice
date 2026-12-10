package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/daytonax"
	"github.com/actava-ai/lattice/internal/e2bx"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/prefs"
)

// checkPools is the pools line: shown once a pool is
// configured or a campaign exists. It checks, without a network call,
// that each provider in use has credentials (Modal's only when a pool runs
// on Modal), that a linux/amd64 lattice binary is there to put in the
// sandboxes, and that the user signed in a Claude account of their own for
// the cells.
func checkPools(env doctorEnv, pr *prefs.Prefs) (doctorCheck, bool) {
	ids, _ := campaign.List(env.home) // an unreadable campaigns dir shows as none
	names := pr.PoolNames()
	if len(names) == 0 && len(ids) == 0 {
		return doctorCheck{}, false
	}
	pools, inUse := poolProviders(pr, names)
	var missing, found []string
	if inUse[pool.ProviderModal] {
		if modalCreds(env) {
			found = append(found, "Modal credentials")
		} else {
			missing = append(missing, "Modal credentials (run `modal setup`, or set MODAL_TOKEN_ID and MODAL_TOKEN_SECRET)")
		}
	}
	if inUse[pool.ProviderDaytona] {
		if src := daytonaKeySource(env); src != "" {
			found = append(found, "the Daytona key ("+src+")")
		} else {
			missing = append(missing, "a Daytona key (set "+daytonax.KeyEnv+", or run `lattice setup campaigns`)")
		}
	}
	if inUse[pool.ProviderE2B] {
		if src := keySource(env, e2bx.KeyEnv, e2bx.KeyPath(env.home)); src != "" {
			found = append(found, "the E2B key ("+src+")")
		} else {
			missing = append(missing, "an E2B key (set "+e2bx.KeyEnv+", or run `lattice setup campaigns`)")
		}
	}
	if _, err := poolctl.LocalBinary(env.home); err != nil {
		missing = append(missing, "a linux/amd64 lattice binary: "+poolctl.BinaryHint)
	} else {
		found = append(found, "the sandbox binary")
	}
	if as, _ := accounts.Load(env.home); !slices.ContainsFunc(as, func(a accounts.Account) bool { return a.Provider() == accounts.Anthropic }) { // an unreadable registry shows as none
		missing = append(missing, "a Claude account of your own (`lattice accounts add <name>`): campaigns with Claude units do not start without one")
	} else {
		found = append(found, "your Claude account")
	}
	detail := fmt.Sprintf("%d pools configured (%s), %d campaigns", len(names), strings.Join(pools, ", "), len(ids))
	if len(missing) > 0 {
		return doctorCheck{Name: "pools", Level: levelWarn, Detail: detail + "; missing " + strings.Join(missing, " and ") + ". Campaigns cannot start until these are there", Fix: "lattice setup campaigns"}, true
	}
	return doctorCheck{Name: "pools", Level: levelOK, Detail: detail + "; " + strings.Join(found, ", ") + " found"}, true
}

// providerNames are the providers as the pools line names them.
var providerNames = map[string]string{pool.ProviderModal: "Modal", pool.ProviderDaytona: "Daytona", pool.ProviderE2B: "E2B"}

// poolProviders lists each pool with its provider ("main · Daytona") and
// the set of providers in use; with no pool configured, a campaign runs on
// the default pool, which is Modal's.
func poolProviders(pr *prefs.Prefs, names []string) ([]string, map[string]bool) {
	inUse := map[string]bool{}
	out := make([]string, 0, len(names))
	for _, n := range names {
		cfg, err := pr.Pool(n)
		if err != nil {
			out = append(out, n+" · unreadable")
			continue
		}
		inUse[cfg.Provider] = true
		name := providerNames[cfg.Provider]
		if p, ok := e2bx.Plans[cfg.E2BPlan]; ok && cfg.Provider == pool.ProviderE2B {
			name += " " + p.Name // the plan, which caps the pool
		}
		out = append(out, n+" · "+name)
	}
	if len(names) == 0 {
		inUse[pool.ProviderModal] = true
	}
	return out, inUse
}

// daytonaKeySource is where the Daytona key would come from, without
// reading it: daytonax.KeyEnv or the key file; "" when neither is there.
func daytonaKeySource(env doctorEnv) string {
	return keySource(env, daytonax.KeyEnv, daytonax.KeyPath(env.home))
}

// keySource is where a provider's key would come from, without reading
// it: the variable name when it is set, else the key file p (shown under
// ~ when it is there); "" when neither is.
func keySource(env doctorEnv, name, p string) string {
	if strings.TrimSpace(env.getenv(name)) != "" {
		return name
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Size() == 0 {
		return ""
	}
	if rel, ok := strings.CutPrefix(p, env.userHome+string(filepath.Separator)); ok && env.userHome != "" {
		return "~/" + filepath.ToSlash(rel)
	}
	return p
}

// modalCreds says, without a network call, whether Modal has credentials:
// MODAL_TOKEN_ID, or the ~/.modal.toml that `modal setup` writes.
func modalCreds(env doctorEnv) bool {
	if env.getenv("MODAL_TOKEN_ID") != "" {
		return true
	}
	_, err := os.Stat(filepath.Join(env.userHome, ".modal.toml"))
	return err == nil
}

// checkCodex is the codex line: shown only once an OpenAI
// account is signed in, since Codex is optional and only campaigns that
// ask for it run it. Their units on this machine need the codex CLI here.
func checkCodex(env doctorEnv) (doctorCheck, bool) {
	as, _ := accounts.Load(env.home)
	if !slices.ContainsFunc(as, func(a accounts.Account) bool { return a.Provider() == accounts.OpenAI }) {
		return doctorCheck{}, false
	}
	if env.look("codex") != nil {
		return doctorCheck{Name: "codex", Level: levelWarn, Detail: "OpenAI accounts are signed in but codex is not installed; Codex units on this machine need it, or set local = \"off\" on campaigns that use Codex",
			Fix: codexSpec.Hint}, true
	}
	return doctorCheck{Name: "codex", Level: levelOK, Detail: "found, for campaigns that ask for Codex"}, true
}
