package pod

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// A cell's last copy that fails is tried again; while files are missing
// its end waits and its status says why. An answer that never arrives ends
// it Failed after answerHold; another file holds it at most endHold. The
// tick's copy keeps trying after the end.
func TestFinalMirrorRetries(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failName string
		fail     int
		ends     []time.Duration // finish at tick0 plus each: the unit ended after it?
		want     []bool
		state    string // its state at the end
	}{
		{"fails once, then is written", "summary.md", 1, []time.Duration{0}, []bool{true}, pool.Done},
		{"answer keeps failing", "summary.md", 1000, []time.Duration{0, endHold, answerHold - time.Second, answerHold}, []bool{false, false, false, true}, pool.Failed},
		{"other file keeps failing", "data.csv", 1000, []time.Duration{0, endHold / 2, endHold}, []bool{false, false, true}, pool.Done},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vol := &bucketFS{fail: tc.fail, failName: tc.failName}
			p, tr, _ := mirrorPod(t, vol)
			put(t, p.unitDir(tr.spec), "summary.md", []byte("the answer"), 1)
			put(t, p.unitDir(tr.spec), "data.csv", []byte("1,2"), 1)
			for i, d := range tc.ends {
				p.finish(t.Context(), tr, 0, "", tick0.Add(d))
				if tr.st.Finished() != tc.want[i] {
					t.Fatalf("finish %d (+%s): ended %v, want %v", i, d, tr.st.Finished(), tc.want[i])
				}
				if !tr.st.Finished() && (!strings.Contains(tr.st.Line, "waiting for its files to reach the volume: "+tc.failName) || !strings.Contains(tr.st.Line, "service unavailable")) {
					t.Errorf("held, with the line %q", tr.st.Line)
				}
			}
			if tr.st.State != tc.state {
				t.Errorf("ended %s (%s), want %s", tr.st.State, tr.st.Line, tc.state)
			}
			if tc.state == pool.Failed && (tr.st.Exit == nil || *tr.st.Exit != -1 || !strings.HasPrefix(tr.st.Line, "its answer did not reach the volume: ")) {
				t.Errorf("failed with exit %v, line %q", tr.st.Exit, tr.st.Line)
			}
			vol.fail = 0
			p.mirrorAll() // an ended unit still behind is copied by the tick
			for _, name := range []string{"summary.md", "data.csv"} {
				if _, ok := onVolume(t, p, name); !ok {
					t.Errorf("%s not on the volume", name)
				}
			}
			if mirrorBehind(tr) {
				t.Error("files still behind after the volume came back")
			}
		})
	}
}

// An answer too big to mirror holds the end like a failed copy, then ends
// the unit Failed, never Done.
func TestHugeAnswerEndsFailed(t *testing.T) {
	p, tr, _ := mirrorPod(t, &bucketFS{})
	sparse(t, filepath.Join(p.unitDir(tr.spec), "summary.md"), mirrorMaxFile+1)
	p.finish(t.Context(), tr, 0, "", tick0)
	if tr.st.Finished() {
		t.Fatalf("ended at once: %s %q", tr.st.State, tr.st.Line)
	}
	p.finish(t.Context(), tr, 0, "", tick0.Add(answerHold))
	if tr.st.State != pool.Failed || !strings.Contains(tr.st.Line, "over the 32 MiB") {
		t.Errorf("state %s, line %q; want failed, too big", tr.st.State, tr.st.Line)
	}
}

// sparse makes a file of size at path that takes no real disk.
func sparse(t *testing.T, path string, size int64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}

// A copy that keeps failing is logged once per file, not every tick.
func TestMirrorLogsAFailureOnce(t *testing.T) {
	vol := &bucketFS{fail: 1000}
	p, tr, _ := mirrorPod(t, vol)
	var buf bytes.Buffer
	p.Log = slog.New(slog.NewTextHandler(&buf, nil))
	put(t, p.unitDir(tr.spec), "a.md", []byte("a"), 1)
	put(t, p.unitDir(tr.spec), "b.md", []byte("b"), 1)
	for range 5 {
		p.mirrorAll()
	}
	if n := strings.Count(buf.String(), "mirror unit file"); n != 2 {
		t.Errorf("%d warnings for 2 failing files over 5 ticks:\n%s", n, buf.String())
	}
}

