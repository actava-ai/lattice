package daytonax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
)

// startTimeout bounds the wait for a new sandbox to run.
const startTimeout = 10 * time.Minute

// aliveStatuses are a sandbox's states from its create until it stops:
// what a search for the pool's running sandboxes asks for.
var aliveStatuses = []string{"queued", "pending", "assigned", "booting", "running"}

// deadStatuses are the states a sandbox never runs again from.
var deadStatuses = []string{"stopping", "stopped", "deleting", "deleted", "failed", "lost"}

// sandbox is Daytona's sandbox record, and a create's answer.
type sandbox struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Status          string            `json:"status"`
	Labels          map[string]string `json:"labels"`
	ToolboxProxyURL string            `json:"toolbox_proxy_url"`
	AccessToken     string            `json:"access_token"`
	TokenExpires    string            `json:"access_token_expires_at"`
	Error           json.RawMessage   `json:"error"`
}

// errText is the sandbox's error, as text.
func (s sandbox) errText() string {
	var str string
	if json.Unmarshal(s.Error, &str) == nil {
		return str
	}
	if t := strings.TrimSpace(string(s.Error)); t != "null" {
		return t
	}
	return ""
}

type volumeMount struct {
	Volume    string `json:"volume"`
	MountPath string `json:"mount_path"`
}

type lifecycle struct {
	TimeoutSeconds int    `json:"timeout_seconds"`
	OnTimeout      string `json:"on_timeout"`
}

// createBody is POST /sandboxes. cpu is in cores, as a pool's cpu counts
// them on Modal too.
type createBody struct {
	Image          string            `json:"image"`
	CPU            float64           `json:"cpu"`
	MemoryMiB      int               `json:"memory_mib"`
	Env            map[string]string `json:"env,omitempty"`
	Labels         map[string]string `json:"labels"`
	Volumes        []volumeMount     `json:"volumes"`
	Secrets        []any             `json:"secrets,omitempty"`
	Lifecycle      lifecycle         `json:"lifecycle_policy"`
	RegionID       string            `json:"region_id,omitempty"`
	WaitSeconds    int               `json:"wait_seconds"`
	IdempotencyKey string            `json:"idempotency_key"`
}

// secretRefs is how a create names project secrets: a name that is not a
// variable name (it has a hyphen) also says which variable it becomes.
func secretRefs(names []string) []any {
	var out []any
	for _, n := range names {
		if !strings.Contains(n, "-") {
			out = append(out, n)
			continue
		}
		out = append(out, map[string]string{"name": n, "env": strings.ToUpper(strings.ReplaceAll(n, "-", "_"))})
	}
	return out
}

// createSandbox asks for a sandbox and returns at once (wait_seconds 0);
// the create carries an idempotency key, so it may be tried again.
func (c *Client) createSandbox(ctx context.Context, b createBody) (sandbox, error) {
	var sb sandbox
	err := c.call(ctx, request{method: http.MethodPost, url: "/sandboxes", body: b, out: &sb, retry: true,
		header: map[string]string{"Idempotency-Key": b.IdempotencyKey}})
	if err != nil {
		return sb, err
	}
	c.remember(sb)
	return sb, nil
}

// getSandbox reads sandbox id; with wait, Daytona holds the answer up to
// a minute for it to reach that state.
func (c *Client) getSandbox(ctx context.Context, id, wait string) (sandbox, error) {
	u := "/sandboxes/" + url.PathEscape(id)
	if wait != "" {
		u += "?wait=" + url.QueryEscape(wait) + "&timeout_ms=60000"
	}
	var sb sandbox
	err := c.call(ctx, request{method: http.MethodGet, url: u, out: &sb, retry: true})
	return sb, err
}

// waitRunning waits until sandbox id runs; one that fails or stops first
// is an error with Daytona's reason.
func (c *Client) waitRunning(ctx context.Context, id string) (sandbox, error) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	for polled := false; ; polled = true {
		if polled {
			if err := sleep(ctx, c.poll); err != nil {
				return sandbox{}, fmt.Errorf("sandbox %s did not start: %w", id, err)
			}
		}
		sb, err := c.getSandbox(ctx, id, "running")
		if err != nil {
			return sb, fmt.Errorf("sandbox %s: %w", id, err)
		}
		switch {
		case sb.Status == "running":
			return sb, nil
		case slices.Contains(deadStatuses, sb.Status):
			why := sb.errText()
			if why == "" { // the reason can land after the state: read it once more
				if again, err := c.getSandbox(ctx, id, ""); err == nil {
					why = again.errText()
				}
			}
			if why == "" {
				why = "no reason given"
			}
			return sb, fmt.Errorf("sandbox %s is %s before it ran: %s", id, sb.Status, why)
		}
	}
}

