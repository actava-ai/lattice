package pod

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// bucketFS is a volume like a bucket's: folders, and whole files written
// in place. It refuses a write that opens an existing file to append, and
// any temporary name a rename would follow; there is no rename or chmod to
// call. It counts writes, can watch each one, and fails the next fail
// writes of a file named failName ("" for any).
type bucketFS struct {
	writes   int
	onSave   func(path string)
	fail     int
	failName string
}

func (b *bucketFS) MkdirAll(dir string) error { return os.MkdirAll(dir, 0o755) }

func (b *bucketFS) WriteFile(path string, r io.Reader) error {
	if strings.Contains(filepath.Base(path), ".tmp") {
		return fmt.Errorf("bucket: %s: a temporary name, for a rename that would fail", path)
	}
	if b.fail > 0 && (b.failName == "" || filepath.Base(path) == b.failName) {
		b.fail--
		return errors.New("bucket: service unavailable")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644) // never O_APPEND
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	b.writes++
	if b.onSave != nil {
		b.onSave(path)
	}
	return f.Close()
}

// fakeLauncher records what it starts; every agent's screen is empty.
type fakeLauncher struct{ env map[string]map[string]string }

func (f *fakeLauncher) Boot(context.Context) error { return nil }
func (f *fakeLauncher) Start(_ context.Context, name, _ string, env map[string]string, _ []string) error {
	if f.env == nil {
		f.env = map[string]map[string]string{}
	}
	f.env[name] = env
	return nil
}
func (f *fakeLauncher) List(context.Context) (map[string]PaneState, error) { return nil, nil }
func (f *fakeLauncher) Read(context.Context, string) (Pane, error)         { return Pane{}, nil }
func (f *fakeLauncher) Paste(context.Context, string, string) error        { return nil }
func (f *fakeLauncher) Kill(context.Context, string)                       {}

// mirrorPod is a pod on a bucket volume with one unit started, its
// launcher fake and its volume writes going through vol.
func mirrorPod(t *testing.T, vol *bucketFS) (*Pod, *tracked, *fakeLauncher) {
	t.Helper()
	fl := &fakeLauncher{}
	b := bucket
	p := &Pod{Spec: pool.Spec{Pool: "p", Sandbox: "box", Volume: &b}, Root: t.TempDir(), Local: t.TempDir(),
		Units: t.TempDir(), Tmux: fl, Vol: vol}
	p.defaults()
	p.start(t.Context(), pool.Agent{Name: "c-u-1", Campaign: "c", Unit: "u", Dir: t.TempDir()})
	tr := p.byName["c-u-1"]
	if tr.queued || tr.st.Finished() {
		t.Fatalf("unit not started: %+v", tr.st)
	}
	return p, tr, fl
}

var tick0 = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

// put writes name in dir with an mtime of tick0 plus at seconds, so a test
// says when a file changed without waiting for the clock.
func put(t *testing.T, dir, name string, data []byte, at int) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	mt := tick0.Add(time.Duration(at) * time.Second)
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
}

func onVolume(t *testing.T, p *Pod, name string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(p.volUnitDir(pool.Agent{Campaign: "c", Unit: "u"}), name))
	return string(b), err == nil
}

// A file is copied once it has stayed the same for a tick: not on the tick
// it changed, not while it keeps changing. Subfolders are mirrored too.
func TestMirrorCopiesQuietFiles(t *testing.T) {
	type write struct {
		text string // "": no write before this tick
		at   int
	}
	for _, tc := range []struct {
		name  string
		ticks []write
		want  []bool // the file on the volume after each tick
		text  string
	}{
		{"written once", []write{{"v1", 1}, {}, {}}, []bool{false, true, true}, "v1"},
		{"still changing", []write{{"v1", 1}, {"v1 and more", 2}, {"v1 and more, done", 3}, {}}, []bool{false, false, false, true}, "v1 and more, done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, tr, _ := mirrorPod(t, &bucketFS{})
			for i, w := range tc.ticks {
				if w.text != "" {
					put(t, p.unitDir(tr.spec), "sub/summary.md", []byte(w.text), w.at)
				}
				p.mirrorAll()
				if _, ok := onVolume(t, p, "sub/summary.md"); ok != tc.want[i] {
					t.Fatalf("after tick %d: on the volume %v, want %v", i, ok, tc.want[i])
				}
			}
			if got, _ := onVolume(t, p, "sub/summary.md"); got != tc.text {
				t.Errorf("volume holds %q, want %q", got, tc.text)
			}
		})
	}
}

