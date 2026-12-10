package pod

// Mail a pod's agent sent to another pod's agent is handed over at its
// push: on the hub it is the receiving pod's to deliver and delete, so it
// leaves this pod's /lattice. Until the receiver has surely pulled it, a
// copy is kept off /lattice in a root-only folder of the pod's own, with
// the id of the store it went to: if that store is lost (a new id), the
// copy is pushed again, so mail in flight may arrive twice but is not lost.
// A copy is dropped sentKeep after it reached a store that is still there.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"
)

// sentKeep is how long a handed-over message is kept once its store has it.
const sentKeep = 10 * time.Minute

// sentDir is the kept copies' folder under the pod's local folder.
const sentDir = "sent"

// sentMail is one kept message: the store it was last pushed to, and when.
type sentMail struct {
	ID string `json:"id"`
	At int64  `json:"at"` // unix nanoseconds
}

// keepSent moves handed-over mail rel out of /lattice into the kept
// folder, recording the store id it went to.
func (r *Relay) keepSent(st *syncState, rel, id string) error {
	b, err := r.root.ReadFile(rel)
	if err != nil {
		return fmt.Errorf("keep %s: %w", rel, err)
	}
	dst := filepath.Join(r.Local, sentDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return fmt.Errorf("keep %s: %w", rel, err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		return fmt.Errorf("keep %s: %w", rel, err)
	}
	if err := r.root.Remove(rel); err != nil {
		return fmt.Errorf("remove %s from /lattice: %w", rel, err)
	}
	delete(st.Files, rel)
	if st.Sent == nil {
		st.Sent = map[string]sentMail{}
	}
	st.Sent[rel] = sentMail{ID: id, At: r.now().UnixNano()}
	return nil
}

// sentAgain is the kept messages to push again: those whose store is
// gone. Copies kept sentKeep on the current store are dropped.
func (r *Relay) sentAgain(st *syncState) []pushOp {
	var ops []pushOp
	for rel, m := range st.Sent {
		if m.ID == st.ID {
			if r.now().Sub(time.Unix(0, m.At)) >= sentKeep {
				r.dropSent(st, rel)
			}
			continue
		}
		if _, err := os.Lstat(filepath.Join(r.Local, sentDir, filepath.FromSlash(rel))); errors.Is(err, fs.ErrNotExist) {
			delete(st.Sent, rel) // its copy is gone: nothing to send again
			continue
		}
		ops = append(ops, pushOp{rel: rel, kept: true})
	}
	return ops
}

func (r *Relay) dropSent(st *syncState, rel string) {
	err := os.Remove(filepath.Join(r.Local, sentDir, filepath.FromSlash(rel)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.Log.Warn("drop a kept message", "file", rel, "err", err)
		return
	}
	delete(st.Sent, rel)
}

// readSent reads a kept message through a root on the kept folder.
func (r *Relay) readSent(rel string) ([]byte, fileSig, error) {
	dir := filepath.Join(r.Local, sentDir)
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil, fileSig{}, fmt.Errorf("kept mail folder: %w", errors.Join(err, errNotPlain))
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fileSig{}, fmt.Errorf("kept mail folder: %w", err)
	}
	defer root.Close()
	return readPlain(root, path.Clean(rel))
}
