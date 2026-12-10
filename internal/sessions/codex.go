package sessions

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Codex can't be given a session id at launch, so lattice reads it from the
// rollout file Codex writes for the session:
// <CODEX_HOME>/sessions/YYYY/MM/DD/rollout-<local time>-<uuid>.jsonl, whose
// first line is a session_meta record with the session id and its cwd.

// codexSlack allows for a rollout named a little before the board entry:
// the clock reads of lattice and Codex are not one, and the name has whole
// seconds.
const codexSlack = 2 * time.Second

// codexMaxDays bounds the date dirs one lookup reads, so an agent that ran
// for weeks without a session costs a few dirs a poll, not one per day.
const codexMaxDays = 8

// codexFirstLine caps the read of a rollout's first line; Codex puts its
// instructions there, tens of KB.
const codexFirstLine = 1 << 20

// codexNameTime is the layout of the creation time in a rollout's name.
const codexNameTime = "2006-01-02T15-04-05"

// CodexHome is where Codex keeps its state for an agent with env: its
// CODEX_HOME ($VAR expanded, a leading ~ too), else the process's, else
// ~/.codex.
func CodexHome(env map[string]string) string {
	v, ok := env["CODEX_HOME"]
	if ok {
		v = os.ExpandEnv(v)
	} else {
		v = os.Getenv("CODEX_HOME")
	}
	home, _ := os.UserHomeDir()
	switch v = strings.TrimSpace(v); {
	case v == "":
		return filepath.Join(home, ".codex")
	case v == "~" || strings.HasPrefix(v, "~/"):
		return filepath.Join(home, v[1:])
	}
	return v
}

// codexMeta is a rollout's session_meta: its session id and cwd, both ""
// when the first line is something else.
type codexMeta struct{ id, cwd string }

// CodexFinder finds Codex session ids. It keeps each rollout's first line
// once read, which never changes, so a repeat lookup costs a glob of a few
// date dirs. The zero value is ready; it is safe for concurrent use.
type CodexFinder struct {
	mu   sync.Mutex
	meta map[string]codexMeta
}

// SessionID is the id of the earliest rollout under codexHome created at or
// after since (by the time in its name) whose session started in dir and
// whose id taken does not report, looking only in the date dirs from
// since's day to now's. Earliest, not newest: an older session that is
// still being written, or a later Codex in the same dir, must not be taken
// for the agent's own. "" when there is none.
func (c *CodexFinder) SessionID(codexHome, dir string, since, now time.Time, taken func(string) bool) string {
	if dir == "" {
		return ""
	}
	want := sameDir(dir)
	for _, p := range codexCandidates(codexHome, since, now) {
		m := c.read(p)
		if m.id != "" && want(m.cwd) && (taken == nil || !taken(m.id)) {
			return m.id
		}
	}
	return ""
}

// read is the rollout's session_meta, from the cache when it was read
// before. A first line not yet complete is not cached.
func (c *CodexFinder) read(path string) codexMeta {
	c.mu.Lock()
	m, ok := c.meta[path]
	c.mu.Unlock()
	if ok {
		return m
	}
	m, done := readCodexMeta(path)
	if done {
		c.mu.Lock()
		if c.meta == nil {
			c.meta = map[string]codexMeta{}
		}
		c.meta[path] = m
		c.mu.Unlock()
	}
	return m
}

// codexCandidates are the rollout files in the date dirs from since to now
// whose name says they were created at or after since, earliest first.
func codexCandidates(codexHome string, since, now time.Time) []string {
	type cand struct {
		path    string
		created time.Time
	}
	var cs []cand
	// Codex names the date dirs and files by local time, as now is.
	from := since.Add(-codexSlack)
	start := midnight(from.In(now.Location()))
	day := midnight(now)
	for i := 0; i < codexMaxDays && !day.Before(start); i++ {
		d := filepath.Join(codexHome, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
		matches, _ := filepath.Glob(filepath.Join(d, "rollout-*.jsonl"))
		for _, m := range matches {
			if t, ok := codexCreated(m, now.Location()); ok && !t.Before(from) {
				cs = append(cs, cand{m, t})
			}
		}
		day = day.AddDate(0, 0, -1)
	}
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].created.Before(cs[j].created) })
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.path
	}
	return out
}

// codexCreated is the creation time in a rollout's name,
// rollout-YYYY-MM-DDThh-mm-ss-<uuid>.jsonl, read in loc.
func codexCreated(path string, loc *time.Location) (time.Time, bool) {
	s, ok := strings.CutPrefix(filepath.Base(path), "rollout-")
	if !ok || len(s) < len(codexNameTime) {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(codexNameTime, s[:len(codexNameTime)], loc)
	return t, err == nil
}

// midnight is the start of t's day in t's location.
func midnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// readCodexMeta reads the session id and cwd from a rollout's first line.
// done is false when that line can't be read whole yet (Codex is still
// writing it, or the file is unreadable), so the caller asks again later.
func readCodexMeta(path string) (m codexMeta, done bool) {
	fh, err := os.Open(path)
	if err != nil {
		return m, false
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 0, 64<<10), codexFirstLine)
	if !sc.Scan() {
		return m, false
	}
	var rec struct {
		Type    string `json:"type"`
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(sc.Bytes(), &rec) != nil {
		return m, false
	}
	if rec.Type == "session_meta" {
		m = codexMeta{id: rec.Payload.ID, cwd: rec.Payload.Cwd}
	}
	return m, true
}

// sameDir reports whether a path names dir, as written or once symlinks are
// resolved (/tmp is /private/tmp on macOS).
func sameDir(dir string) func(string) bool {
	dir = filepath.Clean(dir)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		resolved = dir
	}
	return func(p string) bool {
		if p == "" {
			return false
		}
		p = filepath.Clean(p)
		if p == dir || p == resolved {
			return true
		}
		r, err := filepath.EvalSymlinks(p)
		return err == nil && r == resolved
	}
}
