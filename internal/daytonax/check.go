package daytonax

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// Scopes are what lattice does with a key: sandboxes, the shared volume,
// pool images (delete:images to rebuild one whose build failed) and the
// organization's limits. ScopeSecrets is added when a pool names Daytona
// secrets.
var Scopes = []string{
	"read:sandboxes", "write:sandboxes", "delete:sandboxes",
	"read:volumes", "write:volumes",
	"read:images", "write:images", "delete:images",
	"read:limits",
}

// ScopeSecrets is the scope a pool that names secrets needs too.
const ScopeSecrets = "read:secrets"

// MissingScopes is a key without some of the scopes lattice uses.
type MissingScopes []string

func (m MissingScopes) Error() string {
	return "this Daytona key lacks " + strings.Join(m, ", ") + ": make a key with them at app.daytona.com/dashboard/keys"
}

// Account is what a key may do and the organization's limits. A limit of
// 0 is none.
type Account struct {
	OrgID, OrgName, ProjectName string
	Permissions                 []string
	Concurrent                  int     // sandboxes at once
	MaxCores                    float64 // per sandbox, in cores (as a pool's cpu counts)
	MaxMemoryMiB                int     // per sandbox
	MaxTimeout                  time.Duration
}

type keyInfo struct {
	Permissions []string `json:"project_permissions"`
	Context     struct {
		OrgID       string `json:"org_id"`
		OrgName     string `json:"org_name"`
		ProjectName string `json:"project_name"`
	} `json:"context"`
}

// limits is GET /orgs/{org}/limits; a null limit is none.
type limits struct {
	Sandboxes struct {
		Concurrent struct {
			Limit *int `json:"limit"`
		} `json:"concurrent"`
	} `json:"sandboxes"`
	Resources struct {
		MaxCores     *float64 `json:"max_cores"`
		MaxMemoryMiB *int     `json:"max_memory_mib"`
	} `json:"sandbox_resources"`
	Timeout struct {
		MaxSeconds *int `json:"max_seconds"`
	} `json:"sandbox_timeout"`
}

// Check reads the key's scopes and its organization's limits. It refuses
// a key that is not a v2 key (ErrUnauthorized) or that lacks Scopes or
// extra (MissingScopes).
func Check(ctx context.Context, key string, extra ...string) (Account, error) {
	return NewClient(key).check(ctx, extra...)
}

func (c *Client) check(ctx context.Context, extra ...string) (Account, error) {
	var k keyInfo
	if err := c.call(ctx, request{method: http.MethodGet, url: "/api-keys/current", out: &k, retry: true}); err != nil {
		return Account{}, fmt.Errorf("check the Daytona key: %w", err)
	}
	a := Account{OrgID: k.Context.OrgID, OrgName: k.Context.OrgName, ProjectName: k.Context.ProjectName, Permissions: k.Permissions}
	if missing := missingScopes(k.Permissions, append(slices.Clone(Scopes), extra...)); len(missing) > 0 {
		return a, missing
	}
	if a.OrgID == "" {
		return a, fmt.Errorf("check the Daytona key: the answer names no organization")
	}
	// The organization's limits, not the project's: GET
	// /projects/{id}/limits takes a signed-in user's token only, never a
	// project key.
	var l limits
	if err := c.call(ctx, request{method: http.MethodGet, url: "/orgs/" + url.PathEscape(a.OrgID) + "/limits", out: &l, retry: true}); err != nil {
		return a, fmt.Errorf("read the Daytona organization's limits: %w", err)
	}
	if v := l.Sandboxes.Concurrent.Limit; v != nil {
		a.Concurrent = *v
	}
	if v := l.Resources.MaxCores; v != nil {
		a.MaxCores = *v
	}
	if v := l.Resources.MaxMemoryMiB; v != nil {
		a.MaxMemoryMiB = *v
	}
	if v := l.Timeout.MaxSeconds; v != nil {
		a.MaxTimeout = time.Duration(*v) * time.Second
	}
	return a, nil
}

// missingScopes is what want has that have lacks, whatever form have's
// entries are in. A v2 key always lists its permissions, so a list that is
// empty, or names a scope in another form, lacks it.
func missingScopes(have, want []string) MissingScopes {
	var out MissingScopes
	for _, w := range want {
		if !slices.Contains(have, w) {
			out = append(out, w)
		}
	}
	return out
}

// Fit lowers cfg to what the account allows: max (sandboxes at once, the
// hub one of them, as on every provider) to the concurrent limit, sandbox
// sizes and the timeout to the organization's maxima. Each change is a
// note saying what was lowered. An organization that runs fewer than 2
// sandboxes at once (the hub and one pod) is refused.
func Fit(cfg pool.Config, a Account) (pool.Config, []string, error) {
	if a.Concurrent > 0 && a.Concurrent < 2 {
		return cfg, nil, fmt.Errorf("the Daytona organization runs %d sandbox at once, and a pool needs at least 2 (its hub and one pod): raise the organization's limit at app.daytona.com", a.Concurrent)
	}
	var notes []string
	if a.Concurrent > 0 && cfg.Max > a.Concurrent {
		was := cfg.Max
		cfg.Max = a.Concurrent
		notes = append(notes, fmt.Sprintf("max lowered from %d to %d: the Daytona organization runs %d sandboxes at once, the hub one of them", was, cfg.Max, a.Concurrent))
	}
	if a.MaxCores > 0 {
		for _, k := range []struct {
			key string
			v   *float64
		}{{"cpu", &cfg.CPU}, {"worker_cpu", &cfg.WorkerCPU}} {
			if *k.v > a.MaxCores {
				was := *k.v
				*k.v = a.MaxCores
				notes = append(notes, fmt.Sprintf("%s lowered from %g to %g: a Daytona sandbox has at most %g cores", k.key, was, *k.v, a.MaxCores))
			}
		}
	}
	if a.MaxMemoryMiB > 0 {
		for _, k := range []struct {
			key string
			v   *int
		}{{"memory", &cfg.Memory}, {"worker_memory", &cfg.WorkerMemory}} {
			if *k.v > a.MaxMemoryMiB {
				was := *k.v
				*k.v = a.MaxMemoryMiB
				notes = append(notes, fmt.Sprintf("%s lowered from %d to %d MiB: the Daytona organization's most per sandbox", k.key, was, *k.v))
			}
		}
	}
	if a.MaxTimeout > 0 && cfg.Timeout > a.MaxTimeout {
		was := cfg.Timeout
		cfg.Timeout = a.MaxTimeout
		notes = append(notes, fmt.Sprintf("timeout lowered from %s to %s: the Daytona organization's longest sandbox", was, cfg.Timeout))
	}
	return cfg, notes, nil
}
