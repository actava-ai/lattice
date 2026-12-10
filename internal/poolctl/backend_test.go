package poolctl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// fakeBackend is a pool.Backend in memory: poolctl needs no provider
// package to be driven. It records what it was asked to do.
type fakeBackend struct {
	vol pool.VolumeTraits
	// binExit is the binary check's exit (the check fails by default, so Up
	// uploads); binErr, when set, is the check failing to run instead.
	binExit int
	binErr  error

	mu        sync.Mutex
	execs     [][]string // every exec's argv, hub's and pods' alike
	puts      []string   // every Put's volume path
	refreshes int        // Refresh and RefreshHub calls
	specs     []pool.Spec
}

var _ pool.Backend = (*fakeBackend)(nil)

func (f *fakeBackend) Hub(context.Context) (string, error)        { return "hub-1", nil }
func (f *fakeBackend) StartCheck(context.Context) (string, error) { return "check-1", nil }
func (f *fakeBackend) Running(context.Context) (map[string]bool, error) {
	return map[string]bool{}, nil
}
func (f *fakeBackend) Idle(context.Context) ([]string, bool, error)        { return nil, false, nil }
func (f *fakeBackend) Terminate(context.Context, string) error             { return nil }
func (f *fakeBackend) Get(context.Context, string, string, string) error   { return nil }
func (f *fakeBackend) SetCellEnv(context.Context, map[string]string) error { return nil }
func (f *fakeBackend) Volume() pool.VolumeTraits                           { return f.vol }
func (f *fakeBackend) Close()                                              {}
func (f *fakeBackend) Refresh(context.Context, string) error               { return f.refresh() }
func (f *fakeBackend) RefreshHub(context.Context, string) error            { return f.refresh() }
func (f *fakeBackend) Put(_ context.Context, _, _, path string) error {
	f.record(&f.puts, path)
	return nil
}
func (f *fakeBackend) StartPod(_ context.Context, box string, p pool.PodStart) (string, error) {
	var s pool.Spec
	if err := json.Unmarshal(p.Spec, &s); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs = append(f.specs, s)
	return "sb-" + box, nil
}

// Exec answers every command with success but `test` and the binary's
// check, which answer binExit (or binErr).
func (f *fakeBackend) Exec(_ context.Context, _ string, argv []string, o pool.ExecOpts) (int, error) {
	f.mu.Lock()
	f.execs = append(f.execs, argv)
	f.mu.Unlock()
	if f.binErr != nil && len(argv) > 2 && argv[2] == binCheckScript(f.vol) {
		return -1, f.binErr
	}
	if o.Stdin != nil {
		_, _ = io.Copy(io.Discard, o.Stdin) // drained, as a real command would
	}
	if argv[0] == "test" || (len(argv) > 2 && argv[2] == binCheckScript(f.vol)) {
		return f.binExit, nil
	}
	return 0, nil
}

func (f *fakeBackend) refresh() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshes++
	return nil
}

func (f *fakeBackend) record(to *[]string, s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*to = append(*to, s)
}

// scripts is every exec's argv joined, one a line.
func (f *fakeBackend) scripts() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	for _, a := range f.execs {
		b.WriteString(strings.Join(a, " ") + "\n")
	}
	return b.String()
}

var bucket = pool.VolumeTraits{} // a Daytona bucket volume: nothing but whole writes

func fakeCtl(t *testing.T, vol pool.VolumeTraits) (*Ctl, *fakeBackend) {
	t.Helper()
	fb := &fakeBackend{vol: vol, binExit: 1}
	return &Ctl{B: fb, Cfg: pool.Config{Name: "p"}, Dir: t.TempDir()}, fb
}

