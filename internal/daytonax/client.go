// Package daytonax is lattice's one door to Daytona v2:
// it creates, finds, runs commands in and stops a pool's sandboxes through
// Daytona's REST API, with net/http and encoding/json alone (no Daytona
// SDK). It is the only package that talks to
// api.daytona.com (internal/companion's arch test holds that).
package daytonax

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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultURL is Daytona v2's control plane; URLEnv overrides it.
const (
	DefaultURL = "https://api.daytona.com"
	URLEnv     = "DAYTONA_V2_API_URL"
)

// Retry policy: a read (and a create, which carries an idempotency key,
// and a delete, which is idempotent) is tried again on a 429 that is not a
// quota, on a 5xx other than 501 and on a network error (a failed dial, a
// timeout; never a cancelled context), after Retry-After (at most 30 s) or
// a wait that doubles from 0.2 s up to 5 s.
const (
	maxRetries    = 4
	maxBackoff    = 5 * time.Second
	maxRetryAfter = 30 * time.Second
	firstWait     = 200 * time.Millisecond
	defaultPoll   = time.Second
)

// ErrUnauthorized is a 401 from the control plane: the key is not a
// Daytona v2 key (a v0 key gets the same answer).
var ErrUnauthorized = errors.New("not a Daytona v2 key (app.daytona.com/dashboard/keys)")

// APIError is an error answer from Daytona: {code, message, trace_id}.
type APIError struct {
	Status     int
	Method     string
	Path       string
	Code       string `json:"code"`
	Message    string `json:"message"`
	TraceID    string `json:"trace_id"`
	RetryAfter int    `json:"retry_after_seconds"`
}

func (e *APIError) Error() string {
	if e.Status == http.StatusUnauthorized {
		return "daytona: " + ErrUnauthorized.Error()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "daytona: %s %s: %d", e.Method, e.Path, e.Status)
	if e.Code != "" {
		b.WriteString(" " + e.Code)
	}
	if e.Message != "" {
		b.WriteString(": " + e.Message)
	}
	if e.TraceID != "" {
		b.WriteString(" (trace " + e.TraceID + ")")
	}
	return b.String()
}

// Is makes a 401 match ErrUnauthorized.
func (e *APIError) Is(target error) bool {
	return target == ErrUnauthorized && e.Status == http.StatusUnauthorized
}

// retryable is whether a read may be tried again after e.
func (e *APIError) retryable() bool {
	switch e.Status {
	case http.StatusTooManyRequests:
		return e.Code != "LIMIT_EXCEEDED" // a quota: waiting does not help
	case http.StatusNotImplemented:
		return false
	}
	return e.Status >= 500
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

// codeOf is err's Daytona code, "" when it is not an APIError.
func codeOf(err error) string {
	if ae, ok := errors.AsType[*APIError](err); ok {
		return ae.Code
	}
	return ""
}

// Client speaks to Daytona's control plane and to sandboxes' toolboxes.
type Client struct {
	base string
	key  string
	hc   *http.Client
	ws   *http.Transport // HTTP/1.1 only, for a terminal's WebSocket
	// first is the first retry's wait and poll the wait between polls of
	// an image build or a volume; tests shorten both.
	first, poll time.Duration

	mu    sync.Mutex
	boxes map[string]*toolbox // by sandbox id: its toolbox's address and token

	purges sync.WaitGroup // finished processes being deleted (purge)
}

// NewClient is a client for key, on URLEnv's URL when it is set.
func NewClient(key string) *Client {
	base := strings.TrimRight(os.Getenv(URLEnv), "/")
	if base == "" {
		base = DefaultURL
	}
	return &Client{base: base, key: key, hc: &http.Client{Timeout: 2 * time.Minute}, ws: newWSTransport(), first: firstWait, poll: defaultPoll, boxes: map[string]*toolbox{}}
}

// request is one call: to the control plane when url starts with "/",
// else to the absolute url (a toolbox). token replaces the key as the
// bearer when set; retry allows tries again (reads, creates and deletes
// only), and also names Daytona codes tried again besides the policy's
// (a delete's SANDBOX_TRANSITION_IN_PROGRESS).
type request struct {
	method, url string
	body        any
	out         any
	token       string
	retry       bool
	also        []string
	header      map[string]string
}

// retryable is whether r may be sent again after err.
func (r request) retryable(ctx context.Context, err error) bool {
	if !r.retry || ctx.Err() != nil {
		return false
	}
	if ae, ok := errors.AsType[*APIError](err); ok {
		return ae.retryable() || slices.Contains(r.also, ae.Code)
	}
	_, ok := errors.AsType[*netError](err)
	return ok
}

// call sends r, retrying it as the policy allows, and decodes the answer
// into r.out.
func (c *Client) call(ctx context.Context, r request) error {
	if err := c.underTest(); err != nil {
		return err
	}
	var body []byte
	if r.body != nil {
		var err error
		if body, err = json.Marshal(r.body); err != nil {
			return fmt.Errorf("daytona: encode %s %s: %w", r.method, pathOf(r.url), err)
		}
	}
	for attempt := 0; ; attempt++ {
		err := c.once(ctx, r, body)
		if err == nil || attempt >= maxRetries || !r.retryable(ctx, err) {
			return err
		}
		if serr := sleep(ctx, c.retryWait(attempt, err)); serr != nil {
			return fmt.Errorf("daytona: %s %s: %w (after %w)", r.method, pathOf(r.url), serr, err)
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

// once sends r one time.
func (c *Client) once(ctx context.Context, r request, body []byte) error {
	u := r.url
	if strings.HasPrefix(u, "/") {
		u = c.base + u
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, u, rd)
	if err != nil {
		return fmt.Errorf("daytona: %s %s: %w", r.method, pathOf(r.url), err)
	}
	tok := r.token
	if tok == "" {
		tok = c.key
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range r.header {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("daytona: %s %s: %w", r.method, pathOf(r.url), &netError{err})
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("daytona: %s %s: read the answer: %w", r.method, pathOf(r.url), &netError{err})
	}
	if resp.StatusCode/100 != 2 {
		return apiError(r, resp, data)
	}
	if r.out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, r.out); err != nil {
		return fmt.Errorf("daytona: %s %s: decode the answer: %w", r.method, pathOf(r.url), err)
	}
	return nil
}

// apiError reads an error answer; a body that is not Daytona's JSON
// becomes the message, cut short.
func apiError(r request, resp *http.Response, data []byte) *APIError {
	e := &APIError{}
	if json.Unmarshal(data, e) != nil || (e.Code == "" && e.Message == "") {
		e.Message = strings.TrimSpace(string(data))
		if len(e.Message) > 200 {
			e.Message = e.Message[:200] + "…"
		}
	}
	e.Status, e.Method, e.Path = resp.StatusCode, r.method, pathOf(r.url)
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		e.RetryAfter = s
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
