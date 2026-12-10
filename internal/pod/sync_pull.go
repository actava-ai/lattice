package pod

// Pull: fetch what changed in the store since the last pull and apply it
// to the local /lattice, never over a file this pod changed since it last
// pushed or pulled it (its own write, still to be pushed). Everything goes
// through the root opened on /lattice: agents can make symlinks there, and
// the pod, which runs as root, must never follow one out of it.

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

// errNewStore is a pull that found the store's id changed; the state is
// reset already.
var errNewStore = errors.New("the store is new")

// pull applies what changed under prefixes since st.Seq. A prefix not
// pulled before (a new agent's inbox) is first fetched from the start, so
// what was written before it arrived is not missed. again says a new store
// may be answered once: push everything owned, pull from the start.
func (r *Relay) pull(ctx context.Context, st *syncState, prefixes []string, again bool) (int, error) {
	n := 0
	if fresh := newPrefixes(st.Pull, prefixes); len(fresh) > 0 && st.Seq > 0 {
		k, _, err := r.pullOnce(ctx, st, 0, fresh)
		n += k
		if err != nil {
			return r.pullAgain(ctx, st, prefixes, again, n, err)
		}
	}
	k, seq, err := r.pullOnce(ctx, st, st.Seq, prefixes)
	n += k
	if err != nil {
		return r.pullAgain(ctx, st, prefixes, again, n, err)
	}
	st.Seq, st.Pull = seq, prefixes
	return n, nil
}

// pullAgain answers a pull's error: a new store is pushed everything this
// pod owns and pulled from the start (once); anything else is returned,
// and st.Seq stays, so the next pull asks again.
func (r *Relay) pullAgain(ctx context.Context, st *syncState, prefixes []string, again bool, n int, err error) (int, error) {
	if !errors.Is(err, errNewStore) {
		return n, fmt.Errorf("pull: %w", err)
	}
	if !again {
		return n, nil
	}
	if _, err := r.push(ctx, st, false); err != nil {
		return n, err
	}
	k, err := r.pull(ctx, st, prefixes, false)
	return n + k, err
}

// newPrefixes is what of now was not in before.
func newPrefixes(before, now []string) []string {
	var out []string
	for _, p := range now {
		if !slices.Contains(before, p) {
			out = append(out, p)
		}
	}
	return out
}

// pullOnce fetches and applies one pull since since, returning how many
// entries it applied and the store's sequence number.
func (r *Relay) pullOnce(ctx context.Context, st *syncState, since int64, prefixes []string) (int, int64, error) {
	q := url.Values{"since": {strconv.FormatInt(since, 10)}}
	for _, p := range prefixes {
		q.Add("prefix", p)
	}
	resp, err := r.call(ctx, http.MethodGet, "/v1/pull?"+q.Encode(), nil)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	id := resp.Header.Get(StoreIDHeader)
	seq, err := strconv.ParseInt(resp.Header.Get(StoreSeqHeader), 10, 64)
	if err != nil || id == "" {
		return 0, 0, errors.New("the store's reply has no id or sequence number")
	}
	if st.ID != "" && id != st.ID {
		r.Log.Warn("the store is new (its hub restarted or was replaced): pushing everything this pod wrote again", "old", st.ID, "new", id)
		st.reset(id)
		return 0, 0, errNewStore
	}
	st.ID = id
	n := 0
	err = readRelay(resp.Body, 0, func(e relayEntry) error {
		if r.applyPulled(st, e) {
			n++
		}
		return nil
	})
	return n, seq, err
}

