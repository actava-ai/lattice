package e2bx

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A read is tried again on a 503, after its Retry-After; Should-Retry:
// false stops that; a create without the right to retry is sent once.
func TestRetry(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		header    map[string]string
		r         request
		wantCalls int32
		ok        bool
	}{
		{"a read after 503", 503, nil, request{method: http.MethodGet, path: "/x", retry: true}, 2, true},
		{"a read after 429", 429, map[string]string{"Retry-After": "0"}, request{method: http.MethodGet, path: "/x", retry: true}, 2, true},
		{"should-retry false", 500, map[string]string{"Should-Retry": "false"}, request{method: http.MethodGet, path: "/x", retry: true}, 1, false},
		{"should-retry true on a 400", 400, map[string]string{"Should-Retry": "true"}, request{method: http.MethodPost, path: "/x", retry: true}, 2, true},
		{"not retryable", 503, nil, request{method: http.MethodPost, path: "/x"}, 1, false},
		{"a 404", 404, nil, request{method: http.MethodGet, path: "/x", retry: true}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var n atomic.Int32
			_, c := newFake(t, map[string]http.HandlerFunc{
				"/x": func(w http.ResponseWriter, _ *http.Request) {
					if n.Add(1) == 1 {
						for k, v := range tc.header {
							w.Header().Set(k, v)
						}
						reply(w, tc.status, map[string]any{"code": tc.status, "message": "busy", "error_code": "sandbox_create_failed"})
						return
					}
					reply(w, 200, map[string]any{})
				},
			})
			err := c.call(t.Context(), tc.r)
			if (err == nil) != tc.ok || n.Load() != tc.wantCalls {
				t.Fatalf("err %v after %d calls; want ok=%v after %d", err, n.Load(), tc.ok, tc.wantCalls)
			}
			if err != nil && !strings.Contains(err.Error(), "sandbox_create_failed: busy") {
				t.Errorf("err %q", err)
			}
		})
	}
}

// Retry-After is honoured, at most 30 s.
func TestRetryWait(t *testing.T) {
	c := &Client{first: time.Second}
	for _, tc := range []struct {
		after int
		want  time.Duration
	}{{5, 5 * time.Second}, {300, maxRetryAfter}, {0, 2 * time.Second}} {
		if got := c.retryWait(1, &APIError{Status: 429, RetryAfter: tc.after}); got != tc.want {
			t.Errorf("Retry-After %d: wait %s, want %s", tc.after, got, tc.want)
		}
	}
}
