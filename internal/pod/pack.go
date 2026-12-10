package pod

import (
	"archive/tar"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

// PackOpts are Pack's limits, as the hub's shell lines had them: a file of
// MaxFile bytes or more (in whole KiB, as `find -size -N k` counts) is
// left out, packing stops adding files past MaxTotal bytes, and with Newer
// set only files changed after it go in (`find -newermt`).
type PackOpts struct {
	MaxFile, MaxTotal int64
	Newer             time.Time
}

// packEntry is one file to pack: its name in the tar and its path here.
type packEntry struct {
	name, path string
	mtime      time.Time
	size       int64
	data       []byte
	gone       bool
}

// Pack writes the regular files under each of paths (relative to the
// working folder, named in the tar as given: "." gives "./unit/file") as a
// gzipped tar in base64 to w: what `find | tar -czf - -T - | base64` gave,
// so the laptop reads it as before. Files are read GatherParallel at a
// time, since a cold read of a small file on a bucket volume takes about
// 60 ms and one by one a thousand took a minute and a half; they go in in
// path order whatever order the reads end in. A file gone since the walk
// is skipped; any other read error fails the pack. A path that is not
// there gives nothing; no files at all writes nothing.
func Pack(w io.Writer, paths []string, o PackOpts) (int, error) {
	files, err := packList(paths, o)
	if err != nil {
		return 0, err
	}
	if err := packRead(files); err != nil {
		return 0, err
	}
	return writePack(w, files)
}

// packRead reads files' bytes, GatherParallel at a time; one gone since
// the walk is marked gone.
func packRead(files []packEntry) error {
	errs := make([]error, len(files))
	eachParallel(len(files), GatherParallel, func(i int) {
		b, err := os.ReadFile(files[i].path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			files[i].gone = true
		case err != nil:
			errs[i] = err
		default:
			files[i].data = b
		}
	})
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("pack: %w", err)
	}
	return nil
}

// packList walks paths for the files to pack, in path order, within o.
// Each folder directly under a root is walked on its own,
// GatherParallel at a time: listing a folder and reading a file's details
// cost a round trip each on a bucket volume, and a campaign's results are
// a thousand unit folders side by side.
func packList(paths []string, o PackOpts) ([]packEntry, error) {
	var out []packEntry
	for _, root := range paths {
		found, err := packRoot(root, o)
		if err != nil {
			return nil, fmt.Errorf("pack %s: %w", root, err)
		}
		sort.Slice(found, func(a, b int) bool { return found[a].path < found[b].path })
		out = append(out, found...)
	}
	var total int64
	kept := out[:0]
	for _, e := range out {
		if o.MaxTotal > 0 && total+e.size > o.MaxTotal {
			continue
		}
		total += e.size
		kept = append(kept, e)
	}
	return kept, nil
}

// packRoot lists the files under root that o lets in: the root's own
// files, then each folder under it walked in parallel.
func packRoot(root string, o PackOpts) ([]packEntry, error) {
	ents, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // gone, or never there: nothing to pack
	}
	if errors.Is(err, syscall.ENOTDIR) {
		return packWalk(root, root, o) // a file given as a path
	}
	if err != nil {
		return nil, err
	}
	var dirs []string
	var top []fs.DirEntry
	for _, e := range ents {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(root, e.Name()))
		} else {
			top = append(top, e)
		}
	}
	var out []packEntry
	for _, e := range top {
		if f, ok, err := packFile(root, filepath.Join(root, e.Name()), e, o); err != nil {
			return nil, err
		} else if ok {
			out = append(out, f)
		}
	}
	found := make([][]packEntry, len(dirs))
	errs := make([]error, len(dirs))
	eachParallel(len(dirs), GatherParallel, func(i int) {
		found[i], errs[i] = packWalk(root, dirs[i], o)
	})
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	for _, f := range found {
		out = append(out, f...)
	}
	return out, nil
}

// packWalk walks dir (under root) for the files o lets in.
func packWalk(root, dir string, o PackOpts) ([]packEntry, error) {
	var out []packEntry
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		f, ok, err := packFile(root, p, d, o)
		if ok {
			out = append(out, f)
		}
		return err
	})
	return out, err
}

// packFile is p as a file to pack, when it is a regular file o lets in.
func packFile(root, p string, d fs.DirEntry, o PackOpts) (packEntry, bool, error) {
	if !d.Type().IsRegular() {
		return packEntry{}, false, nil
	}
	info, err := d.Info()
	if errors.Is(err, fs.ErrNotExist) {
		return packEntry{}, false, nil
	}
	if err != nil {
		return packEntry{}, false, err
	}
	if o.MaxFile > 0 && (info.Size()+1023)/1024*1024 >= o.MaxFile {
		return packEntry{}, false, nil
	}
	if !o.Newer.IsZero() && !info.ModTime().After(o.Newer) {
		return packEntry{}, false, nil
	}
	return packEntry{name: packName(root, p), path: p, mtime: info.ModTime(), size: info.Size()}, true, nil
}

// packName is p's name in the tar: as find printed it under root.
func packName(root, p string) string {
	name := filepath.ToSlash(p)
	if root == "." {
		return "./" + path.Clean(name)
	}
	return name
}

// writePack writes files as a gzipped tar in base64 to w; nothing when
// there are none. It returns how many went in.
func writePack(w io.Writer, files []packEntry) (int, error) {
	n := 0
	for _, f := range files {
		if !f.gone {
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	b64 := base64.NewEncoder(base64.StdEncoding, w)
	zw := gzip.NewWriter(b64)
	tw := tar.NewWriter(zw)
	for _, f := range files {
		if f.gone {
			continue
		}
		h := &tar.Header{Typeflag: tar.TypeReg, Name: f.name, Mode: 0o644, Size: int64(len(f.data)), ModTime: f.mtime, Format: tar.FormatPAX}
		if err := tw.WriteHeader(h); err != nil {
			return 0, fmt.Errorf("pack: %w", err)
		}
		if _, err := tw.Write(f.data); err != nil {
			return 0, fmt.Errorf("pack: %w", err)
		}
	}
	for _, c := range []io.Closer{tw, zw, b64} {
		if err := c.Close(); err != nil {
			return 0, fmt.Errorf("pack: %w", err)
		}
	}
	return n, nil
}
