package pod

// Snapshots: a cell works in a folder of its own, off the shared
// workspace, and agents write their unit's files at the end (measured
// 2026-11-30: a 10-minute cell wrote all 7 of its files in minute 10). So
// every pool.SyncEvery, and once more when it ends, the pod copies what
// changed in each running cell's working folder into its unit's folder
// under work/, and the tail of its step log as progress.log, then commits.
// Every write to the shared workspace is the pod's, in one short burst:
// a sandbox's view of the volume cannot be refreshed while a process holds
// a file open on it, so agents writing there all the time would block it.

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// Snapshot limits, per cell.
const (
	snapMaxFile  = 1 << 20  // bigger files stay in the cell's own folder
	snapMaxTotal = 20 << 20 // what one cell's work/ may hold
	snapMaxFiles = 500
	progressTail = 64 << 10 // how much of the step log progress.log keeps
)

// snapSkip is folders a snapshot never copies: caches and tools' own.
var snapSkip = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".cache": true, ".venv": true, "venv": true, ".claude": true}

type fileSig struct {
	size int64
	mod  time.Time
}

// snapshotAll copies every running cell's changes, when one is due.
func (p *Pod) snapshotAll(now time.Time) {
	if now.Sub(p.snapped) < p.SyncEvery {
		return
	}
	p.snapped = now
	n := 0
	for _, tr := range p.agents {
		if !tr.queued && !tr.st.Finished() && tr.spec.Unit != "" {
			n += p.snapshot(tr)
		}
	}
	if n > 0 {
		if err := commitIf(p.Spec.Traits(), p.Root); err != nil {
			p.Log.Warn("commit snapshot", "err", err)
		}
	}
}

// snapshot copies what changed in tr's working folder into its unit's
// work/, and its step log into progress.log; it returns the files written.
func (p *Pod) snapshot(tr *tracked) int {
	a := tr.spec
	unit := p.volUnitDir(a)
	dir := a.Dir
	if dir == "" {
		dir = pool.WorkDir(a.Name)
	}
	if tr.sigs == nil {
		tr.sigs = map[string]fileSig{}
	}
	n, total, files := 0, int64(0), 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a folder that vanished or is unreadable is skipped
		}
		if d.IsDir() {
			if snapSkip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || files >= snapMaxFiles {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > snapMaxFile || total+info.Size() > snapMaxTotal {
			return nil //nolint:nilerr // vanished, or too big to share
		}
		files++
		total += info.Size()
		rel, _ := filepath.Rel(dir, path)
		sig := fileSig{info.Size(), info.ModTime()}
		if tr.sigs[rel] == sig {
			return nil
		}
		if p.copyOwned(path, filepath.Join(unit, "work", rel)) == nil {
			tr.sigs[rel] = sig
			n++
		}
		return nil
	})
	if p.progress(tr, filepath.Join(unit, "progress.log")) {
		n++
	}
	return n
}

// progress writes the tail of tr's step log to dst when it grew.
func (p *Pod) progress(tr *tracked, dst string) bool {
	src := p.logPath(tr.spec.Name)
	info, err := os.Stat(src)
	if err != nil || info.Size() == tr.logSize {
		return false
	}
	text, err := tailFile(src, progressTail)
	if err != nil {
		return false
	}
	if err := p.writeOwned(dst, []byte(text)); err != nil {
		p.Log.Warn("write progress", "agent", tr.spec.Name, "err", err)
		return false
	}
	tr.logSize = info.Size()
	return true
}

func (p *Pod) copyOwned(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	return p.writeOwned(dst, b)
}

// writeOwned writes b at dst, making its folders, all handed to the agent
// user so the cell can still write its unit's folder itself.
func (p *Pod) writeOwned(dst string, b []byte) error {
	if err := p.mkdirOwned(filepath.Dir(dst)); err != nil {
		return err
	}
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		return err
	}
	return p.own(dst)
}
