package daytonax

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// The toolbox token, as Daytona's SDK gets it: a toolbox that cannot mint
// (404, 405, 501) is sent the key, never kept; another failure is an
// error, unless the kept token has not expired yet.
func TestToolboxTokenFallback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mint    int           // the mint's answer
		kept    time.Duration // a kept token's time left; 0: none kept
		auth    string        // the bearer the toolbox must see
		errHas  string
		mintsAt int // mints after two execs; the key is never kept as a token
	}{
		{"404: the key, a mint asked each time", 404, 0, "Bearer dtn_secret", "", 6}, // start, logs, purge: twice
		{"405: the key, no mint asked again", 405, 0, "Bearer dtn_secret", "", 1},
		{"501: the key, no mint asked again", 501, 0, "Bearer dtn_secret", "", 1},
		{"403: an error", 403, 0, "", "403", 1},
		{"500 with a token still valid: kept", 500, 10 * time.Second, "Bearer old", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *fake
			f, c := newFake(t, map[string]http.HandlerFunc{
				"GET /sandboxes/sb1": func(w http.ResponseWriter, _ *http.Request) {
					reply(w, 200, map[string]string{"id": "sb1", "status": "running", "toolbox_proxy_url": f.proxy()})
				},
				"POST /sandboxes/sb1/access-token": func(w http.ResponseWriter, _ *http.Request) {
					apiErr(w, tc.mint, "NOPE", "")
				},
				"POST /tb/sb1/processes": func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != tc.auth {
						apiErr(w, 401, "UNAUTHORIZED", "")
						return
					}
					reply(w, 201, exited0)
				},
				"GET /tb/sb1/processes/p1/logs": func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, page(true, "c1")) },
				"DELETE /tb/sb1/processes/p1":   func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) },
			})
			if tc.kept > 0 {
				c.remember(sandbox{ID: "sb1", ToolboxProxyURL: f.proxy(), AccessToken: "old", TokenExpires: time.Now().Add(tc.kept).Format(time.RFC3339)})
			}
			for range 2 {
				_, err := c.exec(t.Context(), "sb1", []string{"true"}, pool.ExecOpts{})
				if tc.errHas != "" {
					if err == nil || !strings.Contains(err.Error(), tc.errHas) {
						t.Fatalf("err %v, want %q", err, tc.errHas)
					}
					break
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			c.Close() // the purges run in the background
			if tc.errHas == "" && tc.mint != 500 {
				if n := len(f.at("POST /sandboxes/sb1/access-token")); n != tc.mintsAt {
					t.Errorf("%d mints, want %d", n, tc.mintsAt)
				}
			}
		})
	}
}