// search lists the sandboxes with every one of labels in one of
// statuses, following next_cursor through every page.
func (c *Client) search(ctx context.Context, labels map[string]string, statuses []string) ([]sandbox, error) {
	lb, _ := json.Marshal(labels) // a map of strings always encodes
	var out []sandbox
	seen := map[string]bool{}
	cursor := ""
	for {
		q := url.Values{"labels": {string(lb)}, "status": {strings.Join(statuses, ",")}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Sandboxes  []sandbox  `json:"sandboxes"`
			NextCursor flexString `json:"next_cursor"`
		}
		if err := c.call(ctx, request{method: http.MethodGet, url: "/sandboxes/search?" + q.Encode(), out: &page, retry: true}); err != nil {
			return nil, fmt.Errorf("list sandboxes: %w", err)
		}
		for _, sb := range page.Sandboxes {
			c.rememberBase(sb)
		}
		out = append(out, page.Sandboxes...)
		next := string(page.NextCursor)
		if next == "" || seen[next] {
			return out, nil
		}
		seen[next], cursor = true, next
	}
}

// deleteRetryCodes are the answers a delete waits out besides the retry
// policy's: a sandbox between states (409) and a busy delete lock (429,
// which the policy already retries; named so it stays retried).
var deleteRetryCodes = []string{"SANDBOX_TRANSITION_IN_PROGRESS", "DELETE_LOCK_TIMEOUT"}

// deleteSandbox deletes sandbox id; one already gone (404) is not an
// error. A delete is idempotent, so it is retried as a read is.
func (c *Client) deleteSandbox(ctx context.Context, id string) error {
	err := c.call(ctx, request{method: http.MethodDelete, url: "/sandboxes/" + url.PathEscape(id), retry: true, also: deleteRetryCodes})
	c.forget(id)
	if err != nil && statusOf(err) != http.StatusNotFound {
		return fmt.Errorf("delete sandbox %s: %w", id, err)
	}
	return nil
}

// endHook mints a token that may only delete sandbox id, living ttl (at
// most maxTokenTTL): the URL a pod's end sends DELETE to, with the token
// as its bearer, and the token. A mint that fails (one Daytona does not
// support, 404, 405 or 501, as its SDK reads them; a refusal, 400 or 403;
// a transient error past its retries) gives no hook and is logged: the pod
// starts all the same, and its sandbox ends at its lifetime or when the
// laptop deletes it (pool down, prune), as before the hook. Only a
// cancelled context is an error.
func (c *Client) endHook(ctx context.Context, id string, ttl time.Duration) (endURL, token string, err error) {
	secs := max(int(min(ttl, maxTokenTTL).Seconds()), 1)
	var tok struct {
		Token string `json:"access_token"`
	}
	err = c.call(ctx, request{method: http.MethodPost, url: "/sandboxes/" + url.PathEscape(id) + "/access-token",
		body: map[string]any{"operations": []string{"sandbox:delete"}, "ttl_seconds": secs}, out: &tok, retry: true})
	switch {
	case ctx.Err() != nil:
		return "", "", fmt.Errorf("a token to end sandbox %s with: %w", id, ctx.Err())
	case err == nil && tok.Token == "":
		err = errors.New("the answer holds no token")
	}
	if err != nil {
		logx.For("daytona").Warn("no token to end a pod's sandbox with; it ends at its lifetime or when the pool is pruned", "sandbox", id, "err", err)
		return "", "", nil
	}
	return c.base + "/sandboxes/" + url.PathEscape(id), tok.Token, nil
}

// flexString is a JSON string, number or null, as a string: a cursor.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*f = flexString(s)
		return nil
	}
	if t := strings.TrimSpace(string(b)); t != "null" {
		*f = flexString(t)
	}
	return nil
}
