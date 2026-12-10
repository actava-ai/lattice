package e2bx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// buildTimeout bounds the wait for a template build.
const buildTimeout = 45 * time.Minute

// CurlLine puts curl in a pool's image when it has none: a pod fetches
// the lattice binary from the hub's store with it.
const CurlLine = "RUN command -v curl >/dev/null || (command -v apt-get >/dev/null && apt-get update && apt-get install -y --no-install-recommends curl ca-certificates && rm -rf /var/lib/apt/lists/*) || apk add --no-cache curl"

// A template's sandboxes start at its size and grow to its largest when a
// create asks: the hub's size, up to what every plan allows.
const (
	tmplCPU       = 1
	tmplMemoryMiB = 1024
	memoryStep    = 128 // a create's memory above the template's, in steps of
)

// size is a template's sandbox size. A resizable template (maxCPU set)
// starts its sandboxes at tmplCPU and tmplMemoryMiB and grows each to what
// its create asks, up to maxCPU and maxMem; a fixed one, for a team E2B
// does not let resize, makes every sandbox cpu and mem.
type size struct{ cpu, mem, maxCPU, maxMem int }

func (s size) fixed() bool { return s.maxCPU == 0 }

// suffix tells a fixed template's name from the resizable one's, and one
// size from another.
func (s size) suffix() string {
	if !s.fixed() {
		return ""
	}
	return fmt.Sprintf("-%dc%dm", s.cpu, s.mem)
}

// errNoResize is E2B refusing a resizable template: the team must use
// fixed-size ones.
var errNoResize = errors.New("this E2B team cannot make resizable templates")

// buildMu holds one template build at a time in this process: a pool's
// sandboxes starting at once all wait for the one build.
var buildMu sync.Mutex

// imageLines is a pool's image lines on E2B: the pod's packages, curl,
// then its setup lines.
func imageLines(cfg pool.Config) []string {
	return slices.Insert(cfg.ImageLines(), len(pool.BasePackages), CurlLine)
}

// templateName names a pool's template by the hash of its image and its
// lines, so a pool reuses a template built once and a change of image or
// setup lines builds anew.
func templateName(cfg pool.Config) string {
	sum := sha256.Sum256([]byte(cfg.Image + "\n" + strings.Join(imageLines(cfg), "\n")))
	return "lattice-" + hex.EncodeToString(sum[:])[:12]
}

// step is one build step of E2B's template API.
type step struct {
	Type  string   `json:"type"`
	Args  []string `json:"args"`
	Force bool     `json:"force"`
}

// steps converts Dockerfile lines to build steps: RUN, ENV, USER and
// WORKDIR. A RUN runs as the user the last USER named, root until one
// does (E2B's own default is an unprivileged user). Anything else (COPY,
// a second FROM) is refused: a pool's image is one stage of commands.
func steps(lines []string) ([]step, error) {
	user := "root"
	var out []step
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		kw, rest, _ := strings.Cut(l, " ")
		rest = strings.TrimSpace(rest)
		switch strings.ToUpper(kw) {
		case "RUN":
			out = append(out, step{Type: "RUN", Args: []string{rest, user}})
		case "ENV":
			args, err := envArgs(rest)
			if err != nil {
				return nil, fmt.Errorf("setup line %q: %w", l, err)
			}
			out = append(out, step{Type: "ENV", Args: args})
		case "USER":
			user = rest
			out = append(out, step{Type: "USER", Args: []string{rest}})
		case "WORKDIR":
			out = append(out, step{Type: "WORKDIR", Args: []string{rest}})
		default:
			return nil, fmt.Errorf("setup line %q: an E2B pool's setup takes RUN, ENV, USER and WORKDIR lines only (no COPY, no second FROM)", l)
		}
	}
	return out, nil
}

// envArgs is an ENV line's pairs as E2B wants them, key, value, key,
// value: "K=V K2=V2" (a value may be quoted) or the old "K V".
func envArgs(s string) ([]string, error) {
	if s == "" {
		return nil, errors.New("ENV names nothing")
	}
	first, _, _ := strings.Cut(s, " ")
	if !strings.Contains(first, "=") {
		k, v, _ := strings.Cut(s, " ")
		return []string{k, strings.TrimSpace(v)}, nil
	}
	var out []string
	for _, f := range fieldsQuoted(s) {
		k, v, ok := strings.Cut(f, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("ENV %q: want KEY=value", f)
		}
		if uq, err := strconv.Unquote(v); err == nil {
			v = uq
		} else if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
			v = v[1 : len(v)-1]
		}
		out = append(out, k, v)
	}
	return out, nil
}

