package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// `lattice pool check` is a pool command in the usage text, and bad flags
// are refused before any sandbox starts (a nil Ctl would panic past them).
func TestPoolCheckCommand(t *testing.T) {
	if poolCmds["check"] == nil || !strings.Contains(poolUsage, "check <pool> [--import mod ...] [--path p ...] [--write dir ...]") {
		t.Fatal("pool check is not a listed pool command")
	}
	if err := poolArgs("check", strings.Fields(strings.TrimPrefix(poolExamples["check"], "lattice pool check "))); err != nil || !strings.Contains(poolExamples["check"], "--write /") {
		t.Errorf("the check example %q: %v; want one with --write that the usage accepts", poolExamples["check"], err)
	}
	for _, args := range [][]string{{"--import", "os;rm"}, {"--path", "rel"}, {"--write", "rel"}, {"--write", "/a b"}, {"stray"}} {
		if err := poolCheck(t.Context(), nil, args); err == nil {
			t.Errorf("pool check %v: want an error", args)
		}
	}
	// Any error but an exitCode exits 1 (main), so a ✗ must not be one.
	if _, ok := errors.AsType[exitCode](poolctl.ErrCheckFailed); ok {
		t.Error("a failed check carries its own exit code; want 1")
	}
}

// checkBox is the sandbox a pool check runs in, for tests: a command with
// one of fail's words in it exits 1 printing that output, and so does one
// the units' user runs (su) to make a file in a directory of rootDirs,
// which root made and owns; the rest exit 0.
type checkBox struct {
	fail             map[string]string
	rootDirs         []string
	started, stopped int
}

func (b *checkBox) StartCheck(context.Context) (string, error) {
	b.started++
	return "sb-check", nil
}

func (b *checkBox) Exec(_ context.Context, _ string, argv []string, o pool.ExecOpts) (int, error) {
	cmd := strings.Join(argv, " ")
	stderr := o.Stderr
	for _, d := range b.rootDirs {
		if argv[0] == "su" && strings.Contains(cmd, "f="+d+"/.lattice-check-") {
			_, _ = io.WriteString(stderr, "sh: 1: cannot create "+d+"/.lattice-check-7: Permission denied") // as below
			return 1, nil
		}
	}
	for word, out := range b.fail {
		if strings.Contains(cmd, word) {
			_, _ = io.WriteString(stderr, out) // a strings.Builder underneath: it cannot fail
			return 1, nil
		}
	}
	return 0, nil
}

func (b *checkBox) Volume() pool.VolumeTraits { return pool.FullVolume }

func (b *checkBox) Terminate(context.Context, string) error {
	b.stopped++
	return nil
}

// checkCtl is pool p's Ctl with box as its check sandbox.
func checkCtl(t *testing.T, box *checkBox) *poolctl.Ctl {
	t.Helper()
	return &poolctl.Ctl{Cfg: pool.Config{Name: "p"}, Dir: t.TempDir(), Sandbox: box}
}

// `lattice pool check` from its checks to its exit: every check passing
// exits 0; one command exiting non-zero in the sandbox prints a ✗ with its
// fix and exits 1. The sandbox is stopped either way.
func TestPoolCheckEndToEnd(t *testing.T) {
	pf := pool.Preflight{Imports: []string{"numpy", "wsp_kit"}, Paths: []string{"/lattice/data"}}
	for _, tc := range []struct {
		name string
		fail map[string]string
		want []string // lines the output must hold
		exit int
	}{
		{"all pass", nil, []string{"pool p: checking one worker sandbox", "✓ /lattice is writable", "✓ /lattice/runs is writable by the units' user (agent)", "✓ python imports wsp_kit", "✓ /lattice/data exists"}, 0},
		{"a module is missing", map[string]string{"import wsp_kit": "ModuleNotFoundError: No module named 'wsp_kit'"},
			[]string{"✓ python imports numpy", "✗ python imports wsp_kit: ModuleNotFoundError: No module named 'wsp_kit'", "    fix: install it in the pool's image"}, 1},
		{"the units' user cannot write", map[string]string{"exec su": "sh: 1: cannot create /lattice/runs/.lattice-check-9: Permission denied"},
			[]string{"✓ /lattice is writable", "✗ /lattice/runs is writable by the units' user (agent): sh: 1: cannot create /lattice/runs/.lattice-check-9: Permission denied", "    fix: units run as the user agent"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			box := &checkBox{fail: tc.fail}
			var out strings.Builder
			err := checkPool(t.Context(), checkCtl(t, box), "/lattice/bin/lattice-abc", pf, &out)
			for _, w := range tc.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("output lacks %q:\n%s", w, out.String())
				}
			}
			if got := exitStatus(err); got != tc.exit {
				t.Errorf("exit %d (%v), want %d", got, err, tc.exit)
			}
			if tc.exit != 0 && !errors.Is(err, poolctl.ErrCheckFailed) {
				t.Errorf("err %v, want a failed check", err)
			}
			if box.started != 1 || box.stopped != 1 {
				t.Errorf("sandboxes: %d started, %d stopped, want one of each", box.started, box.stopped)
			}
		})
	}
}

