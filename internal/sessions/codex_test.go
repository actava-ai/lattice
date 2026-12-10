package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// rollout writes a Codex rollout for id with cwd, named for created and
// placed in that day's dir, and modified at mtime. An id starting with "!"
// gets a first line that is not session_meta. It returns the file's path.
func rollout(t *testing.T, home string, created time.Time, id, cwd string, mtime time.Time) string {
	t.Helper()
	d := filepath.Join(home, "sessions", created.Format("2006"), created.Format("01"), created.Format("02"))
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, "rollout-"+created.Format(codexNameTime)+"-"+id+".jsonl")
	line := fmt.Sprintf(`{"timestamp":"x","type":"session_meta","payload":{"id":%q,"cwd":%q,"cli_version":"0.167.0"}}`+"\n"+
		`{"type":"response_item","payload":{}}`+"\n", id, cwd)
	if id[0] == '!' {
		line = fmt.Sprintf(`{"type":"response_item","payload":{"id":%q,"cwd":%q}}`+"\n", id, cwd)
	}
	if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCodexSessionID(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	start := now.Add(-time.Hour)
	work := t.TempDir()
	dir := filepath.Join(work, "repo")
	link := filepath.Join(work, "link")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	resolved, _ := filepath.EvalSymlinks(dir)
	// Two agents in one dir, and sessions that are not theirs around them.
	shared := func(h string) {
		rollout(t, h, start.Add(-30*time.Minute), "users-older", dir, now) // still written to: fresh mtime
		rollout(t, h, start.Add(30*time.Second), "other-cwd", "/elsewhere", now)
		rollout(t, h, start.Add(40*time.Second), "!not-meta", dir, now)
		rollout(t, h, start.Add(time.Minute), "first", dir, start.Add(time.Minute))
		rollout(t, h, start.Add(5*time.Minute), "second", dir, now)
	}
	cases := []struct {
		name  string
		setup func(home string)
		dir   string
		taken map[string]bool
		want  string
	}{
		{"empty home", func(string) {}, dir, nil, ""},
		{"earliest since the start, not the freshest", shared, dir, nil, "first"},
		{"an id another agent holds is skipped", shared, dir, map[string]bool{"first": true}, "second"},
		{"every id held", shared, dir, map[string]bool{"first": true, "second": true}, ""},
		{"a second of clock skew is fine", func(h string) {
			rollout(t, h, start.Add(-time.Second), "skew", dir, now)
		}, dir, nil, "skew"},
		{"symlinked dir", func(h string) {
			rollout(t, h, now, "linked", resolved, now)
		}, link, nil, "linked"},
		{"date dirs before the start day are not read", func(h string) {
			p := rollout(t, h, now.AddDate(0, 0, -3), "stale-dir", dir, now)
			// Named for today, but kept in an old date dir.
			q := filepath.Join(filepath.Dir(p), "rollout-"+now.Format(codexNameTime)+"-stale-dir.jsonl")
			if err := os.Rename(p, q); err != nil {
				t.Fatal(err)
			}
		}, dir, nil, ""},
		{"first line not session_meta", func(h string) {
			rollout(t, h, now, "!only", dir, now)
		}, dir, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			c.setup(home)
			var f CodexFinder
			if got := f.SessionID(home, c.dir, start, now, func(id string) bool { return c.taken[id] }); got != c.want {
				t.Errorf("got %q want %q", got, c.want)
			}
		})
	}
}

// A first line Codex has not finished writing is read again on the next
// lookup; a whole one is read once.
func TestCodexFinderCache(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	home, dir := t.TempDir(), t.TempDir()
	p := rollout(t, home, now, "s1", dir, now)
	whole, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, whole[:20], 0o600); err != nil {
		t.Fatal(err)
	}
	var f CodexFinder
	if got := f.SessionID(home, dir, now.Add(-time.Minute), now, nil); got != "" {
		t.Fatalf("half a line read as %q", got)
	}
	if err := os.WriteFile(p, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := f.SessionID(home, dir, now.Add(-time.Minute), now, nil); got != "s1" {
		t.Fatalf("after the line was written: %q", got)
	}
	// Read once: a later change to the file doesn't change the answer.
	if err := os.WriteFile(p, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := f.SessionID(home, dir, now.Add(-time.Minute), now, nil); got != "s1" {
		t.Errorf("cached first line re-read: %q", got)
	}
}

func TestCodexHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cases := []struct {
		name, process string
		env           map[string]string
		want          string
	}{
		{"default", "", nil, filepath.Join(home, ".codex")},
		{"process env", "/p", nil, "/p"},
		{"profile env wins", "/p", map[string]string{"CODEX_HOME": "~/c"}, filepath.Join(home, "c")},
		{"profile env expands vars", "/p", map[string]string{"CODEX_HOME": "$HOME/d"}, filepath.Join(home, "d")},
	}
	for _, c := range cases {
		t.Setenv("CODEX_HOME", c.process)
		if got := CodexHome(c.env); got != c.want {
			t.Errorf("%s: %q want %q", c.name, got, c.want)
		}
	}
}