// fieldsQuoted splits s at spaces outside quotes.
func fieldsQuoted(s string) []string {
	var out []string
	var b strings.Builder
	var quote rune
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t':
			if b.Len() > 0 {
				out = append(out, b.String())
				b.Reset()
			}
			continue
		}
		b.WriteRune(r)
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

// buildInfo is GET /templates/{id}/builds/{build}/status.
type buildInfo struct {
	Status     string     `json:"status"` // building, waiting, ready, error
	LogEntries []logEntry `json:"logEntries"`
	Reason     *struct {
		Message string `json:"message"`
		Step    string `json:"step"`
	} `json:"reason"`
}

type logEntry struct {
	Message string `json:"message"`
}

// buildFailed is a template whose build failed, with E2B's reason and the
// build's last log lines.
type buildFailed struct {
	name, why string
	tail      []string
}

func (e *buildFailed) Error() string {
	msg := fmt.Sprintf("template %s failed to build: %s (fix the pool's image or setup lines; the next start builds again)", e.name, e.why)
	if len(e.tail) > 0 {
		msg += "; its last lines:\n  " + strings.Join(e.tail, "\n  ")
	}
	return msg
}

// ensureTemplate is the id of the pool's template, built when it has no
// ready build: found by its name (GET /templates/aliases/{name}) with its
// builds; a build in progress is waited for; one that failed is built
// again.
func (c *Client) ensureTemplate(ctx context.Context, cfg pool.Config, sz size) (string, error) {
	name := templateName(cfg) + sz.suffix()
	buildMu.Lock()
	defer buildMu.Unlock()
	tid, build, err := c.findTemplate(ctx, name)
	if err != nil {
		return "", err
	}
	if tid != "" && build == "" {
		return tid, nil // ready
	}
	ctx, cancel := context.WithTimeout(ctx, buildTimeout)
	defer cancel()
	if build == "" {
		st, err := steps(imageLines(cfg))
		if err != nil {
			return "", fmt.Errorf("pool %s: %w", cfg.Name, err)
		}
		if tid, build, err = c.startBuild(ctx, name, cfg.Image, st, sz); err != nil {
			return "", err
		}
		logx.For("e2b").Info("building the pool's template", "pool", cfg.Name, "template", name)
	}
	if err := c.waitBuild(ctx, name, tid, build); err != nil {
		return "", err
	}
	return tid, nil
}

// findTemplate looks name up: its id and "" when a build of it is ready,
// its id and a build to wait for when one is in progress, and ("", "")
// when there is no template or every build failed, so the caller builds.
func (c *Client) findTemplate(ctx context.Context, name string) (tid, build string, err error) {
	var alias struct {
		TemplateID string `json:"templateID"`
	}
	err = c.call(ctx, request{method: http.MethodGet, path: "/templates/aliases/" + url.PathEscape(name), out: &alias, retry: true})
	switch {
	case statusOf(err) == http.StatusNotFound:
		return "", "", nil
	case statusOf(err) == http.StatusForbidden:
		return "", "", fmt.Errorf("template %s belongs to another E2B team: %w", name, err)
	case err != nil:
		return "", "", fmt.Errorf("look up template %s: %w", name, err)
	}
	var t struct {
		Builds []struct {
			BuildID string `json:"buildID"`
			Status  string `json:"status"`
		} `json:"builds"`
	}
	if err := c.call(ctx, request{method: http.MethodGet, path: "/templates/" + url.PathEscape(alias.TemplateID) + "?limit=100", out: &t, retry: true}); err != nil {
		return "", "", fmt.Errorf("read template %s: %w", name, err)
	}
	for _, b := range t.Builds {
		if b.Status == "ready" {
			return alias.TemplateID, "", nil
		}
	}
	for _, b := range t.Builds {
		if b.Status == "building" || b.Status == "waiting" {
			return alias.TemplateID, b.BuildID, nil
		}
	}
	return "", "", nil
}

