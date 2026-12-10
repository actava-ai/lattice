package pod

// The mirror's copying (mirror.go has the folders): one tick's copy of the
// running units' quiet files, and a cell's last copy, which holds its end
// back until its files are on the volume.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// A cell's last copy is tried finalTries times in a row; while files are
// still missing its end waits, tick by tick: at most answerHold while one
// of its answers (summary.md) is missing, after which it ends Failed so a
// retry applies, and at most endHold for the rest. A unit whose end was
// recorded with files missing stays in the tick's copy.
const (
	finalTries = 3
	endHold    = 2 * time.Minute
	answerHold = 15 * time.Minute
)

// End copies' limits per tick, across every unit whose end is held for
// its files: one big folder's last copy cannot stall the tick, and so the
// other agents, for minutes. What is left waits for the next tick.
const (
	endMaxFiles = 200
	endMaxBytes = 64 << 20
)

// endTurn is why a file is not on the volume yet when the end copies'
// limit for the tick was spent before it.
const endTurn = "waiting for its turn to copy"

// mirrorBudget is what a tick has copied so far, against its caps; a zero
// maxFiles is no cap.
type mirrorBudget struct {
	files, maxFiles int
	bytes, maxBytes int64
}

// tickBudget is the caps of one tick's copy of the running units.
func tickBudget() mirrorBudget {
	return mirrorBudget{maxFiles: mirrorMaxFiles, maxBytes: mirrorMaxBytes}
}

// endBudget is the caps of one tick's end copies.
func endBudget() mirrorBudget { return mirrorBudget{maxFiles: endMaxFiles, maxBytes: endMaxBytes} }

// take says whether a file of size still fits this tick, and counts it. A
// tick's first file always goes, so one bigger than the byte cap goes alone.
func (b *mirrorBudget) take(size int64) bool {
	if b.maxFiles == 0 {
		return true
	}
	if b.files >= b.maxFiles || (b.files > 0 && b.bytes+size > b.maxBytes) {
		return false
	}
	b.files++
	b.bytes += size
	return true
}

// mirrorAll runs one tick of the mirror over the running units, and the
// ended ones whose files are not all on the volume yet, starting at a
// different unit each tick so a busy one cannot starve the rest.
func (p *Pod) mirrorAll() {
	if !p.mirrored() {
		return
	}
	var units []*tracked
	for _, tr := range p.agents {
		if tr.mirror != nil && !tr.queued && (!tr.st.Finished() || mirrorBehind(tr)) {
			units = append(units, tr)
		}
	}
	b := tickBudget()
	for i := range units {
		tr := units[(p.mirrorRR+i)%len(units)]
		p.mirrorUnit(tr, &b, !tr.st.Finished()) // an ended unit writes no more: no quiet tick
	}
	if len(units) > 0 {
		p.mirrorRR = (p.mirrorRR + 1) % len(units)
	}
}

// mirrorBehind says whether some file of tr's is not on the volume yet.
func mirrorBehind(tr *tracked) bool {
	for _, f := range tr.mirror {
		if f.behind() {
			return true
		}
	}
	return false
}

// mirrorUnit copies tr's changed files to the volume, as far as b allows.
// With quiet, a file is copied only once it has stayed the same for a
// tick, so it is never copied mid-write. Answers go first (summary.md,
// then the other top-level .md files), so a tick's budget reaches them
// before the rest. It returns the files whose copy failed, by their path
// in the folder.
func (p *Pod) mirrorUnit(tr *tracked, b *mirrorBudget, quiet bool) []string {
	local, vol := p.unitDir(tr.spec), p.volUnitDir(tr.spec)
	v := p.volume()
	var failed []string
	there := map[string]bool{}
	type entry struct {
		rel string
		sig fileSig
	}
	var files []entry
	walkUnit(local, func(rel string, sig fileSig) { files = append(files, entry{rel, sig}) })
	slices.SortStableFunc(files, func(a, b entry) int { return answerRank(a.rel) - answerRank(b.rel) })
	for _, e := range files {
		rel, sig := e.rel, e.sig
		there[rel] = true
		f := tr.mirror[rel]
		if f == nil {
			f = &mirrorFile{}
			tr.mirror[rel] = f
		}
		changed := f.seen != sig
		f.seen = sig
		if f.tooBig == sig && isAnswer(rel) {
			failed = append(failed, rel) // an answer too big to copy holds the end like a failed one
		}
		if !f.behind() || (quiet && changed) {
			continue
		}
		if sig.size > mirrorMaxFile {
			f.tooBig = sig
			f.err = fmt.Sprintf("%d bytes, over the %d MiB a mirrored file may hold", sig.size, mirrorMaxFile>>20)
			p.Log.Warn("unit file too big to mirror; it stays in the unit's local folder", "agent", tr.spec.Name, "file", rel, "bytes", sig.size)
			if isAnswer(rel) {
				failed = append(failed, rel)
			}
			continue
		}
		if !b.take(sig.size) {
			continue
		}
		if err := mirrorCopy(v, filepath.Join(local, rel), filepath.Join(vol, rel)); err != nil {
			if err.Error() != f.err { // once per file until the error changes
				p.Log.Warn("mirror unit file", "agent", tr.spec.Name, "file", rel, "err", err)
				f.err = err.Error()
			}
			failed = append(failed, rel)
			continue
		}
		f.copied, f.err = sig, ""
	}
	for rel := range tr.mirror {
		if !there[rel] {
			delete(tr.mirror, rel) // deleted locally: nothing left to copy
		}
	}
	return failed
}