// exitStatus is the status main exits with for a command's error.
func exitStatus(err error) int {
	if err == nil {
		return 0
	}
	if code, ok := errors.AsType[exitCode](err); ok {
		return int(code)
	}
	return 1
}

// refusedRun is one `lattice campaign run` of a 50-unit campaign c1 for
// admiral adm, whose file has the preflight line and whose check sandbox
// is box: what it printed, its error, and the reports it filed as
// "owner id state: text". The home it ran in is $LATTICE_HOME.
func refusedRun(t *testing.T, preflight string, box *checkBox) (out string, reports []string, err error) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
	file := filepath.Join(home, "c.toml")
	text := "[campaign]\npool = \"p\"\n" + preflight + "\n[unit.fit]\ncount = \"50\"\ncmd = \"true\"\n"
	if werr := os.WriteFile(file, []byte(text), 0o644); werr != nil {
		t.Fatal(werr)
	}
	oldRun, oldReport := runPreflight, fileReport
	t.Cleanup(func() { runPreflight, fileReport = oldRun, oldReport })
	if box != nil {
		runPreflight = func(ctx context.Context, spec campaign.Spec, w io.Writer) error {
			return checkPool(ctx, checkCtl(t, box), "/lattice/bin/lattice-abc", *spec.Preflight, w)
		}
	}
	fileReport = func(owner, id, state, text string) error {
		reports = append(reports, owner+" "+id+" "+state+": "+text)
		return nil
	}
	out = captureOut(t, func() error {
		err = cmdCampaign([]string{"run", file, "--id", "c1", "--admiral", "adm"})
		return nil
	})
	return out, reports, err
}

const refusedTail = "No unit started. Fix what is marked ✗ in the pool's image or volume, then start the campaign again under the same name."

