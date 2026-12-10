package pod

// The relay's wire format: a push and a pull are each one
// gzipped tar of files under /lattice, by their paths relative to it, in
// the order they are to be applied. A delete is an empty entry carrying the
// PAX record relayDelete, so writes and deletes keep one order.

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// relayDelete marks a tar entry as the delete of its path.
const relayDelete = "LATTICE.delete"

// Relay limits: a push's body, and one file in it. A bigger file stays
// where it was written, logged.
const (
	relayMaxBody = 512 << 20
	relayMaxFile = 64 << 20
)

// relayTemp starts the names of files the store and the sync write before
// renaming them into place; both leave such names out of what they share.
const relayTemp = ".relay-"

// relayRel checks a path from the wire: relative, clean, slash-separated,
// inside the root, and not one of the relay's own temporary files.
func relayRel(rel string) (string, error) {
	if rel == "" || rel == "." || path.IsAbs(rel) || strings.Contains(rel, `\`) || path.Clean(rel) != rel ||
		rel == ".." || strings.HasPrefix(rel, "../") || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", fmt.Errorf("bad path %q: not a clean path inside the root", rel)
	}
	if strings.HasPrefix(path.Base(rel), relayTemp) {
		return "", fmt.Errorf("bad path %q: a temporary name", rel)
	}
	return rel, nil
}

// relayPrefix normalises a pull's prefix: "" or "." is everything.
func relayPrefix(p string) (string, error) {
	p = strings.TrimSuffix(p, "/")
	if p == "" || p == "." {
		return "", nil
	}
	return relayRel(p)
}

// under says whether rel is prefix or below it; "" is the whole root.
func under(rel, prefix string) bool {
	return prefix == "" || rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

// tarWriter writes relay entries to w as a gzipped tar.
type tarWriter struct {
	gz *gzip.Writer
	tw *tar.Writer
}

func newTarWriter(w io.Writer) *tarWriter {
	gz := gzip.NewWriter(w)
	return &tarWriter{gz: gz, tw: tar.NewWriter(gz)}
}

// file writes one file of size bytes from r.
func (t *tarWriter) file(rel string, size int64, mtime time.Time, r io.Reader) error {
	hdr := &tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: 0o644, Size: size, ModTime: mtime, Format: tar.FormatPAX}
	if err := t.tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("tar %s: %w", rel, err)
	}
	if _, err := io.CopyN(t.tw, r, size); err != nil {
		return fmt.Errorf("tar %s: %w", rel, err)
	}
	return nil
}

// remove writes the delete of rel.
func (t *tarWriter) remove(rel string) error {
	hdr := &tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: 0o644, Format: tar.FormatPAX, PAXRecords: map[string]string{relayDelete: "1"}}
	if err := t.tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("tar delete %s: %w", rel, err)
	}
	return nil
}

func (t *tarWriter) Close() error {
	return errors.Join(t.tw.Close(), t.gz.Close())
}

// relayEntry is one entry read from the wire; Body is nil for a delete.
type relayEntry struct {
	Rel    string
	Delete bool
	Size   int64
	Body   io.Reader
}

// readRelay calls fn for each entry of the gzipped tar in r, in order. An
// entry that is not a regular file, a path outside the root, or a file over
// maxFile (0: no cap) stops it with an error.
func readRelay(r io.Reader, maxFile int64, fn func(e relayEntry) error) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("read relay tar: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read relay tar: %w", err)
		}
		rel, err := relayRel(hdr.Name)
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("%s: not a regular file", rel)
		}
		e := relayEntry{Rel: rel, Delete: hdr.PAXRecords[relayDelete] == "1", Size: hdr.Size}
		if !e.Delete {
			if maxFile > 0 && hdr.Size > maxFile {
				return fmt.Errorf("%s: %d bytes, over the %d MiB a file may hold", rel, hdr.Size, maxFile>>20)
			}
			e.Body = tr
		}
		if err := fn(e); err != nil {
			return err
		}
	}
}