// ending is an exit held for its files: the reason it was first seen with
// stays its reason, whatever a later tick sees (a gone tmux server's
// agents are not in the new server's list).
type ending struct {
	code int
	why  string
}

// endFiles runs a unit's last copy at its end. hold says the end waits for
// the next tick; code and why are the end to record: the one first seen
// while it was held, or Failed when its answer never reached the volume,
// so a retry applies.
func (p *Pod) endFiles(ctx context.Context, tr *tracked, code int, why string, now time.Time) (hold bool, _ int, _ string) {
	if tr.ending != nil {
		code, why = tr.ending.code, tr.ending.why
	}
	hold, fail := p.finalMirror(ctx, tr, now)
	switch {
	case hold:
		if tr.ending == nil {
			tr.ending = &ending{code: code, why: why}
		}
	case fail != "":
		code, why = -1, fail
	}
	return hold, code, why
}

// finalMirror copies everything changed in tr's folder, with no quiet
// tick, so a unit is never counted done before its files are there; the
// tick's end copies share p.ends, and what does not fit waits for the next
// tick. hold says its end must wait for the next tick's finish; fail, when
// not empty, is why it ends Failed instead: its answer did not reach the
// volume in answerHold. Other files hold the end at most endHold.
func (p *Pod) finalMirror(ctx context.Context, tr *tracked, now time.Time) (hold bool, fail string) {
	if tr.mirror == nil {
		return false, ""
	}
	var failed []string
	for range finalTries {
		if ctx.Err() != nil {
			return true, ""
		}
		if failed = p.mirrorUnit(tr, &p.ends, false); len(failed) == 0 {
			break
		}
	}
	if len(failed) == 0 {
		failed = behindFiles(tr) // the end copies' limit for this tick is spent
	}
	if len(failed) == 0 {
		tr.endHeld = time.Time{}
		return false, ""
	}
	why := mirrorWhy(tr, failed[0])
	if tr.endHeld.IsZero() {
		tr.endHeld = now
		p.Log.Warn("unit ended; its end waits for its files to reach the volume", "agent", tr.spec.Name, "files", len(failed), "err", why)
	}
	waited := now.Sub(tr.endHeld)
	switch answer := firstAnswer(failed); {
	case answer != "" && waited >= answerHold:
		why = mirrorWhy(tr, answer)
		p.Log.Error("unit's answer did not reach the volume; it ends failed", "agent", tr.spec.Name, "file", answer, "err", why)
		return false, "its answer did not reach the volume: " + why
	case answer == "" && waited >= endHold:
		p.Log.Error("recording a unit's end with files not on the volume; the mirror keeps trying", "agent", tr.spec.Name, "files", len(failed))
		return false, ""
	}
	p.set(tr, tr.st.State, "ended; waiting for its files to reach the volume: "+fileList(failed)+" ("+why+")", now)
	return true, ""
}

// behindFiles are tr's files not on the volume yet, answers first, the
// rest by name.
func behindFiles(tr *tracked) []string {
	var out []string
	for rel, f := range tr.mirror {
		if f.behind() {
			out = append(out, rel)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		if x, y := isAnswer(a), isAnswer(b); x != y {
			if x {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	return out
}

// mirrorWhy is why rel is not on the volume: its copy's error, or its
// turn not come yet.
func mirrorWhy(tr *tracked, rel string) string {
	if f := tr.mirror[rel]; f != nil && f.err != "" {
		return f.err
	}
	return endTurn
}

// fileList names files for a status line: the first few and how many more.
func fileList(files []string) string {
	const shown = 3
	if len(files) <= shown {
		return strings.Join(files, ", ")
	}
	return strings.Join(files[:shown], ", ") + fmt.Sprintf(" and %d more", len(files)-shown)
}

// isAnswer says whether rel is a unit's answer: a Markdown file at the top
// of its folder other than the steer note (noAnswer's rule).
func isAnswer(rel string) bool {
	return filepath.Dir(rel) == "." && filepath.Ext(rel) == ".md" && rel != pool.SteerFile
}

// answerRank orders a unit's files for copying: summary.md, the other
// answers, the rest.
func answerRank(rel string) int {
	switch {
	case rel == "summary.md":
		return 0
	case isAnswer(rel):
		return 1
	}
	return 2
}

// firstAnswer is the first of files that is an answer, or "".
func firstAnswer(files []string) string {
	for _, f := range files {
		if isAnswer(f) {
			return f
		}
	}
	return ""
}

// mirrorCopy streams src to dst on the volume, whole, making dst's folders.
func mirrorCopy(v volumeWriter, src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // gone since the listing: nothing to copy
		}
		return fmt.Errorf("open %s: %w", src, err)
	}
	defer f.Close()
	if err := v.MkdirAll(filepath.Dir(dst)); err != nil {
		return fmt.Errorf("make %s: %w", filepath.Dir(dst), err)
	}
	if err := v.WriteFile(dst, f); err != nil {
		return fmt.Errorf("write %s: %w", dst, err)
	}
	return nil
}