// A tick copies at most 20 files and 2 MiB across units; the rest wait. A
// file bigger than the byte cap goes alone.
func TestMirrorCaps(t *testing.T) {
	mib := 1 << 20
	for _, tc := range []struct {
		name  string
		files map[string]int // name to size
		want  []int          // files copied on each tick after the one they were written on
	}{
		{"25 small files", func() map[string]int {
			m := map[string]int{}
			for i := range 25 {
				m[fmt.Sprintf("f%02d.md", i)] = 10
			}
			return m
		}(), []int{20, 5, 0}},
		{"over 2 MiB", map[string]int{"a.bin": mib, "b.bin": mib, "c.bin": mib}, []int{2, 1, 0}},
		{"one file over 2 MiB, alone", map[string]int{"a.bin": 3 * mib, "b.md": 10}, []int{1, 1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vol := &bucketFS{}
			p, tr, _ := mirrorPod(t, vol)
			for name, size := range tc.files {
				put(t, p.unitDir(tr.spec), name, make([]byte, size), 1)
			}
			p.mirrorAll()
			if vol.writes != 0 {
				t.Fatalf("%d copied on the tick they were written", vol.writes)
			}
			for i, want := range tc.want {
				before := vol.writes
				p.mirrorAll()
				if got := vol.writes - before; got != want {
					t.Errorf("tick %d copied %d, want %d", i+1, got, want)
				}
			}
		})
	}
}

// When a cell ends its folder is mirrored once more, every changed file
// with no quiet tick and no cap, before its end is recorded.
func TestFinalMirrorBeforeTheEnd(t *testing.T) {
	vol := &bucketFS{}
	p, tr, _ := mirrorPod(t, vol)
	endedFirst := false
	vol.onSave = func(string) { endedFirst = endedFirst || tr.st.Finished() }
	for i := range 30 {
		put(t, p.unitDir(tr.spec), fmt.Sprintf("f%02d.md", i), []byte("x"), 1)
	}
	put(t, p.unitDir(tr.spec), "summary.md", []byte("the answer"), 2) // written just now
	p.finish(t.Context(), tr, 0, "", p.Now())
	if vol.writes != 31 {
		t.Errorf("final mirror wrote %d files, want 31", vol.writes)
	}
	if endedFirst {
		t.Error("the unit showed as ended before its files were on the volume")
	}
	if got, _ := onVolume(t, p, "summary.md"); got != "the answer" || tr.st.State != pool.Done || tr.st.NoAnswer {
		t.Errorf("volume summary %q, state %s, no answer %v", got, tr.st.State, tr.st.NoAnswer)
	}
}

// The pod's own volume writer mirrors on a bucket without handing files to
// the agent user there (no chown or chmod on the volume), and leaves the
// pod's work/ and progress.log alone.
func TestMirrorThroughThePodsWriter(t *testing.T) {
	var chowned []string
	p, tr, _ := mirrorPod(t, nil)
	p.Vol = nil
	p.Chown = func(path string) error { chowned = append(chowned, path); return nil }
	put(t, p.unitDir(tr.spec), "summary.md", []byte("s"), 1)
	put(t, p.unitDir(tr.spec), "work/x.py", []byte("local work"), 1)
	put(t, p.unitDir(tr.spec), "progress.log", []byte("local log"), 1)
	p.mirrorAll()
	p.mirrorAll()
	if got, _ := onVolume(t, p, "summary.md"); got != "s" {
		t.Errorf("summary.md on the volume: %q", got)
	}
	for _, not := range []string{"work/x.py", "progress.log"} {
		if _, ok := onVolume(t, p, not); ok {
			t.Errorf("mirrored %s, the pod's own", not)
		}
	}
	for _, c := range chowned {
		if strings.HasPrefix(c, p.Root) {
			t.Errorf("chown on the volume: %s", c)
		}
	}
}

