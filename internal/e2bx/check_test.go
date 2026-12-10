package e2bx

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// Fit lowers what a plan does not allow and says so.
func TestFit(t *testing.T) {
	for _, tc := range []struct {
		name      string
		plan      string
		change    func(*pool.Config)
		max       int
		timeout   time.Duration
		workerMem int
		notes     []string
	}{
		{"hobby", pool.E2BHobby, nil, 10, time.Hour, 8192, []string{"max lowered from 100 to 10", "timeout lowered from 12h0m0s to 1h0m0s", "worker_memory lowered from 16384 to 8192"}},
		{"pro", pool.E2BPro, nil, 100, 12 * time.Hour, 8192, []string{"worker_memory lowered"}},
		{"pro within", pool.E2BPro, func(c *pool.Config) { c.WorkerMemory, c.Max, c.CPU = 4096, 20, 16 }, 20, 12 * time.Hour, 4096, []string{"cpu lowered from 16 to 8"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := pool.Defaults("p")
			cfg.Provider, cfg.E2BPlan = pool.ProviderE2B, tc.plan
			if tc.change != nil {
				tc.change(&cfg)
			}
			got, notes, err := Fit(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got.Max != tc.max || got.Timeout != tc.timeout || got.WorkerMemory != tc.workerMem {
				t.Errorf("fitted max %d timeout %s worker memory %d", got.Max, got.Timeout, got.WorkerMemory)
			}
			all := strings.Join(notes, "\n")
			if len(notes) != len(tc.notes) {
				t.Errorf("notes %q", notes)
			}
			if miss := hasAll(all, tc.notes...); miss != "" {
				t.Errorf("notes %q lack %q", all, miss)
			}
		})
	}
	if _, _, err := Fit(pool.Defaults("p")); err == nil || !strings.Contains(err.Error(), "hobby") {
		t.Errorf("no plan: %v", err)
	}
}

// The key check is one list; a 401 says the key is not valid and where
// keys are, and never shows the key.
func TestCheck(t *testing.T) {
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /v2/sandboxes": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-API-Key") != "good" {
				reply(w, 401, map[string]any{"code": 401, "message": "Invalid API key"})
				return
			}
			reply(w, 200, []any{})
		},
	})
	_ = c
	if err := Check(t.Context(), "good"); err != nil {
		t.Fatal(err)
	}
	if q := f.at("GET /v2/sandboxes")[0].Query; q != "limit=1" {
		t.Errorf("query %q", q)
	}
	err := Check(t.Context(), "e2b_bad_key")
	if !errors.Is(err, ErrUnauthorized) || !strings.Contains(err.Error(), "console.e2b.dev/?tab=keys") || strings.Contains(err.Error(), "e2b_bad_key") {
		t.Fatalf("err %v", err)
	}
}