// Up's binary upload: on a volume that cannot rename or chmod, the binary
// goes straight to its final name, with no mv and no chmod on the volume,
// after removing a copy the check found not whole; a check that could not
// run removes and writes nothing. Modal keeps its test -x.
func TestUpBinaryByTraits(t *testing.T) {
	local := filepath.Join(t.TempDir(), "lattice")
	if err := os.WriteFile(local, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		vol      pool.VolumeTraits
		binExit  int
		binErr   error
		tmpPut   bool
		mv, sync bool
		rm       bool
	}{
		{"modal", pool.FullVolume, 1, nil, true, true, true, false},
		{"bucket, none there", bucket, 1, nil, false, false, false, false},
		{"bucket, not whole", bucket, binNotWhole, nil, false, false, false, true},
		{"bucket, check not heard from", bucket, 0, errors.New("toolbox unreachable"), false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, fb := fakeCtl(t, tc.vol)
			fb.binExit, fb.binErr = tc.binExit, tc.binErr
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			bin, err := c.Up(ctx, local)
			s := fb.scripts()
			if strings.Contains(s, "rm -f ") != tc.rm {
				t.Errorf("execs:\n%s\nwant rm -f of the binary: %v", s, tc.rm)
			}
			if tc.binErr != nil {
				if err == nil || len(fb.puts) != 0 {
					t.Errorf("Up = %v after %d puts; want an error and none", err, len(fb.puts))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(fb.puts) != 1 || strings.Contains(fb.puts[0], ".tmp-") != tc.tmpPut || !strings.HasPrefix(fb.puts[0], bin) {
				t.Errorf("puts %v, want one to %s (temporary name: %v)", fb.puts, bin, tc.tmpPut)
			}
			if strings.Contains(s, "mv ") != tc.mv || strings.Contains(s, "sync /lattice") != tc.sync {
				t.Errorf("execs:\n%s\nwant mv %v, sync %v", s, tc.mv, tc.sync)
			}
			if strings.Contains(s, `chmod 755 "$0"`) != tc.mv { // the volume copy's chmod goes with its mv
				t.Errorf("execs:\n%s\nwant a chmod on the volume: %v", s, tc.mv)
			}
			if !strings.Contains(s, binCheckScript(tc.vol)+" "+bin+" 6 ") {
				t.Errorf("execs:\n%s\nwant the binary checked", s)
			}
			if tc.vol.Rename && binCheckScript(tc.vol) != `test -x "$0"` {
				t.Errorf("modal's check %q, want test -x alone", binCheckScript(tc.vol))
			}
		})
	}
}

// The shell lines that write the volume: no mv, no >>, no chmod, no sync
// where the volume refuses them; tar never restores owners, modes or times.
func TestVolumeScriptsByTraits(t *testing.T) {
	guard := `[ -d "$(dirname "$1")" ] || exit 0; `
	for _, tc := range []struct {
		name   string
		script string
		want   []string
		refuse []string
	}{
		{"put atomic, modal", putAtomicScript(pool.FullVolume), []string{"mv ", "sync /lattice"}, nil},
		{"put atomic, bucket", putAtomicScript(bucket), []string{`cat >"$0"`}, []string{"mv ", ".tmp", "sync"}},
		{"put tree, modal", putTreeScript(pool.FullVolume), []string{"--no-same-owner --no-same-permissions -m", "sync /lattice"}, nil},
		{"put tree, bucket", putTreeScript(bucket), []string{"--no-same-owner --no-same-permissions -m"}, []string{"sync"}},
		{"append, modal", appendScript(pool.FullVolume, guard), []string{`cat >> "$1"`, `chmod 644 "$1"`}, nil},
		{"append, bucket", appendScript(bucket, guard), []string{`cat "$t" >"$1"`}, []string{">>", "chmod", "mv "}},
		{"hub copy, modal", hubCopyScript(pool.FullVolume), []string{`cp "$0" "$1"`}, []string{"chmod"}},
		{"hub copy, bucket", hubCopyScript(bucket), []string{`chmod 755 "$1"`}, []string{`chmod 755 "$0"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, w := range tc.want {
				if !strings.Contains(tc.script, w) {
					t.Errorf("%q lacks %q", tc.script, w)
				}
			}
			for _, r := range tc.refuse {
				if strings.Contains(tc.script, r) {
					t.Errorf("%q has %q", tc.script, r)
				}
			}
		})
	}
}

// Appending without append, run for real: the file ends up with its old
// text and the new, whole; a missing folder writes nothing.
func TestAppendScriptRewrites(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "steer.md")
	if err := os.WriteFile(f, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	script := appendScript(bucket, `[ -d "$(dirname "$1")" ] || exit 0; `)
	for _, path := range []string{f, filepath.Join(dir, "missing", "steer.md")} {
		cmd := execSh(t, script, path, "new\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", path, err, out)
		}
	}
	if b, _ := os.ReadFile(f); string(b) != "old\nnew\n" {
		t.Errorf("file holds %q, want old and new", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "missing")); !os.IsNotExist(err) {
		t.Errorf("a missing folder was made: %v", err)
	}
}

// Writes through the hub carry the traits: PutAtomic, PutTree and
// AppendOnVolume on a bucket run no mv, >>, chmod or sync, and a pod's
// spec names the volume's traits (Modal's spec names none).
func TestCtlWritesByTraits(t *testing.T) {
	for _, tc := range []struct {
		name string
		vol  pool.VolumeTraits
	}{{"modal", pool.FullVolume}, {"bucket", bucket}} {
		t.Run(tc.name, func(t *testing.T) {
			c, fb := fakeCtl(t, tc.vol)
			c.hub = "hub-1"
			ctx := t.Context()
			if err := c.PutAtomic(ctx, []byte("{}"), "/lattice/runs/c/units.json"); err != nil {
				t.Fatal(err)
			}
			if err := c.PutTree(ctx, []byte("tgz"), pool.Root); err != nil {
				t.Fatal(err)
			}
			if err := c.AppendOnVolume(ctx, "/lattice/runs/c/units/u/steer.md", "note"); err != nil {
				t.Fatal(err)
			}
			s := fb.scripts()
			for _, word := range []string{"mv ", ">>", "chmod", "sync"} {
				if strings.Contains(s, word) == (tc.vol == bucket) {
					t.Errorf("execs:\n%s\n%q there: %v, want %v", s, word, strings.Contains(s, word), tc.vol != bucket)
				}
			}
			if _, err := c.startSpecs(ctx, "/lattice/bin/x", []pool.Spec{{Pool: "p", Sandbox: "b1"}}, func(pool.Spec) Box { return Box{} }); err != nil {
				t.Fatal(err)
			}
			if got := fb.specs[0].Traits(); got != tc.vol || (fb.specs[0].Volume == nil) != (tc.vol == pool.FullVolume) {
				t.Errorf("spec traits %+v (named: %v), want %+v", got, fb.specs[0].Volume != nil, tc.vol)
			}
		})
	}
}

// A volume that needs no refresh is never reloaded: not the hub before a
// read, not a box for its cells, not for mail.
func TestNoRefreshByTraits(t *testing.T) {
	for _, tc := range []struct {
		name string
		vol  pool.VolumeTraits
		want bool
	}{{"modal", pool.FullVolume, true}, {"bucket", bucket, false}} {
		t.Run(tc.name, func(t *testing.T) {
			c, fb := fakeCtl(t, tc.vol)
			c.hub = "hub-1"
			ctx := t.Context()
			if err := c.forceReloadHub(ctx); err != nil {
				t.Fatal(err)
			}
			if err := c.ReloadBox(ctx, "sb-1"); err != nil {
				t.Fatal(err)
			}
			if (fb.refreshes > 0) != tc.want {
				t.Errorf("%d refreshes, want some: %v", fb.refreshes, tc.want)
			}
		})
	}
}

// Mail sent from the laptop runs `lattice pod mail` with the volume's
// traits in its environment, where the volume lacks any.
func TestSendCarriesTraits(t *testing.T) {
	for _, tc := range []struct {
		name string
		vol  pool.VolumeTraits
		env  bool
	}{{"modal", pool.FullVolume, false}, {"bucket", bucket, true}} {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(podEnv(tc.vol, []string{"lattice", "pod", "mail"}), " ")
			if strings.Contains(got, pool.VolumeEnv+"=norename") != tc.env {
				t.Errorf("argv %q, want the traits in its env: %v", got, tc.env)
			}
		})
	}
}

// A pool names its provider; one not in the table is refused with the
// known ones.
func TestUnknownProvider(t *testing.T) {
	_, err := openBackend(t.Context(), pool.Config{Name: "p", Provider: "nosuch"})
	if err == nil || !strings.Contains(err.Error(), DefaultProvider) {
		t.Errorf("err %v, want it to name %s", err, DefaultProvider)
	}
}

// execSh is script run by sh with path as $1 and stdin as its input.
func execSh(t *testing.T, script, path, stdin string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sh", "-c", script, "append", path)
	cmd.Stdin = strings.NewReader(stdin)
	return cmd
}

// Every provider a pool's config accepts has an entry in the table.
func TestProvidersMatchConfig(t *testing.T) {
	got := slices.Sorted(maps.Keys(providers))
	if want := slices.Sorted(slices.Values(pool.Providers)); !slices.Equal(got, want) {
		t.Errorf("provider table %v, config accepts %v", got, want)
	}
}

// fittedBackend fits the pool to its account, as Daytona's does.
type fittedBackend struct {
	fakeBackend
	cfg pool.Config
}

func (f *fittedBackend) Fitted() (pool.Config, []string) {
	return f.cfg, []string{"max lowered from 100 to 9"}
}

// New uses the config a backend fitted to its account, and keeps its notes.
func TestNewFitsToTheProvider(t *testing.T) {
	providers["fitted"] = func(_ context.Context, cfg pool.Config) (pool.Backend, error) {
		cfg.Max = 9
		return &fittedBackend{cfg: cfg}, nil
	}
	t.Cleanup(func() { delete(providers, "fitted") })
	cfg := pool.Defaults("p")
	cfg.Provider = "fitted"
	c, err := New(t.Context(), cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if c.Cfg.Max != 9 || len(c.Notes) != 1 {
		t.Errorf("max %d notes %q, want the fitted config", c.Cfg.Max, c.Notes)
	}
}

// The binary's check on a bucket volume passes a whole copy only: a write
// that died partway (shorter) or another binary of the same size exits
// binNotWhole. Modal's is test -x.
func TestBinCheckScript(t *testing.T) {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("no sha256sum here")
	}
	dir := t.TempDir()
	whole := filepath.Join(dir, "lattice")
	if err := os.WriteFile(whole, []byte("the whole binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum, size, err := fileHash(whole)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, body string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, tc := range []struct {
		name string
		vol  pool.VolumeTraits
		path string
		exit int
	}{
		{"whole, bucket", bucket, whole, 0},
		{"whole, modal", pool.FullVolume, whole, 0},
		{"cut short", bucket, write("short", "the whole", 0o644), binNotWhole},
		{"same size, other bytes", bucket, write("other", "the whole BINARY", 0o644), binNotWhole},
		{"missing", bucket, filepath.Join(dir, "none"), 1},
		{"not executable, modal", pool.FullVolume, write("noexec", "the whole binary", 0o644), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "sh", "-c", binCheckScript(tc.vol), tc.path, strconv.FormatInt(size, 10), sum)
			_ = cmd.Run()
			if got := cmd.ProcessState.ExitCode(); got != tc.exit {
				t.Errorf("check exited %d, want %d", got, tc.exit)
			}
		})
	}
	// An image without sha256sum checks the size alone, so a whole copy is
	// not written again on every run.
	noSum := t.TempDir()
	for _, tool := range []string{"sh", "test", "wc"} {
		if p, err := exec.LookPath(tool); err == nil {
			_ = os.Symlink(p, filepath.Join(noSum, tool))
		}
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(noSum, "sh"), "-c", binCheckScript(bucket), whole, strconv.FormatInt(size, 10), "000000000000")
	cmd.Env = []string{"PATH=" + noSum}
	if err := cmd.Run(); err != nil {
		t.Errorf("no sha256sum, size right: %v, want ok", err)
	}
}

// Collect's tar fails the script when tar fails to read a file (2), not
// on a unit's races: a file changed as it was read (1), or removed between
// find and tar (2, with only that said).
func TestCollectScriptTarStatus(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("result"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		tar  string // a fake tar's script; "" is the real tar
		ok   bool
	}{
		{"real tar", "", true},
		{"a file changed as it was read", "echo partial; exit 1", true},
		{"a read error", "echo partial; echo 'tar: ./a.md: Cannot open: Stale file handle' >&2; echo 'tar: Exiting with failure status due to previous errors' >&2; exit 2", false},
		{"a file gone between find and tar", "echo partial; echo 'tar: ./b.md: Cannot stat: No such file or directory' >&2; echo 'tar: Exiting with failure status due to previous errors' >&2; exit 2", true},
		{"a file removed as it was read", "echo partial; echo 'tar: ./b.md: File removed before we read it' >&2; exit 2", true},
		{"a gone file and a read error", "echo partial; echo 'tar: ./b.md: Cannot stat: No such file or directory' >&2; echo 'tar: ./a.md: Read error at byte 0: Stale file handle' >&2; exit 2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "sh", "-c", collectScript, dir, collectMaxFile)
			if tc.tar != "" {
				bin := t.TempDir()
				if err := os.WriteFile(filepath.Join(bin, "tar"), []byte("#!/bin/sh\ncat >/dev/null\n"+tc.tar+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			out, err := cmd.Output()
			if (err == nil) != tc.ok || len(out) == 0 {
				t.Errorf("collect: %v, %d bytes out; want ok %v and output", err, len(out), tc.ok)
			}
		})
	}
}

// Results come home through the hub's `lattice pod pack` on a volume that
// cannot rename; Modal keeps its shell lines.
func TestResultsThroughPackByTraits(t *testing.T) {
	for _, tc := range []struct {
		name string
		vol  pool.VolumeTraits
		pack bool
	}{{"modal", pool.FullVolume, false}, {"bucket", bucket, true}} {
		t.Run(tc.name, func(t *testing.T) {
			c, fb := fakeCtl(t, tc.vol)
			c.hub, c.hubBin = "hub-1", "/usr/local/bin/lattice-abc"
			if _, err := c.Collect(t.Context(), "c1"); err != nil {
				t.Fatal(err)
			}
			if _, err := c.PullTree(t.Context(), "c1", time.Unix(1700000000, 0)); err != nil {
				t.Fatal(err)
			}
			s := fb.scripts()
			if strings.Contains(s, `exec "$2" pod pack`) != tc.pack || strings.Contains(s, "tar -czf") == tc.pack {
				t.Errorf("execs:\n%s\nwant pod pack %v", s, tc.pack)
			}
			if tc.pack && (!strings.Contains(s, "--max-file \"$1\" . "+path.Dir(pool.UnitDir("c1", "x"))+" 262144 /usr/local/bin/lattice-abc") ||
				!strings.Contains(s, "--max-file 1048576 --newer 1700000000")) {
				t.Errorf("execs:\n%s\nwant the limits and the hub's lattice", s)
			}
		})
	}
}