// A file over the per-file limit stays local, logged once; the rest go.
func TestMirrorLeavesHugeFiles(t *testing.T) {
	vol := &bucketFS{}
	p, tr, _ := mirrorPod(t, vol)
	var buf bytes.Buffer
	p.Log = slog.New(slog.NewTextHandler(&buf, nil))
	sparse(t, filepath.Join(p.unitDir(tr.spec), "huge.bin"), mirrorMaxFile+1)
	put(t, p.unitDir(tr.spec), "summary.md", []byte("s"), 1)
	for range 4 {
		p.mirrorAll()
	}
	p.finish(t.Context(), tr, 0, "", tick0)
	if _, ok := onVolume(t, p, "huge.bin"); ok {
		t.Error("a file over the limit was mirrored")
	}
	if _, ok := onVolume(t, p, "summary.md"); !ok || !tr.st.Finished() {
		t.Errorf("summary.md on the volume %v, ended %v", ok, tr.st.Finished())
	}
	if n := strings.Count(buf.String(), "too big to mirror"); n != 1 {
		t.Errorf("%d warnings for the huge file", n)
	}
}

// A steer note that cannot be copied into the local folder fails the
// start, so a retry's note is never lost; another file only warns.
func TestSeedFailsOnTheSteerNote(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads an unreadable file")
	}
	for _, tc := range []struct {
		file   string
		starts bool
	}{{pool.SteerFile, false}, {"notes.md", true}} {
		t.Run(tc.file, func(t *testing.T) {
			b := bucket
			p := &Pod{Spec: pool.Spec{Pool: "p", Sandbox: "box", Volume: &b}, Root: t.TempDir(), Local: t.TempDir(), Units: t.TempDir(), Tmux: &fakeLauncher{}}
			p.defaults()
			a := pool.Agent{Name: "c-u-3", Campaign: "c", Unit: "u", Dir: t.TempDir()}
			put(t, p.volUnitDir(a), tc.file, []byte("note"), 1)
			if err := os.Chmod(filepath.Join(p.volUnitDir(a), tc.file), 0); err != nil {
				t.Fatal(err)
			}
			p.start(t.Context(), a)
			st := p.byName[a.Name].st
			if failed := st.State == pool.Failed; failed == tc.starts {
				t.Errorf("state %s (%s), want started: %v", st.State, st.Line, tc.starts)
			}
		})
	}
}

// The end copies of one tick share a cap across units: a big folder's
// last copy holds its end, and the next unit's, until later ticks have
// copied the rest; then both end.
func TestEndCopiesAreCappedPerTick(t *testing.T) {
	p, big, _ := mirrorPod(t, &bucketFS{})
	p.start(t.Context(), pool.Agent{Name: "c-v-1", Campaign: "c", Unit: "v", Dir: t.TempDir()})
	small := p.byName["c-v-1"]
	put(t, p.unitDir(big.spec), "summary.md", []byte("big"), 1)
	for i := range endMaxFiles + 50 {
		put(t, p.unitDir(big.spec), fmt.Sprintf("out/%03d.txt", i), []byte("x"), 1)
	}
	put(t, p.unitDir(small.spec), "summary.md", []byte("small"), 1)
	for i, want := range []bool{false, true} {
		p.ends = endBudget() // a tick
		p.finish(t.Context(), big, 0, "", tick0.Add(time.Duration(i)*time.Second))
		p.finish(t.Context(), small, 0, "", tick0.Add(time.Duration(i)*time.Second))
		for _, tr := range []*tracked{big, small} {
			if tr.st.Finished() != want {
				t.Fatalf("tick %d: %s ended %v, want %v (%q)", i, tr.spec.Name, tr.st.Finished(), want, tr.st.Line)
			}
			if !want && !strings.Contains(tr.st.Line, endTurn) {
				t.Errorf("tick %d: %s held with the line %q", i, tr.spec.Name, tr.st.Line)
			}
		}
		if i == 0 && p.ends.files != endMaxFiles {
			t.Errorf("tick 0 copied %d files, want the cap %d", p.ends.files, endMaxFiles)
		}
	}
	if mirrorBehind(big) || mirrorBehind(small) || big.st.State != pool.Done || small.st.State != pool.Done {
		t.Errorf("after the second tick: big %s behind %v, small %s behind %v", big.st.State, mirrorBehind(big), small.st.State, mirrorBehind(small))
	}
}
