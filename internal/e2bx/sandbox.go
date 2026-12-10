package e2bx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Metadata keys on every pool sandbox: the keys modalx tags with, so every
// provider's sandboxes read alike.
const (
	MetaPool = "lattice-pool"
	MetaRole = "lattice-role" // "hub", "pod" or "check"
	MetaBox  = "lattice-box"
)

// DefaultDomain is where a sandbox's traffic goes when its create names
// no domain.
const DefaultDomain = "e2b.app"

// createBody is POST /v2/sandboxes.
type createBody struct {
	TemplateID     string            `json:"templateID"`
	Timeout        int               `json:"timeout"` // seconds
	CPUCount       int               `json:"cpuCount,omitempty"`
	MemoryMB       int               `json:"memoryMB,omitempty"`
	Metadata       map[string]string `json:"metadata"`
	EnvVars        map[string]string `json:"envVars,omitempty"`
	AllowInternet  bool              `json:"allow_internet_access"`
	AutoPause      bool              `json:"autoPause"`
	idempotencyKey string
}

// created is a create's answer: the tokens come only here (the traffic
// token) or here and in a read of the sandbox (envd's).
type created struct {
	SandboxID          string  `json:"sandboxID"`
	EnvdAccessToken    string  `json:"envdAccessToken"`
	TrafficAccessToken *string `json:"trafficAccessToken"`
	Domain             *string `json:"domain"`
}

// listed is a sandbox as a list or a read gives it.
type listed struct {
	SandboxID       string            `json:"sandboxID"`
	State           string            `json:"state"`
	StartedAt       time.Time         `json:"startedAt"`
	EndAt           time.Time         `json:"endAt"`
	Metadata        map[string]string `json:"metadata"`
	EnvdAccessToken string            `json:"envdAccessToken"` // a read only
	Domain          *string           `json:"domain"`          // a read only
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func newKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail
	return hex.EncodeToString(b)
}

// createSandbox makes one sandbox; E2B answers once it runs.
func (c *Client) createSandbox(ctx context.Context, b createBody) (created, error) {
	var out created
	err := c.call(ctx, request{method: http.MethodPost, path: "/v2/sandboxes", body: b, out: &out, retry: true,
		header: map[string]string{"Idempotency-Key": b.idempotencyKey}})
	if err == nil && out.SandboxID == "" {
		err = fmt.Errorf("e2b: create a sandbox: the answer names no sandbox")
	}
	return out, err
}

// getSandbox reads one sandbox, its envd token among what it gives.
func (c *Client) getSandbox(ctx context.Context, id string) (listed, error) {
	var out listed
	err := c.call(ctx, request{method: http.MethodGet, path: "/sandboxes/" + url.PathEscape(id), out: &out, retry: true})
	return out, err
}

// connectSandbox is POST /v2/sandboxes/{id}/connect: the sandbox's
// tokens again, the traffic token among them, which a read does not give.
// It only ever extends the sandbox's timeout, to timeout from now.
func (c *Client) connectSandbox(ctx context.Context, id string, timeout time.Duration) (created, error) {
	var out created
	err := c.call(ctx, request{method: http.MethodPost, path: "/v2/sandboxes/" + url.PathEscape(id) + "/connect",
		body: map[string]int{"timeout": int(timeout.Seconds())}, out: &out, retry: true})
	return out, err
}

// listSandboxes is the running sandboxes whose metadata has every pair of
// md, read page by page (X-Next-Token).
func (c *Client) listSandboxes(ctx context.Context, md map[string]string) ([]listed, error) {
	mq := url.Values{}
	for k, v := range md {
		mq.Set(k, v)
	}
	var out []listed
	next := ""
	for {
		q := url.Values{"metadata": {mq.Encode()}, "state": {"running"}, "limit": {"100"}}
		if next != "" {
			q.Set("nextToken", next)
		}
		var page []listed
		var hdr http.Header
		r := request{method: http.MethodGet, path: "/v2/sandboxes?" + q.Encode(), out: &page, retry: true, got: &hdr}
		if err := c.call(ctx, r); err != nil {
			return nil, fmt.Errorf("list sandboxes: %w", err)
		}
		out = append(out, page...)
		next = hdr.Get("X-Next-Token")
		if next == "" || len(page) == 0 {
			return out, nil
		}
	}
}

// deleteSandbox kills sandbox id; one already gone is not an error.
func (c *Client) deleteSandbox(ctx context.Context, id string) error {
	err := c.call(ctx, request{method: http.MethodDelete, path: "/sandboxes/" + url.PathEscape(id), retry: true})
	if err != nil && statusOf(err) != http.StatusNotFound {
		return fmt.Errorf("kill sandbox %s: %w", id, err)
	}
	return nil
}

// setTimeout makes sandbox id end d from now.
func (c *Client) setTimeout(ctx context.Context, id string, d time.Duration) error {
	secs := max(int(d/time.Second), 1)
	err := c.call(ctx, request{method: http.MethodPost, path: "/sandboxes/" + url.PathEscape(id) + "/timeout", body: map[string]int{"timeout": secs}, retry: true})
	if err != nil {
		return fmt.Errorf("extend sandbox %s by %ds: %w", id, secs, err)
	}
	return nil
}