// startBuild asks for a build of name (POST /v3/templates; a name that
// exists gets a new build) and starts it from image with st
// (POST /v2/templates/{id}/builds/{build}).
func (c *Client) startBuild(ctx context.Context, name, image string, st []step, sz size) (string, string, error) {
	var made struct {
		TemplateID string `json:"templateID"`
		BuildID    string `json:"buildID"`
	}
	body := map[string]any{"name": name, "cpuCount": sz.cpu, "memoryMB": sz.mem}
	if !sz.fixed() {
		body["maxCpuCount"], body["maxMemoryMB"] = sz.maxCPU, sz.maxMem
	}
	err := c.call(ctx, request{method: http.MethodPost, path: "/v3/templates", body: body, out: &made, retry: true,
		header: map[string]string{"Idempotency-Key": newKey()}})
	switch {
	case !sz.fixed() && statusOf(err) == http.StatusBadRequest && strings.Contains(strings.ToLower(err.Error()), "resizable"):
		return "", "", fmt.Errorf("make template %s: %w: %w", name, errNoResize, err)
	case err != nil:
		return "", "", fmt.Errorf("make template %s: %w", name, err)
	}
	if made.TemplateID == "" || made.BuildID == "" {
		return "", "", fmt.Errorf("make template %s: the answer names no template or build", name)
	}
	start := map[string]any{"fromImage": image, "steps": st, "force": false}
	if err := c.call(ctx, request{method: http.MethodPost, path: "/v2/templates/" + url.PathEscape(made.TemplateID) + "/builds/" + url.PathEscape(made.BuildID), body: start, retry: true,
		header: map[string]string{"Idempotency-Key": newKey()}}); err != nil {
		return "", "", fmt.Errorf("start the build of template %s: %w", name, err)
	}
	return made.TemplateID, made.BuildID, nil
}

// tailLines is how many of a failed build's last log lines its error
// shows; drainPages bounds the pages read after a build ended, the status
// call giving at most 100 log entries a page.
const (
	tailLines  = 15
	drainPages = 100
)

// buildLog is a build's log as polled: where the next page starts, and
// its last lines.
type buildLog struct {
	offset int
	tail   []string
}

func (l *buildLog) add(es []logEntry) {
	l.offset += len(es)
	for _, e := range es {
		l.tail = append(l.tail, strings.TrimRight(e.Message, "\n"))
	}
	if len(l.tail) > tailLines {
		l.tail = l.tail[len(l.tail)-tailLines:]
	}
}

// status reads the build's status and the log's next page.
func (c *Client) status(ctx context.Context, name, tid, build string, l *buildLog) (buildInfo, error) {
	var bi buildInfo
	p := "/templates/" + url.PathEscape(tid) + "/builds/" + url.PathEscape(build) + "/status?logsOffset=" + strconv.Itoa(l.offset)
	if err := c.call(ctx, request{method: http.MethodGet, path: p, out: &bi, retry: true}); err != nil {
		return bi, fmt.Errorf("template %s: %w", name, err)
	}
	l.add(bi.LogEntries)
	return bi, nil
}

// waitBuild polls a build, reading its log as it goes (logsOffset), until
// it is ready or failed. A failed build's log is read to its end, page by
// page until one is empty, so its error shows the last lines.
func (c *Client) waitBuild(ctx context.Context, name, tid, build string) error {
	var l buildLog
	for polled := false; ; polled = true {
		if polled {
			if err := sleep(ctx, c.poll); err != nil {
				return fmt.Errorf("template %s did not finish building: %w", name, err)
			}
		}
		bi, err := c.status(ctx, name, tid, build, &l)
		if err != nil {
			return err
		}
		switch bi.Status {
		case "ready":
			return nil
		case "error":
			for page, last := 0, bi; page < drainPages && len(last.LogEntries) > 0; page++ {
				if last, err = c.status(ctx, name, tid, build, &l); err != nil {
					break // the reason is what matters; the tail is as far as it got
				}
			}
			why := "no reason given"
			if bi.Reason != nil && bi.Reason.Message != "" {
				why = bi.Reason.Message
			}
			return &buildFailed{name: name, why: why, tail: l.tail}
		}
	}
}
