// Package e2bx is lattice's one door to E2B: it
// builds a pool's template, creates, finds, extends and kills its
// sandboxes through E2B's REST API, and runs commands in them through
// envd's process service (the Connect protocol with JSON), with net/http
// and encoding/json alone (no E2B SDK, no gRPC). It is the only package
// that talks to api.e2b.app (internal/companion's arch test holds that).
package e2bx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultURL is E2B's control plane; URLEnv overrides it (tests).
const (
	DefaultURL = "https://api.e2b.app"
	URLEnv     = "E2B_API_URL"
)

// Retry policy: a read, a create (which carries an idempotency key), a
// delete and a timeout change (both idempotent) are tried again on a 429,
// a 5xx and a network error (never a cancelled context), unless the
// answer says Should-Retry: false, after Retry-After (at most 30 s) or a
// wait that doubles from 0.2 s up to 5 s. Should-Retry: true makes any
// such request's error worth another try.
const (
	maxRetries    = 4
	maxBackoff    = 5 * time.Second
	maxRetryAfter = 30 * time.Second
	firstWait     = 200 * time.Millisecond
	defaultPoll   = 2 * time.Second
	// inProgressFor is how long a request keeps asking, with its same
	// idempotency key, while E2B says the first try of it still runs
	// (idempotency_in_progress): a new key would make a second sandbox.
	inProgressFor = 3 * time.Minute
)

// codeInProgress is a retry of a request whose first try E2B is still
// running: the same request, sent later, gets the first try's answer.
const codeInProgress = "idempotency_in_progress"

// ErrUnauthorized is a 401 from the control plane.
var ErrUnauthorized = errors.New("not a valid E2B API key (console.e2b.dev/?tab=keys)")

// APIError is an error answer from E2B: {code, message, error_code}.
type APIError struct {
	Status      int
	Method      string
	Path        string
	Code        int    `json:"code"`
	Message     string `json:"message"`
	ErrorCode   string `json:"error_code"`
	RetryAfter  int    `json:"-"`
	ShouldRetry *bool  `json:"-"` // the Should-Retry header, when sent
}

func (e *APIError) Error() string {
	if e.Status == http.StatusUnauthorized {
		return "e2b: " + ErrUnauthorized.Error()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "e2b: %s %s: %d", e.Method, e.Path, e.Status)
	if e.ErrorCode != "" {
		b.WriteString(" " + e.ErrorCode)
	}
	if e.Message != "" {
		b.WriteString(": " + e.Message)
	}
	return b.String()
}

// Is makes a 401 match ErrUnauthorized.
func (e *APIError) Is(target error) bool {
	return target == ErrUnauthorized && e.Status == http.StatusUnauthorized
}

// inProgress is whether e says the request's first try still runs.
func (e *APIError) inProgress() bool {
	return e.Status == http.StatusConflict && e.ErrorCode == codeInProgress
}

// retryable is whether a request that may be tried again should be after e.
func (e *APIError) retryable() bool {
	if e.inProgress() {
		return true
	}
	if e.ShouldRetry != nil {
		return *e.ShouldRetry
	}
	return e.Status == http.StatusTooManyRequests || (e.Status >= 500 && e.Status != http.StatusNotImplemented)
}

// netError is a request that got no answer: a failed dial, a timeout, a
// connection dropped mid-answer.
type netError struct{ err error }

func (e *netError) Error() string { return e.err.Error() }
func (e *netError) Unwrap() error { return e.err }

// statusOf is err's HTTP status, 0 when it is not an APIError.
func statusOf(err error) int {
	if ae, ok := errors.AsType[*APIError](err); ok {
		return ae.Status
	}
	return 0
}

// Client speaks to E2B's control plane and to its sandboxes' envd.
type Client struct {
	base string
	key  string
	hc   *http.Client // the control plane's calls, each bounded
	// stream carries envd's calls, a process's output among them, which
	// last as long as the process: no overall timeout.
	stream *http.Client
	// first is the first retry's wait and poll the wait between polls of
	// a template build; tests shorten both.
	first, poll time.Duration
}

// NewClient is a client for key, on URLEnv's URL when it is set.
func NewClient(key string) *Client {
	base := strings.TrimRight(os.Getenv(URLEnv), "/")
	if base == "" {
		base = DefaultURL
	}
	return &Client{base: base, key: key, hc: &http.Client{Timeout: 2 * time.Minute}, stream: &http.Client{}, first: firstWait, poll: defaultPoll}
}

