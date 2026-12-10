package daytonax

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

func keyRoute(perms []string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"id": "k1", "project_permissions": perms,
			"context": map[string]string{"org_id": "org1", "org_name": "Lab", "project_name": "proj"}})
	}
}

const limitsJSON = `{"sandboxes":{"concurrent":{"limit":10,"usage":2}},"sandbox_resources":{"max_cores":4,"max_memory_mib":8192},"sandbox_timeout":{"max_seconds":3600}}`

func limitsRoute(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		perms  []string
		limits string
		extra  []string
		want   Account
		check  func(t *testing.T, err error)
	}{
		{"limits read", Scopes, limitsJSON, nil,
			Account{OrgID: "org1", OrgName: "Lab", ProjectName: "proj", Concurrent: 10, MaxCores: 4, MaxMemoryMiB: 8192, MaxTimeout: time.Hour}, nil},
		{"null limits are none", Scopes, `{"sandboxes":{"concurrent":{"limit":null}},"sandbox_resources":{},"sandbox_timeout":{"max_seconds":null}}`, nil,
			Account{OrgID: "org1", OrgName: "Lab", ProjectName: "proj"}, nil},
		{"missing scopes listed", []string{"read:sandboxes", "read:volumes"}, limitsJSON, nil, Account{}, func(t *testing.T, err error) {
			t.Helper()
			var m MissingScopes
			if !errors.As(err, &m) || !slices.Contains(m, "delete:sandboxes") || !slices.Contains(m, "read:limits") || !slices.Contains(m, "delete:images") || slices.Contains(m, "read:volumes") {
				t.Errorf("err %v, want the missing scopes", err)
			}
		}},
		{"secrets asked for", Scopes, limitsJSON, []string{ScopeSecrets}, Account{}, func(t *testing.T, err error) {
			t.Helper()
			var m MissingScopes
			if !errors.As(err, &m) || len(m) != 1 || m[0] != ScopeSecrets {
				t.Errorf("err %v, want read:secrets missing", err)
			}
		}},
		{"no permissions listed: refused with every scope", nil, limitsJSON, []string{ScopeSecrets}, Account{}, wantMissing(append(slices.Clone(Scopes), ScopeSecrets))},
		{"empty list: refused with every scope", []string{}, limitsJSON, nil, Account{}, wantMissing(Scopes)},
		{"another form: refused with every scope", []string{"admin"}, limitsJSON, nil, Account{}, wantMissing(Scopes)},
		{"another form beside some scopes: refused with the rest", append([]string{"SANDBOXES_ALL"}, Scopes[3:]...), limitsJSON, nil, Account{}, wantMissing(Scopes[:3])},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, c := newFake(t, map[string]http.HandlerFunc{
				"GET /api-keys/current": keyRoute(tc.perms), "GET /orgs/org1/limits": limitsRoute(tc.limits)})
			a, err := c.check(t.Context(), tc.extra...)
			if tc.check != nil {
				tc.check(t, err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.want.Permissions == nil {
				tc.want.Permissions = tc.perms
			}
			if !slices.Equal(a.Permissions, tc.want.Permissions) {
				t.Errorf("permissions %v, want %v", a.Permissions, tc.want.Permissions)
			}
			a.Permissions, tc.want.Permissions = nil, nil
			if a.OrgID != tc.want.OrgID || a.OrgName != tc.want.OrgName || a.ProjectName != tc.want.ProjectName ||
				a.Concurrent != tc.want.Concurrent || a.MaxCores != tc.want.MaxCores || a.MaxMemoryMiB != tc.want.MaxMemoryMiB || a.MaxTimeout != tc.want.MaxTimeout {
				t.Errorf("account %+v, want %+v", a, tc.want)
			}
		})
	}
}

// wantMissing checks that err is MissingScopes naming exactly want, with
// the message that says where to make a key.
func wantMissing(want []string) func(t *testing.T, err error) {
	return func(t *testing.T, err error) {
		t.Helper()
		var m MissingScopes
		if !errors.As(err, &m) || !slices.Equal(m, want) || !strings.Contains(err.Error(), "app.daytona.com/dashboard/keys") {
			t.Errorf("err %v, want MissingScopes %v", err, want)
		}
	}
}