// A campaign whose preflight fails does not fan out: `lattice campaign
// run` exits 1 after the check sandbox and starts nothing else, makes no
// campaign, and tells the admiral that started it which checks failed (a
// run started through lattice_pool is detached, so its output reaches no
// one). Asking about the id afterwards gives the same reason. A missing
// module refuses it, and so does a directory the units' user cannot write
// in though it exists.
func TestCampaignRunRefusesOnAFailedPreflight(t *testing.T) {
	for _, tc := range []struct {
		name, preflight string
		box             *checkBox
		passed          []string // ✓ lines the output holds
		report          string   // after "campaign c1 did not start: preflight failed\n", before the last line
	}{
		{"a module is missing", `preflight = { imports = ["numpy", "wsp_kit"], paths = ["/lattice/data"] }`,
			&checkBox{fail: map[string]string{"import wsp_kit": "ModuleNotFoundError: No module named 'wsp_kit'"}},
			[]string{"✓ python imports numpy", "✓ /lattice/data exists"},
			"✗ python imports wsp_kit: ModuleNotFoundError: No module named 'wsp_kit'\n" +
				"    fix: install it in the pool's image: add its pip install to the pool's setup, for the agent user's python3\n"},
		{"root made the directory the units write in", `preflight = { paths = ["/lattice/data"], writes = ["/lattice/data"] }`,
			&checkBox{rootDirs: []string{"/lattice/data"}},
			[]string{"✓ /lattice/data exists", "✓ /lattice/runs is writable by the units' user (agent)"},
			"✗ agent can write /lattice/data: sh: 1: cannot create /lattice/data/.lattice-check-7: Permission denied\n" +
				"    fix: units run as the user agent, and it cannot write there: create the directory, or chown it to agent, in the pool's setup (RUN mkdir -p /lattice/data && chown agent /lattice/data); a directory on the volume (under /lattice) is not the image's: chown it there once from a running sandbox, lattice pool exec <pool> <agent> -- chown agent /lattice/data\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, reports, err := refusedRun(t, tc.preflight, tc.box)
			home := os.Getenv("LATTICE_HOME")
			if exitStatus(err) != 1 || !errors.Is(err, poolctl.ErrCheckFailed) || !strings.Contains(err.Error(), "no unit started") {
				t.Fatalf("err %v, want a refusal that exits 1", err)
			}
			for _, w := range append(tc.passed, strings.SplitN(tc.report, "\n", 2)[0]) {
				if !strings.Contains(out, w) {
					t.Errorf("output lacks %q:\n%s", w, out)
				}
			}
			if strings.Contains(out, "campaign c1: started") {
				t.Errorf("output says the campaign started:\n%s", out)
			}
			if _, serr := os.Stat(campaign.Dir(home, "c1")); !os.IsNotExist(serr) {
				t.Errorf("the campaign's directory exists (%v): it was made though the preflight failed", serr)
			}
			if tc.box.started != 1 || tc.box.stopped != 1 {
				t.Errorf("sandboxes: %d started, %d stopped, want only the check's", tc.box.started, tc.box.stopped)
			}
			why := "campaign c1 did not start: preflight failed\n" + tc.report + refusedTail
			if !slices.Equal(reports, []string{"adm c1 blocked: " + why}) {
				t.Errorf("reports:\n%s\nwant one:\nadm c1 blocked: %s", strings.Join(reports, "\n--\n"), why)
			}
			if kept := campaign.Refusal(home, "c1"); kept != why {
				t.Errorf("kept reason %q, want the report's text", kept)
			}
		})
	}
}

// A preflight that cannot run at all is the same refusal, with its cause.
func TestCampaignRunRefusesWhenItsPreflightCannotRun(t *testing.T) {
	old := runPreflight
	t.Cleanup(func() { runPreflight = old })
	runPreflight = func(context.Context, campaign.Spec, io.Writer) error { return errors.New("modal: connect: no token") }
	_, reports, err := refusedRun(t, `preflight = { imports = ["numpy"] }`, nil)
	if exitStatus(err) != 1 || len(reports) != 1 || !strings.HasPrefix(reports[0], "adm c1 blocked: campaign c1 did not start: its preflight could not run: modal: connect: no token") {
		t.Errorf("err %v, reports %q: want one report of a preflight that could not run", err, reports)
	}
}

// A preflight the person who started the campaign interrupts is not a
// refusal: no report is filed and no reason kept.
func TestCampaignPreflightInterruptedTellsNoOne(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	oldRun, oldReport := runPreflight, fileReport
	t.Cleanup(func() { runPreflight, fileReport = oldRun, oldReport })
	ctx, cancel := context.WithCancel(t.Context())
	runPreflight = func(ctx context.Context, _ campaign.Spec, _ io.Writer) error {
		cancel() // Ctrl-C while the check sandbox starts
		return ctx.Err()
	}
	reports := 0
	fileReport = func(string, string, string, string) error {
		reports++
		return nil
	}
	spec := campaign.Spec{Pool: "p", Preflight: &pool.Preflight{Imports: []string{"numpy"}}}
	if err := preflight(ctx, spec, "c1", "adm"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want the interruption", err)
	}
	if reports != 0 || campaign.Refusal(home, "c1") != "" {
		t.Errorf("%d reports, kept reason %q: want neither", reports, campaign.Refusal(home, "c1"))
	}
}
