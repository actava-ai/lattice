package pod

// The unit mirror.
// On a volume that cannot rename, an agent's own tools can fail in a
// folder there (an editor that saves through a rename, `>>`, git), so a
// unit's $LATTICE_UNIT_DIR is a local folder (pool.LocalUnits/<unit>) and
// the pod copies it to the unit's folder on the volume: each tick, the
// files that changed and then stayed the same for one more tick, whole and
// straight to their final names; when the cell ends, everything changed,
// before the end shows. A Modal Volume keeps the unit's folder on it.

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
)

// Mirror limits: per tick across every unit (the rest wait for the next),
// and per file (a bigger one stays in the unit's local folder, logged).
const (
	mirrorMaxFiles = 20
	mirrorMaxBytes = 2 << 20
	mirrorMaxFile  = 32 << 20
)

// UnitVolumeEnv names a unit's folder on the volume, set by the pod when
// $LATTICE_UNIT_DIR is a local mirror of it, so `lattice pod discover`
// can name evidence where other units and the laptop read it.
const UnitVolumeEnv = "LATTICE_UNIT_VOLUME_DIR"

// volumeWriter is all the mirror asks of the volume: folders, and whole
// files written in place from r. No rename, append or mode change.
type volumeWriter interface {
	MkdirAll(dir string) error
	WriteFile(path string, r io.Reader) error
}

// podVolume writes through the pod's own helpers, which hand folders and
// files to the agent user where the volume has owners.
type podVolume struct{ p *Pod }

func (v podVolume) MkdirAll(dir string) error { return v.p.mkdirOwned(dir) }

func (v podVolume) WriteFile(path string, r io.Reader) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return v.p.own(path)
}

// mirrorFile is one local file as the mirror last saw it, last copied it,
// and last left out for its size; err is its last copy's error, logged once.
type mirrorFile struct {
	seen, copied, tooBig fileSig
	err                  string
}

// behind says whether f's latest version is not on the volume yet and
// could be.
func (f *mirrorFile) behind() bool { return f.copied != f.seen && f.tooBig != f.seen }

// mirrorSkip is what the mirror leaves alone at the top of a unit's folder:
// the volume's copy of the working folder and the step log are the pod's
// own (snapshot.go), written there directly.
var mirrorSkip = map[string]bool{"work": true, "progress.log": true}

// mirrored says whether units' folders are local and mirrored to the volume.
func (p *Pod) mirrored() bool { return !p.Spec.Traits().Rename }

// volUnitDir is a's folder on the volume.
func (p *Pod) volUnitDir(a pool.Agent) string {
	return filepath.Join(p.Root, relRoot(pool.UnitDir(a.Campaign, a.Unit)))
}

// unitDir is where a's agent writes its folder: local on a mirrored pool.
func (p *Pod) unitDir(a pool.Agent) string {
	if p.mirrored() {
		return filepath.Join(p.Units, a.Unit)
	}
	return p.volUnitDir(a)
}

func (p *Pod) volume() volumeWriter {
	if p.Vol != nil {
		return p.Vol
	}
	return podVolume{p}
}

// unitEnv makes tr's unit folder, filled from the volume when it is a
// local mirror, and names it in env.
func (p *Pod) unitEnv(tr *tracked, env map[string]string) error {
	a := tr.spec
	vol := p.volUnitDir(a)
	if err := p.mkdirOwned(vol); err != nil {
		return err
	}
	env["LATTICE_CAMPAIGN"], env["LATTICE_UNIT"] = a.Campaign, a.Unit
	env["LATTICE_PEERS"] = a.Peers
	env["LATTICE_UNIT_DIR"] = vol
	env["LATTICE_RUN_DIR"] = filepath.Dir(filepath.Dir(vol))
	if !p.mirrored() {
		return nil
	}
	if err := p.seedUnit(tr); err != nil {
		return err
	}
	env["LATTICE_UNIT_DIR"], env[UnitVolumeEnv] = p.unitDir(a), vol
	return nil
}

// seedUnit fills tr's local folder from its folder on the volume, so a
// retried unit finds its last attempt's files and the note a retry left in
// steer.md, and counts every file there as already copied.
func (p *Pod) seedUnit(tr *tracked) error {
	local, vol := p.unitDir(tr.spec), p.volUnitDir(tr.spec)
	if err := p.mkdirOwned(local); err != nil {
		return err
	}
	tr.mirror = map[string]*mirrorFile{}
	var steerErr error
	walkUnit(vol, func(rel string, _ fileSig) {
		err := p.copyOwned(filepath.Join(vol, rel), filepath.Join(local, rel))
		switch {
		case err == nil:
		case rel == pool.SteerFile:
			steerErr = err // a retry's note would be lost: the start fails instead
		default:
			p.Log.Warn("seed unit folder", "agent", tr.spec.Name, "file", rel, "err", err)
		}
	})
	if steerErr != nil {
		return fmt.Errorf("pod: copy %s into the unit's folder: %w", pool.SteerFile, steerErr)
	}
	walkUnit(local, func(rel string, sig fileSig) { tr.mirror[rel] = &mirrorFile{seen: sig, copied: sig} })
	return nil
}

// walkUnit calls fn for each regular file under dir, by its path relative
// to dir, skipping the pod's own files and tools' caches.
func walkUnit(dir string, fn func(rel string, sig fileSig)) {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a folder that vanished or is unreadable is skipped
		}
		rel, _ := filepath.Rel(dir, path)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if snapSkip[d.Name()] || mirrorSkip[rel] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || mirrorSkip[rel] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil //nolint:nilerr // vanished since the listing
		}
		fn(rel, fileSig{info.Size(), info.ModTime()})
		return nil
	})
}

// SharedPath is path as other units and the laptop read it: a file in this
// unit's local folder is named by its copy on the volume, which the mirror
// writes within seconds. Any other path is returned as it is.
func SharedPath(path string) string {
	local, vol := os.Getenv("LATTICE_UNIT_DIR"), os.Getenv(UnitVolumeEnv)
	if path == "" || local == "" || vol == "" {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	rel, err := filepath.Rel(local, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return filepath.Join(vol, rel)
}