// A 401 is a key that is not v2's; the error says so and never holds the key.
func TestCheckUnauthorized(t *testing.T) {
	_, c := newFake(t, map[string]http.HandlerFunc{"GET /api-keys/current": func(w http.ResponseWriter, _ *http.Request) {
		apiErr(w, 401, "UNAUTHORIZED", "bad key")
	}})
	_, err := c.check(t.Context())
	if !errors.Is(err, ErrUnauthorized) || !strings.Contains(err.Error(), "not a Daytona v2 key") || strings.Contains(err.Error(), "dtn_secret") {
		t.Errorf("err %v, want ErrUnauthorized without the key", err)
	}
}

// Reads are tried again on a 429 or a 5xx, never on a quota; an error
// carries Daytona's code, message and trace id; a cancelled context stops
// the retries.
func TestRetry(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fail  func(w http.ResponseWriter)
		fails int32 // answers before a 200
		calls int32
		ok    bool
		has   string
	}{
		{"429 then 200", func(w http.ResponseWriter) { apiErr(w, 429, "RATE_LIMITED", "slow down") }, 1, 2, true, ""},
		{"503 twice then 200", func(w http.ResponseWriter) { apiErr(w, 503, "PLACEMENT_UNAVAILABLE", "") }, 2, 3, true, ""},
		{"quota not retried", func(w http.ResponseWriter) { apiErr(w, 429, "LIMIT_EXCEEDED", "quota") }, 9, 1, false, "LIMIT_EXCEEDED: quota (trace tr-1)"},
		{"501 not retried", func(w http.ResponseWriter) { apiErr(w, 501, "NOPE", "") }, 9, 1, false, "501"},
		{"gives up after four retries", func(w http.ResponseWriter) { apiErr(w, 500, "BOOM", "") }, 99, 5, false, "BOOM"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var n atomic.Int32
			_, c := newFake(t, map[string]http.HandlerFunc{"GET /api-keys/current": func(w http.ResponseWriter, r *http.Request) {
				if n.Add(1) <= tc.fails {
					tc.fail(w)
					return
				}
				keyRoute(Scopes)(w, r)
			}, "GET /orgs/org1/limits": limitsRoute(limitsJSON)})
			_, err := c.check(t.Context())
			if (err == nil) != tc.ok || n.Load() != tc.calls {
				t.Fatalf("err %v after %d calls; want ok %v after %d", err, n.Load(), tc.ok, tc.calls)
			}
			if tc.has != "" && !strings.Contains(err.Error(), tc.has) {
				t.Errorf("err %q lacks %q", err, tc.has)
			}
		})
	}
}

func TestRetryStopsOnCancel(t *testing.T) {
	_, c := newFake(t, map[string]http.HandlerFunc{"GET /api-keys/current": func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		apiErr(w, 429, "RATE_LIMITED", "")
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	_, err := c.check(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(t0) > 5*time.Second {
		t.Errorf("err %v after %s, want the deadline at once", err, time.Since(t0))
	}
}

func TestFit(t *testing.T) {
	cfg := pool.Defaults("p") // cpu 1, memory 2048, worker 2/16384, timeout 12h, max 100
	cfg.CPU = 16
	a := Account{Concurrent: 10, MaxCores: 4, MaxMemoryMiB: 8192, MaxTimeout: time.Hour}
	got, notes, err := Fit(cfg, a)
	if err != nil {
		t.Fatal(err)
	}
	if got.Max != 10 || got.CPU != 4 || got.WorkerCPU != 2 || got.Memory != 2048 || got.WorkerMemory != 8192 || got.Timeout != time.Hour {
		t.Errorf("fitted %+v", got)
	}
	if len(notes) != 4 || !strings.Contains(notes[0], "max lowered from 100 to 10") || !strings.Contains(notes[1], "cpu lowered from 16 to 4") {
		t.Errorf("notes %q, want max, cpu, worker_memory and timeout", notes)
	}
	if _, notes, err := Fit(cfg, Account{}); len(notes) != 0 || err != nil {
		t.Errorf("no limits: notes %q, err %v", notes, err)
	}
	// The hub and one pod need two sandboxes at once; max counts the hub.
	if _, _, err := Fit(cfg, Account{Concurrent: 1}); err == nil || !strings.Contains(err.Error(), "at least 2") {
		t.Errorf("concurrent 1: err %v, want a refusal", err)
	}
	if got, _, err := Fit(cfg, Account{Concurrent: 2}); err != nil || got.Max != 2 {
		t.Errorf("concurrent 2: max %d err %v, want 2", got.Max, err)
	}
}
