package daytonax

// A sandbox's toolbox: where it answers, and the token it takes.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
)

// toolbox is a sandbox's toolbox: where it answers and the token it takes.
type toolbox struct {
	base    string
	token   string
	expires time.Time // zero: not known
	// noMint is a toolbox that mints no tokens (405, 501): the key is sent
	// without asking again, as Daytona's SDK does.
	noMint bool
}

// usable is whether t's token can be sent now.
func (t *toolbox) usable() bool {
	return t.token != "" && (t.expires.IsZero() || time.Until(t.expires) > 30*time.Second)
}

// toolboxBase is a sandbox's toolbox address: the proxy URL with the id
// put in for its placeholder, else the id appended.
func toolboxBase(proxy, id string) string {
	for _, ph := range []string{"{sandbox_id}", "{sandboxId}"} {
		if strings.Contains(proxy, ph) {
			return strings.TrimRight(strings.ReplaceAll(proxy, ph, id), "/")
		}
	}
	return strings.TrimRight(proxy, "/") + "/" + id
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s) // an unreadable expiry is not known: the token is used until a 401
	return t
}

// remember keeps what a create answered: the toolbox and its token.
func (c *Client) remember(sb sandbox) {
	if sb.ID == "" || sb.ToolboxProxyURL == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.boxes[sb.ID] = &toolbox{base: toolboxBase(sb.ToolboxProxyURL, sb.ID), token: sb.AccessToken, expires: parseTime(sb.TokenExpires)}
}

// rememberBase keeps a listed sandbox's toolbox address, so its first
// exec does not read the sandbox again to find it; a token is minted then.
func (c *Client) rememberBase(sb sandbox) {
	if sb.ID == "" || sb.ToolboxProxyURL == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.boxes[sb.ID]; !ok {
		c.boxes[sb.ID] = &toolbox{base: toolboxBase(sb.ToolboxProxyURL, sb.ID)}
	}
}

func (c *Client) forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.boxes, id)
}

// toolbox is sandbox id's toolbox with a token that can be sent: the one
// kept, else a new token (and the address, when not known). fresh means
// the kept token was refused. As Daytona's SDK does (auth_sandbox.go), a
// toolbox that cannot mint tokens (404, 405, 501) is sent the project key,
// which is never kept as its token (after a 405 or 501 no mint is asked
// again); any other failure to mint is an error, unless the kept token has
// not expired yet, which is then used.
func (c *Client) toolbox(ctx context.Context, id string, fresh bool) (toolbox, error) {
	c.mu.Lock()
	t, ok := c.boxes[id]
	if ok && !fresh && t.usable() {
		defer c.mu.Unlock()
		return *t, nil
	}
	var kept toolbox
	if ok {
		kept = *t
	}
	c.mu.Unlock()
	if kept.noMint {
		return toolbox{base: kept.base, token: c.key}, nil
	}
	base := kept.base
	if base == "" {
		sb, err := c.getSandbox(ctx, id, "")
		if err != nil {
			return toolbox{}, fmt.Errorf("sandbox %s: %w", id, err)
		}
		if sb.ToolboxProxyURL == "" {
			return toolbox{}, fmt.Errorf("sandbox %s has no toolbox address (it is %s)", id, sb.Status)
		}
		base = toolboxBase(sb.ToolboxProxyURL, id)
	}
	var tok struct {
		Token   string `json:"access_token"`
		Expires string `json:"expires_at"`
	}
	err := c.call(ctx, request{method: http.MethodPost, url: "/sandboxes/" + url.PathEscape(id) + "/access-token", body: map[string]any{}, out: &tok})
	switch statusOf(err) {
	case 0:
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		c.mu.Lock()
		c.boxes[id] = &toolbox{base: base, noMint: true}
		c.mu.Unlock()
		fallthrough
	case http.StatusNotFound:
		logx.For("daytona").Warn("no toolbox token; using the key", "sandbox", id, "err", err)
		return toolbox{base: base, token: c.key}, nil
	}
	if err != nil {
		if !fresh && kept.token != "" && (kept.expires.IsZero() || time.Now().Before(kept.expires)) {
			logx.For("daytona").Warn("a new toolbox token failed; using the one kept until it expires", "sandbox", id, "err", err)
			return kept, nil
		}
		return toolbox{}, fmt.Errorf("sandbox %s: a toolbox token: %w", id, err)
	}
	nt := &toolbox{base: base, token: tok.Token, expires: parseTime(tok.Expires)}
	c.mu.Lock()
	c.boxes[id] = nt
	c.mu.Unlock()
	return *nt, nil
}

// tb sends r to sandbox id's toolbox (r.url is the path there).
func (c *Client) tb(ctx context.Context, id string, r request) error {
	path := r.url
	return c.withToolbox(ctx, id, func(t toolbox) error {
		r.url, r.token = t.base+path, t.token
		return c.call(ctx, r)
	})
}

// withToolbox runs do with sandbox id's toolbox. A 401 means the token
// ended: a new one is fetched and do runs once more.
func (c *Client) withToolbox(ctx context.Context, id string, do func(toolbox) error) error {
	for fresh := false; ; fresh = true {
		t, err := c.toolbox(ctx, id, fresh)
		if err != nil {
			return err
		}
		err = do(t)
		if fresh || statusOf(err) != http.StatusUnauthorized {
			return err
		}
	}
}
