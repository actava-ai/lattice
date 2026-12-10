package daytonax

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// A read that gets no answer (the connection dropped) is tried again.
func TestRetryNetworkError(t *testing.T) {
	var n atomic.Int32
	_, c := newFake(t, map[string]http.HandlerFunc{
		"GET /api-keys/current": func(w http.ResponseWriter, r *http.Request) {
			if n.Add(1) == 1 {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = conn.Close() // no answer at all
				}
				return
			}
			keyRoute(Scopes)(w, r)
		},
		"GET /orgs/org1/limits": limitsRoute(limitsJSON),
	})
	if _, err := c.check(t.Context()); err != nil || n.Load() != 2 {
		t.Fatalf("err %v after %d calls; want ok after 2", err, n.Load())
	}
}

// A network error is tried again only for a request that may be, and
// never once the context ended.
func TestRetryable(t *testing.T) {
	netErr := &netError{&net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	for _, tc := range []struct {
		name   string
		r      request
		err    error
		cancel bool
		want   bool
	}{
		{"a read's network error", request{retry: true}, netErr, false, true},
		{"a write's network error", request{}, netErr, false, false},
		{"a cancelled read", request{retry: true}, netErr, true, false},
		{"a delete mid-transition", request{retry: true, also: deleteRetryCodes}, &APIError{Status: 409, Code: "SANDBOX_TRANSITION_IN_PROGRESS"}, false, true},
		{"another conflict", request{retry: true, also: deleteRetryCodes}, &APIError{Status: 409, Code: "CONFLICT"}, false, false},
		{"a busy delete lock", request{retry: true, also: deleteRetryCodes}, &APIError{Status: 429, Code: "DELETE_LOCK_TIMEOUT"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if got := tc.r.retryable(ctx, tc.err); got != tc.want {
				t.Errorf("retryable = %v, want %v", got, tc.want)
			}
		})
	}
}

// Retry-After is waited, but never more than 30 s.
func TestRetryWaitCapped(t *testing.T) {
	c := NewClient("k")
	for _, tc := range []struct {
		after int
		want  time.Duration
	}{{5, 5 * time.Second}, {300, 30 * time.Second}, {0, firstWait}} {
		if got := c.retryWait(0, &APIError{Status: 429, RetryAfter: tc.after}); got != tc.want {
			t.Errorf("Retry-After %d: wait %s, want %s", tc.after, got, tc.want)
		}
	}
}

// A delete is waited out while the sandbox is between states, and a
// sandbox already gone is deleted.
func TestDeleteRetries(t *testing.T) {
	var n atomic.Int32
	f, c := newFake(t, map[string]http.HandlerFunc{"DELETE /sandboxes/{id}": func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.PathValue("id") == "gone":
			apiErr(w, 404, "NOT_FOUND", "")
		case n.Add(1) < 3:
			apiErr(w, 409, "SANDBOX_TRANSITION_IN_PROGRESS", "booting")
		default:
			reply(w, 202, map[string]string{"id": "op1"})
		}
	}})
	if err := c.deleteSandbox(t.Context(), "sb1"); err != nil || len(f.at("DELETE /sandboxes/sb1")) != 3 {
		t.Errorf("delete: %v after %d tries; want ok after 3", err, len(f.at("DELETE /sandboxes/sb1")))
	}
	if err := c.deleteSandbox(t.Context(), "gone"); err != nil {
		t.Errorf("a sandbox already gone: %v", err)
	}
}
