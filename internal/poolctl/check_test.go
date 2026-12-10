package poolctl

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

func TestParseCheckArgs(t *testing.T) {
	for _, tc := range []struct {
		args    string
		want    pool.Preflight
		wantErr bool
	}{
		{"", pool.Preflight{}, false},
		{"--import wsp_kit --import vllm.entrypoints --path /lattice/data", pool.Preflight{Imports: []string{"wsp_kit", "vllm.entrypoints"}, Paths: []string{"/lattice/data"}}, false},
		{"--write /lattice/data --write /opt/cache-1/x.d", pool.Preflight{Writes: []string{"/lattice/data", "/opt/cache-1/x.d"}}, false},
		{"--write data", pool.Preflight{}, true},
		{"--write /lattice/$(id)", pool.Preflight{}, true},
		{"--write /lattice/a;b", pool.Preflight{}, true},
		{"--write /", pool.Preflight{}, true},
		{"--import os;rm", pool.Preflight{}, true},
		{"--path data", pool.Preflight{}, true},
		{"extra", pool.Preflight{}, true},
		{"--nope x", pool.Preflight{}, true},
	} {
		got, err := ParseCheckArgs(strings.Fields(tc.args))
		if (err != nil) != tc.wantErr {
			t.Errorf("%q: err %v, want error %v", tc.args, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && (!slices.Equal(got.Imports, tc.want.Imports) || !slices.Equal(got.Paths, tc.want.Paths) || !slices.Equal(got.Writes, tc.want.Writes)) {
			t.Errorf("%q: %+v, want %+v", tc.args, got, tc.want)
		}
	}
}

const agentCanWrite = "✓ /lattice/runs is writable by the units' user (agent)"

// Each check runs in the sandbox in order; a failed one carries its output
// and fix, and the lines say ✓ or ✗.
func TestRunChecks(t *testing.T) {
	pf := pool.Preflight{Imports: []string{"numpy", "wsp_kit"}, Paths: []string{"/lattice/data"}}
	fail := map[string]string{ // a word of the command to its failing output
		"nvidia-smi": "sh: nvidia-smi: not found",
		"wsp_kit":    "Traceback (most recent call last):\nModuleNotFoundError: No module named 'wsp_kit'",
	}
	var ran []string
	exec := func(_ context.Context, argv []string) (int, string, error) {
		cmd := strings.Join(argv, " ")
		ran = append(ran, cmd)
		if strings.Contains(cmd, "/lattice/data") {
			return 0, "", errors.New("exec: stream closed")
		}
		for word, out := range fail {
			if strings.Contains(cmd, word) {
				return 1, out, nil
			}
		}
		return 0, "ok", nil
	}
	for _, tc := range []struct {
		name  string
		gpu   bool
		lines []string
	}{
		{"cpu pool", false, []string{"✓ /lattice is writable", agentCanWrite, "✓ the lattice binary runs", "✓ python imports numpy",
			"✗ python imports wsp_kit: ModuleNotFoundError: No module named 'wsp_kit'", "✗ /lattice/data exists: exec: stream closed"}},
		{"gpu pool", true, []string{"✓ /lattice is writable", agentCanWrite, "✓ the lattice binary runs", "✗ nvidia-smi works: sh: nvidia-smi: not found",
			"✓ python imports numpy", "✗ python imports wsp_kit: ModuleNotFoundError: No module named 'wsp_kit'", "✗ /lattice/data exists: exec: stream closed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran = nil
			cs := runChecks(t.Context(), exec, probes("/lattice/bin/lattice-abc", tc.gpu, pf, pool.FullVolume))
			var out strings.Builder
			if WriteChecks(&out, cs) {
				t.Error("WriteChecks: all passed, want a failure")
			}
			var got []string
			for l := range strings.SplitSeq(strings.TrimSpace(out.String()), "\n") {
				if !strings.HasPrefix(l, "    fix: ") {
					got = append(got, l)
				}
			}
			if !slices.Equal(got, tc.lines) {
				t.Errorf("lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.lines, "\n"))
			}
			if n := strings.Count(out.String(), "    fix: "); n != len(tc.lines)-strings.Count(strings.Join(tc.lines, "\n"), "✓") {
				t.Errorf("%d fix lines for %d failures", n, len(tc.lines))
			}
			if !strings.Contains(ran[2], "/lattice/bin/lattice-abc") {
				t.Errorf("the binary check ran %q, want the volume's binary", ran[2])
			}
		})
	}
	var out strings.Builder
	if !WriteChecks(&out, []Check{{Name: "a", OK: true}}) || out.String() != "✓ a\n" {
		t.Errorf("all passed: %q", out.String())
	}
}

// fakeSandbox is the check's sandbox: a command with one of fail's words
// in it exits 1 printing that output, and so does one the units' user runs
// (su) to make a file in a directory of rootDirs, which root made and
// owns; the rest exit 0.
type fakeSandbox struct {
	startErr         error
	fail             map[string]string
	rootDirs         []string
	ran              []string
	started, stopped []string
}

func (f *fakeSandbox) StartCheck(context.Context) (string, error) {
	if f.startErr != nil {
		return "", f.startErr
	}
	f.started = append(f.started, "sb-check")
	return "sb-check", nil
}

func (f *fakeSandbox) Exec(_ context.Context, _ string, argv []string, o pool.ExecOpts) (int, error) {
	cmd := strings.Join(argv, " ")
	f.ran = append(f.ran, cmd)
	stderr := o.Stderr
	for _, d := range f.rootDirs {
		if argv[0] == "su" && strings.Contains(cmd, "f="+d+"/.lattice-check-") {
			_, _ = io.WriteString(stderr, "sh: 1: cannot create "+d+"/.lattice-check-7: Permission denied") // as below
			return 1, nil
		}
	}
	for word, out := range f.fail {
		if strings.Contains(cmd, word) {
			_, _ = io.WriteString(stderr, out) // a strings.Builder underneath: it cannot fail
			return 1, nil
		}
	}
	return 0, nil
}

func (f *fakeSandbox) Volume() pool.VolumeTraits { return pool.FullVolume }

func (f *fakeSandbox) Terminate(_ context.Context, id string) error {
	f.stopped = append(f.stopped, id)
	return nil
}

// stagingSandbox is a check sandbox on a relay pool: the binary is put in
// it before the checks run.
type stagingSandbox struct {
	*fakeSandbox
	staged []string
}

func (s *stagingSandbox) StageBinary(_ context.Context, id, bin string) error {
	s.staged = append(s.staged, id+" "+bin)
	return nil
}

// On a relay pool the check sandbox gets the binary before its checks.
func TestCtlCheckStagesBinary(t *testing.T) {
	sb := &stagingSandbox{fakeSandbox: &fakeSandbox{}}
	c := &Ctl{Cfg: pool.Config{Name: "p"}, Dir: t.TempDir(), Sandbox: sb}
	if _, err := c.Check(t.Context(), "/lattice/bin/lattice-abc", pool.Preflight{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sb.staged, []string{"sb-check /lattice/bin/lattice-abc"}) {
		t.Errorf("staged %v", sb.staged)
	}
}

// Check from start to stop on a fake sandbox: a command's exit status
// decides its ✓ or ✗, the sandbox is stopped whatever the checks said, and
// the volume is written to as the units' user, not only as root.
func TestCtlCheck(t *testing.T) {
	pf := pool.Preflight{Imports: []string{"numpy"}, Paths: []string{"/lattice/data"}}
	denied := "sh: 1: cannot create /lattice/runs/.lattice-check-7: Permission denied"
	for _, tc := range []struct {
		name     string
		cfg      pool.Config
		fail     map[string]string
		rootDirs []string
		writes   []string
		startErr error
		failed   []string // the ✗ lines
		checks   int
	}{
		{name: "all pass", cfg: pool.Config{Name: "p"}, checks: 5},
		{name: "a directory the units' user can write", cfg: pool.Config{Name: "p"}, writes: []string{"/lattice/out"}, checks: 6},
		{name: "a directory root made is there, and not the units' user's to write", cfg: pool.Config{Name: "p"}, rootDirs: []string{"/lattice/data"}, writes: []string{"/lattice/data", "/lattice/out"},
			failed: []string{"✗ agent can write /lattice/data: sh: 1: cannot create /lattice/data/.lattice-check-7: Permission denied"}, checks: 7},
		{name: "root writes the volume, the units' user cannot", cfg: pool.Config{Name: "p"}, fail: map[string]string{"su -s /bin/sh \"$1\"": denied},
			failed: []string{"✗ /lattice/runs is writable by the units' user (agent): " + denied}, checks: 5},
		{name: "a gpu pool without a driver", cfg: pool.Config{Name: "p", WorkerGPU: "A10G"}, fail: map[string]string{"nvidia-smi": "sh: 1: nvidia-smi: not found"},
			failed: []string{"✗ nvidia-smi works: sh: 1: nvidia-smi: not found"}, checks: 6},
		{name: "a missing module and path", cfg: pool.Config{Name: "p"}, fail: map[string]string{"import numpy": "ModuleNotFoundError: No module named 'numpy'", "test -e": ""},
			failed: []string{"✗ python imports numpy: ModuleNotFoundError: No module named 'numpy'", "✗ /lattice/data exists"}, checks: 5},
		{name: "no sandbox", cfg: pool.Config{Name: "p"}, startErr: errors.New("modal: no capacity")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sb := &fakeSandbox{fail: tc.fail, rootDirs: tc.rootDirs, startErr: tc.startErr}
			c := &Ctl{Cfg: tc.cfg, Dir: t.TempDir(), Sandbox: sb}
			pf := pf
			pf.Writes = tc.writes
			cs, err := c.Check(t.Context(), "/lattice/bin/lattice-abc", pf)
			if tc.startErr != nil {
				if !errors.Is(err, tc.startErr) || len(sb.stopped) != 0 {
					t.Fatalf("err %v, stopped %v: want the start's error and nothing to stop", err, sb.stopped)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(cs) != tc.checks || len(sb.ran) != tc.checks {
				t.Errorf("%d checks from %d commands, want %d", len(cs), len(sb.ran), tc.checks)
			}
			if !slices.Equal(sb.started, []string{"sb-check"}) || !slices.Equal(sb.stopped, sb.started) {
				t.Errorf("started %v, stopped %v: want one sandbox, stopped", sb.started, sb.stopped)
			}
			var out strings.Builder
			if ok := WriteChecks(&out, cs); ok != (len(tc.failed) == 0) {
				t.Errorf("all passed = %v with failures %v:\n%s", ok, tc.failed, out.String())
			}
			var failed []string
			for l := range strings.SplitSeq(out.String(), "\n") {
				if strings.HasPrefix(l, "✗") {
					failed = append(failed, l)
				}
			}
			if !slices.Equal(failed, tc.failed) {
				t.Errorf("failed:\n%s\nwant:\n%s", strings.Join(failed, "\n"), strings.Join(tc.failed, "\n"))
			}
			if n := strings.Count(out.String(), "    fix: "); n != len(tc.failed) {
				t.Errorf("%d fix lines for %d failures:\n%s", n, len(tc.failed), out.String())
			}
			if len(tc.failed) > 0 && strings.Contains(tc.failed[0], "write") && !strings.Contains(out.String(), "    fix: units run as the user agent, and it c") {
				t.Errorf("the fix does not say who could not write:\n%s", out.String())
			}
			if len(tc.rootDirs) > 0 {
				for _, w := range []string{"✓ /lattice/data exists", "✓ agent can write /lattice/out", "create the directory, or chown it to agent, in the pool's setup"} {
					if !strings.Contains(out.String(), w) {
						t.Errorf("output lacks %q:\n%s", w, out.String())
					}
				}
			}
		})
	}
}

// On a volume without modes (Daytona's) the units' folder is made, not
// chmodded, which that volume refuses; no check writes with touch, whose
// change of times it refuses too. A full volume keeps the chmod.
func TestProbesFollowTheVolume(t *testing.T) {
	bare := pool.VolumeTraits{}
	for _, tc := range []struct {
		name  string
		vol   pool.VolumeTraits
		chmod bool
	}{
		{"full volume", pool.FullVolume, true},
		{"volume without modes", bare, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := probes("/lattice/bin/lattice-abc", false, pool.Preflight{Writes: []string{"/lattice/out"}}, tc.vol)
			all := ""
			for _, p := range ps {
				all += strings.Join(p.argv, " ") + "\n"
			}
			if got := strings.Contains(all, "chmod 1777"); got != tc.chmod {
				t.Errorf("chmod 1777 in the checks = %v, want %v:\n%s", got, tc.chmod, all)
			}
			if strings.Contains(all, "touch") {
				t.Errorf("a check writes with touch:\n%s", all)
			}
		})
	}
}
