package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// `lattice pod end` deletes the sandbox through its end hook: DELETE to
// the URL with the token as bearer, tried again on a 5xx; a sandbox
// already gone is fine; with no hook (Modal) it sends nothing.
func TestPodEnd(t *testing.T) {
	podEndBackoff = time.Millisecond
	t.Cleanup(func() { podEndBackoff = time.Second })
	for _, tc := range []struct {
		name    string
		hook    bool
		answers []int
		calls   int32
		errHas  string
	}{
		{"deleted", true, []int{202}, 1, ""},
		{"a 503 tried again", true, []int{503, 202}, 2, ""},
		{"already gone", true, []int{404}, 1, ""},
		{"refused", true, []int{403}, 1, "403"},
		{"no hook: nothing sent", false, []int{202}, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := int(n.Add(1)) - 1
				if r.Method != http.MethodDelete || r.URL.Path != "/sandboxes/sb1" || r.Header.Get("Authorization") != "Bearer end-tok" {
					w.WriteHeader(400)
					return
				}
				w.WriteHeader(tc.answers[min(i, len(tc.answers)-1)])
			}))
			t.Cleanup(srv.Close)
			url, tok := "", ""
			if tc.hook {
				url, tok = srv.URL+"/sandboxes/sb1", "end-tok"
			}
			t.Setenv(pool.PodEndURLEnv, url)
			t.Setenv(pool.PodEndTokenEnv, tok)
			err := cmdPod([]string{"end"})
			if (err == nil) != (tc.errHas == "") || (err != nil && !strings.Contains(err.Error(), tc.errHas)) {
				t.Fatalf("pod end: %v, want %q", err, tc.errHas)
			}
			if err != nil && strings.Contains(err.Error(), "end-tok") {
				t.Errorf("the error shows the token: %v", err)
			}
			if n.Load() != tc.calls {
				t.Errorf("%d requests, want %d", n.Load(), tc.calls)
			}
		})
	}
}