// applyPulled applies one pulled write or delete and says whether it did.
// A file that differs from its record (or is there with no record) is this
// pod's own unpushed write: it is kept, and logged.
func (r *Relay) applyPulled(st *syncState, e relayEntry) bool {
	fi, lerr := r.root.Lstat(e.Rel)
	missing := errors.Is(lerr, fs.ErrNotExist)
	if lerr != nil && !missing {
		r.Log.Warn("pull: not applied: the local path cannot be looked at inside /lattice", "file", e.Rel, "err", lerr)
		return false
	}
	rec, known := st.Files[e.Rel]
	if e.Delete && missing {
		delete(st.Files, e.Rel)
		return false
	}
	clean := (!known && missing) ||
		(known && lerr == nil && fi.Mode().IsRegular() && r.unchanged(st, e.Rel, fileSig{fi.Size(), fi.ModTime()}))
	if !clean {
		r.Log.Info("pull keeps this pod's own unpushed change", "file", e.Rel, "delete", e.Delete)
		return false
	}
	if e.Delete {
		if err := r.root.Remove(e.Rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			r.Log.Warn("pull: delete", "file", e.Rel, "err", err)
			return false
		}
		delete(st.Files, e.Rel)
		return true
	}
	body := e.Body
	if rec.Own && known && e.Size == fi.Size() && e.Size <= relayMaxFile {
		// Its own file back from the store: rewriting the same bytes would
		// only race the agent still writing it.
		pulled, err := io.ReadAll(body)
		if err != nil {
			r.Log.Warn("pull: read", "file", e.Rel, "err", err)
			return false
		}
		if have, err := r.root.ReadFile(e.Rel); err == nil && bytes.Equal(have, pulled) {
			return false
		}
		body = bytes.NewReader(pulled)
	}
	sig, hash, err := r.writePulled(e.Rel, body)
	if err != nil {
		r.Log.Warn("pull: write", "file", e.Rel, "err", err)
		return false
	}
	st.Files[e.Rel] = r.record(sig, false, hash) // another writer's bytes now: not this pod's to push again
	return true
}

// writePulled writes body to rel through a rename, making its folders,
// and hands what it made to the agent user. It returns the file's size,
// mtime and content hash.
func (r *Relay) writePulled(rel string, body io.Reader) (fileSig, string, error) {
	dir := path.Dir(rel)
	if err := r.mkdirs(dir); err != nil {
		return fileSig{}, "", err
	}
	tmp := path.Join(dir, relayTemp+rand.Text())
	f, err := r.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fileSig{}, "", fmt.Errorf("write %s: %w", rel, err)
	}
	h := newHash()
	_, err = io.Copy(io.MultiWriter(f, h), body)
	if err == nil {
		err = f.Chmod(0o644)
	}
	if err == nil && r.Owner != nil {
		err = f.Chown(r.Owner.UID, r.Owner.GID)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = r.root.Rename(tmp, rel)
	}
	if err != nil {
		_ = r.root.Remove(tmp) // best effort: walks leave relay temporaries out
		return fileSig{}, "", fmt.Errorf("write %s: %w", rel, err)
	}
	sig, ok := r.statSig(rel)
	if !ok {
		return fileSig{}, "", fmt.Errorf("write %s: not a regular file after its rename", rel)
	}
	return sig, hashSum(h), nil
}

// mkdirs makes dir under the root, folder by folder, handing each it made
// to the agent user. A part of the way that is not a folder (a symlink an
// agent made) stops it: nothing is written through one.
func (r *Relay) mkdirs(dir string) error {
	if dir == "." {
		return nil
	}
	cur := ""
	for part := range strings.SplitSeq(dir, "/") {
		cur = path.Join(cur, part)
		fi, err := r.root.Lstat(cur)
		if err == nil {
			if !fi.IsDir() {
				return fmt.Errorf("make %s: %s is not a folder", dir, cur)
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("make %s: %w", dir, err)
		}
		if err := r.root.Mkdir(cur, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("make %s: %w", cur, err)
		}
		if r.Owner != nil {
			if err := r.root.Lchown(cur, r.Owner.UID, r.Owner.GID); err != nil {
				return fmt.Errorf("chown %s: %w", cur, err)
			}
		}
	}
	return nil
}