// A unit's folder: local on a bucket, filled from the volume (a retry's
// note, the last attempt's files) and named in its environment; on the
// volume, as before, where the volume can rename.
func TestUnitFolderByTraits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		vol    *pool.VolumeTraits
		mirror bool
	}{{"modal", nil, false}, {"bucket", &bucket, true}} {
		t.Run(tc.name, func(t *testing.T) {
			fl := &fakeLauncher{}
			p := &Pod{Spec: pool.Spec{Pool: "p", Sandbox: "box", Volume: tc.vol}, Root: t.TempDir(), Local: t.TempDir(), Units: t.TempDir(), Tmux: fl}
			p.defaults()
			a := pool.Agent{Name: "c-u-2", Campaign: "c", Unit: "u", Dir: t.TempDir()}
			put(t, p.volUnitDir(a), pool.SteerFile, []byte("retry note"), 1)
			p.start(t.Context(), a)
			env := fl.env[a.Name]
			want := p.volUnitDir(a)
			if tc.mirror {
				want = filepath.Join(p.Units, "u")
			}
			if env["LATTICE_UNIT_DIR"] != want || (env[UnitVolumeEnv] != "") != tc.mirror {
				t.Errorf("unit dir %q (volume %q), want %q", env["LATTICE_UNIT_DIR"], env[UnitVolumeEnv], want)
			}
			if b, err := os.ReadFile(filepath.Join(want, pool.SteerFile)); err != nil || string(b) != "retry note" {
				t.Errorf("steer.md in the unit's folder: %q %v", b, err)
			}
			if es, _ := os.ReadDir(p.Units); (len(es) > 0) != tc.mirror {
				t.Errorf("local unit folders %d, want some: %v", len(es), tc.mirror)
			}
			p.mirrorAll()
			p.mirrorAll() // a seeded file counts as copied: nothing to write back
		})
	}
}

// Evidence in a mirrored unit's local folder is named by its copy on the
// volume; any other path is left as it is.
func TestSharedPath(t *testing.T) {
	t.Setenv("LATTICE_UNIT_DIR", "/home/agent/units/u")
	t.Setenv(UnitVolumeEnv, "/lattice/runs/c/units/u")
	for in, want := range map[string]string{
		"/home/agent/units/u/fit.csv":   "/lattice/runs/c/units/u/fit.csv",
		"/home/agent/units/u/a/b.txt":   "/lattice/runs/c/units/u/a/b.txt",
		"/home/agent/units/u2/x":        "/home/agent/units/u2/x",
		"/lattice/runs/c/units/u/x.csv": "/lattice/runs/c/units/u/x.csv",
		"":                              "",
	} {
		if got := SharedPath(in); got != want {
			t.Errorf("SharedPath(%q) = %q, want %q", in, got, want)
		}
	}
	t.Setenv(UnitVolumeEnv, "")
	if got := SharedPath("/home/agent/units/u/x"); got != "/home/agent/units/u/x" {
		t.Errorf("not mirrored: %q", got)
	}
}

// End to end on this machine's tmux: a pod on a bucket volume runs a fake
// unit that writes summary.md in $LATTICE_UNIT_DIR and exits; the file is
// on the volume and the unit is done with an answer.
func TestMirrorEndToEnd(t *testing.T) {
	p, root := newPod(t, pool.Agent{Name: "c-u-1", Campaign: "c", Unit: "u",
		Argv: []string{"sh", "-c", `printf 'found it' > "$LATTICE_UNIT_DIR/summary.md"; exit 0`}})
	b := bucket
	p.Spec.Volume, p.Units = &b, t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := p.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v", err)
	}
	if got, ok := onVolume(t, p, "summary.md"); !ok || got != "found it" {
		t.Errorf("summary.md on the volume: %q %v", got, ok)
	}
	st, ok := readStatus(t, root, "c-u-1")
	if !ok || st.State != pool.Done || st.NoAnswer {
		t.Errorf("status %+v, want done with an answer", st)
	}
}

// A tick's budget reaches the answers first: summary.md, then the other
// top-level .md files, before files that sort ahead of them by name.
func TestMirrorAnswersFirst(t *testing.T) {
	vol := &bucketFS{}
	p, tr, _ := mirrorPod(t, vol)
	var order []string
	vol.onSave = func(path string) { order = append(order, filepath.Base(path)) }
	for i := range 25 {
		put(t, p.unitDir(tr.spec), fmt.Sprintf("a/f%02d.txt", i), []byte("x"), 1)
	}
	put(t, p.unitDir(tr.spec), "report.md", []byte("r"), 1)
	put(t, p.unitDir(tr.spec), "summary.md", []byte("s"), 1)
	p.mirrorAll() // the tick they were written on: nothing yet
	p.mirrorAll()
	if len(order) != mirrorMaxFiles || order[0] != "summary.md" || order[1] != "report.md" {
		t.Errorf("first tick copied %v, want summary.md, report.md, then the rest up to %d", order, mirrorMaxFiles)
	}
}
