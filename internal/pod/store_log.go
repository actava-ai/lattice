package pod

// The store's change log against what is on the hub's disk. The laptop
// writes on the hub as shell lines (units.json, steer notes, data, deletes
// of old pod files), not through the API, so before each pull the store
// walks the pulled prefixes and numbers what changed there since it last
// looked: a file whose size or mtime is new, and a file it knew that is
// gone. A stat walk per pull, bounded by the prefixes asked for; no
// watcher, so nothing runs between pulls.

import (
	"io/fs"
	"slices"
	"strings"
	"time"
)

// change is one path in a pull's reply.
type change struct {
	rel  string
	seq  int64
	gone bool
}

// scan numbers what changed on disk under prefixes since the store last
// looked. Under s.mu.
func (s *Store) scan(prefixes []string) {
	fsys := s.root.FS()
	seen := map[string]bool{}
	for _, pre := range prefixes {
		start := pre
		if start == "" {
			start = "."
		}
		_ = fs.WalkDir(fsys, start, func(rel string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // a prefix not there yet, or a folder gone mid-walk: nothing to number
			}
			if d.IsDir() || !d.Type().IsRegular() || strings.HasPrefix(d.Name(), relayTemp) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil //nolint:nilerr // gone since the listing: the next scan sees it gone
			}
			seen[rel] = true
			s.scanFile(rel, fileSig{info.Size(), info.ModTime()})
			return nil
		})
	}
	for rel, e := range s.files {
		if !e.gone && !seen[rel] && slices.ContainsFunc(prefixes, func(p string) bool { return under(rel, p) }) {
			s.record(rel, fileSig{}, true, "")
		}
	}
}

// scanFile numbers rel when it changed: a new size or mtime, or, for a
// racy record, new content at the same size and mtime. A racy record
// found unchanged once its mtime is well past is trusted from then on.
// Under s.mu.
func (s *Store) scanFile(rel string, sig fileSig) {
	e := s.files[rel]
	now := time.Now()
	if e != nil && !e.gone && e.sig == sig {
		if e.hash == "" {
			return
		}
		h, err := hashFile(s.root, rel)
		if err == nil && h == e.hash {
			if !racy(sig.mod, now) {
				e.hash = ""
			}
			return
		}
		s.record(rel, sig, false, h)
		return
	}
	var h string
	if racy(sig.mod, now) {
		h, _ = hashFile(s.root, rel) // unreadable: no hash, so the record trusts size and mtime
	}
	s.record(rel, sig, false, h)
}

// changes is every path under prefixes numbered after since, oldest
// first. Under s.mu.
func (s *Store) changes(since int64, prefixes []string) []change {
	var out []change
	for rel, e := range s.files {
		if e.seq > since && slices.ContainsFunc(prefixes, func(p string) bool { return under(rel, p) }) {
			out = append(out, change{rel: rel, seq: e.seq, gone: e.gone})
		}
	}
	slices.SortFunc(out, func(a, b change) int { return int(a.seq - b.seq) })
	return out
}