// request is one control plane call. retry allows tries again (reads,
// creates with an idempotency key, deletes, timeouts).
type request struct {
	method, path string
	body         any
	out          any
	retry        bool
	header       map[string]string
	got          *http.Header // when set, the answer's headers
}

// retryable is whether r may be sent again after err.
func (r request) retryable(ctx context.Context, err error) bool {
	if !r.retry || ctx.Err() != nil {
		return false
	}
	if ae, ok := errors.AsType[*APIError](err); ok {
		return ae.retryable()
	}
	_, ok := errors.AsType[*netError](err)
	return ok
}

// call sends r, retrying it as the policy allows, and decodes the answer
// into r.out.
func (c *Client) call(ctx context.Context, r request) error {
	var body []byte
	if r.body != nil {
		var err error
		if body, err = json.Marshal(r.body); err != nil {
			return fmt.Errorf("e2b: encode %s %s: %w", r.method, pathOf(r.path), err)
		}
	}
	var waitUntil time.Time // while the first try is in progress
	for attempt := 0; ; attempt++ {
		err := c.once(ctx, r, body)
		if err == nil || !r.retryable(ctx, err) {
			return err
		}
		wait := c.retryWait(attempt, err)
		if ae, ok := errors.AsType[*APIError](err); ok && ae.inProgress() {
			// Not counted as a try: the first one is still running, and only
			// its answer is wanted, however long it takes (within bounds).
			if waitUntil.IsZero() {
				waitUntil = time.Now().Add(inProgressFor)
			}
			if time.Now().After(waitUntil) {
				return err
			}
			attempt = min(attempt, maxRetries-1)
		} else if attempt >= maxRetries {
			return err
		}
		if serr := sleep(ctx, wait); serr != nil {
			return fmt.Errorf("e2b: %s %s: %w (after %w)", r.method, pathOf(r.path), serr, err)
		}
	}
}

// retryWait is how long to wait before try attempt+1 after err: its
// Retry-After, at most maxRetryAfter, else the doubling backoff.
func (c *Client) retryWait(attempt int, err error) time.Duration {
	if ae, ok := errors.AsType[*APIError](err); ok && ae.RetryAfter > 0 {
		return min(time.Duration(ae.RetryAfter)*time.Second, maxRetryAfter)
	}
	return min(c.first<<attempt, maxBackoff)
}

// once sends r one time. The key goes in X-API-Key, never in an error.
func (c *Client) once(ctx context.Context, r request, body []byte) error {
	u := c.base + r.path
	if err := underTest(u); err != nil {
		return err
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, u, rd)
	if err != nil {
		return fmt.Errorf("e2b: %s %s: %w", r.method, pathOf(r.path), err)
	}
	req.Header.Set("X-API-Key", c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range r.header {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("e2b: %s %s: %w", r.method, pathOf(r.path), &netError{err})
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("e2b: %s %s: read the answer: %w", r.method, pathOf(r.path), &netError{err})
	}
	if resp.StatusCode/100 != 2 {
		return apiError(r.method, r.path, resp, data)
	}
	if r.got != nil {
		*r.got = resp.Header
	}
	if r.out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, r.out); err != nil {
		return fmt.Errorf("e2b: %s %s: decode the answer: %w", r.method, pathOf(r.path), err)
	}
	return nil
}

// apiError reads an error answer; a body that is not E2B's JSON becomes
// the message, cut short.
func apiError(method, path string, resp *http.Response, data []byte) *APIError {
	e := &APIError{}
	if json.Unmarshal(data, e) != nil || e.Message == "" {
		e.Message = strings.TrimSpace(string(data))
		if len(e.Message) > 200 {
			e.Message = e.Message[:200] + "…"
		}
	}
	e.Status, e.Method, e.Path = resp.StatusCode, method, pathOf(path)
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		e.RetryAfter = s
	}
	if v, err := strconv.ParseBool(resp.Header.Get("Should-Retry")); err == nil {
		e.ShouldRetry = &v
	}
	return e
}

// pathOf is u without its scheme, host and query, for errors.
func pathOf(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Path
	}
	return u
}

// sleep waits d or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
