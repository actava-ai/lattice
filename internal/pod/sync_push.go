package pod

// Push: walk the folders this pod writes, send what differs from its
// record and the deletes of what is gone, in an order that never shows a
// cell's end before its files: every other file first, then the deletes,
// then the pod's status files (pods/), which say the cell ended.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
)

// relayPushBatch caps one push's files in bytes, below the store's
// relayMaxBody; a bigger push goes in several, in order.
const relayPushBatch = 128 << 20

// pushOp is one file to send, or the delete of one; hash is the content
// sent, filled in as it is read.
type pushOp struct {
	rel    string
	sig    fileSig
	hash   string
	delete bool
	kept   bool // a handed-over message, from the kept folder (sync_sent.go)
}

// pushRank orders a push: files, then deletes, then the status files.
func pushRank(op pushOp) int {
	switch {
	case strings.HasPrefix(op.rel, "pods/"):
		return 2
	case op.delete:
		return 1
	}
	return 0
}

// push sends what changed; again says a new store may be pushed to once
// more (a store whose id changed gets everything this pod owns).
func (r *Relay) push(ctx context.Context, st *syncState, again bool) (int, error) {
	ops := r.changed(st)
	slices.SortStableFunc(ops, func(a, b pushOp) int {
		if d := pushRank(a) - pushRank(b); d != 0 {
			return d
		}
		return strings.Compare(a.rel, b.rel)
	})
	sent := 0
	for len(ops) > 0 {
		n := batchLen(ops)
		reply, done, err := r.send(ctx, ops[:n])
		if err != nil {
			return sent, fmt.Errorf("push: %w", err)
		}
		r.pushed(st, done, reply.ID)
		sent += len(done)
		ops = ops[n:]
		switch {
		case st.ID == "":
			st.ID = reply.ID
		case reply.ID != st.ID:
			r.Log.Warn("the store is new (its hub restarted or was replaced): pushing everything this pod wrote again", "old", st.ID, "new", reply.ID)
			st.reset(reply.ID)
			if again {
				more, err := r.push(ctx, st, false)
				return sent + more, err
			}
			return sent, nil
		}
		if reply.From == st.Seq {
			st.Seq = reply.Seq // nobody else wrote in between: no need to pull these back
		}
	}
	return sent, nil
}

// pushed records what a push to store id carried. Mail to an agent of
// another pod is handed over: once on the hub it is that pod's to deliver
// and delete, so it leaves /lattice for the kept folder (sync_sent.go).
func (r *Relay) pushed(st *syncState, done []pushOp, id string) {
	for _, op := range done {
		switch {
		case op.kept:
			st.Sent[op.rel] = sentMail{ID: id, At: r.now().UnixNano()}
			continue
		case op.delete:
			delete(st.Files, op.rel)
			continue
		}
		st.Files[op.rel] = r.record(op.sig, true, op.hash)
		if handedOver(st, op.rel) && r.unchanged(st, op.rel, op.sig) {
			if err := r.keepSent(st, op.rel, id); err != nil {
				r.Log.Warn("hand mail to the store", "file", op.rel, "err", err)
			}
		}
	}
}

// handedOver says whether rel is mail to an agent whose inbox this pod
// does not pull: another pod's agent.
func handedOver(st *syncState, rel string) bool {
	if !strings.HasPrefix(rel, "mail/") || len(st.Pull) == 0 {
		return false
	}
	return !slices.ContainsFunc(st.Pull, func(p string) bool { return under(rel, p) })
}

// batchLen is how many of ops go in the next push: up to relayPushBatch
// bytes, at least one.
func batchLen(ops []pushOp) int {
	var bytes int64
	for i, op := range ops {
		bytes += op.sig.size
		if i > 0 && bytes > relayPushBatch {
			return i
		}
	}
	return len(ops)
}

// send pushes ops as one gzipped tar and returns the store's reply and the
// ops it carried, as read: a file gone or no longer a plain file since the
// walk is left out.
func (r *Relay) send(ctx context.Context, ops []pushOp) (StoreReply, []pushOp, error) {
	pr, pw := io.Pipe()
	done := make(chan []pushOp, 1)
	go func() {
		carried, err := r.writePush(pw, ops)
		done <- carried
		pw.CloseWithError(err)
	}()
	resp, err := r.call(ctx, http.MethodPost, "/v1/push", pr)
	pr.CloseWithError(errPushEnded) // ends the writer if the call returned before reading it all
	carried := <-done
	if err != nil {
		return StoreReply{}, nil, err
	}
	defer resp.Body.Close()
	var reply StoreReply
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return StoreReply{}, nil, fmt.Errorf("read the store's reply: %w", err)
	}
	return reply, carried, nil
}

var errPushEnded = errors.New("push ended")

func (r *Relay) writePush(w io.Writer, ops []pushOp) ([]pushOp, error) {
	tw := newTarWriter(w)
	var carried []pushOp
	for _, op := range ops {
		if op.delete {
			if err := tw.remove(op.rel); err != nil {
				return nil, err
			}
			carried = append(carried, op)
			continue
		}
		read := r.readOwn
		if op.kept {
			read = r.readSent
		}
		b, sig, err := read(op.rel)
		if err != nil {
			r.Log.Warn("not pushed", "file", op.rel, "err", err)
			continue // the next push looks again
		}
		if err := tw.file(op.rel, int64(len(b)), sig.mod, bytes.NewReader(b)); err != nil {
			return nil, err
		}
		h := newHash()
		h.Write(b)
		op.sig, op.hash = sig, hashSum(h)
		carried = append(carried, op)
	}
	return carried, tw.Close()
}

// errNotPlain is a pushed path that is not a plain file of the pod's.
var errNotPlain = errors.New("not a regular file (a symlink or a folder): left out")

// readOwn reads rel through the root, which refuses a path out of it, and
// only when it is a regular file and the very file that was looked at, so
// an agent that swaps a file for a symlink gets nothing read for it.
func (r *Relay) readOwn(rel string) ([]byte, fileSig, error) { return readPlain(r.root, rel) }

// readPlain reads rel under root when it is a plain file: regular, the
// file that was looked at, and with one link (a hard link could make a
// file outside /lattice look like one of the pod's).
func readPlain(root *os.Root, rel string) ([]byte, fileSig, error) {
	li, err := root.Lstat(rel)
	if err != nil {
		return nil, fileSig{}, fmt.Errorf("stat: %w", err)
	}
	if !li.Mode().IsRegular() {
		return nil, fileSig{}, errNotPlain
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, fileSig{}, fmt.Errorf("open: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, fileSig{}, fmt.Errorf("stat: %w", err)
	}
	if !fi.Mode().IsRegular() || !os.SameFile(li, fi) {
		return nil, fileSig{}, errNotPlain
	}
	if n := linkCount(fi); n > 1 {
		return nil, fileSig{}, fmt.Errorf("%d hard links: left out", n)
	}
	if fi.Size() > relayMaxFile {
		return nil, fileSig{}, fmt.Errorf("%d bytes, over the %d MiB a pushed file may hold", fi.Size(), relayMaxFile>>20)
	}
	b, err := io.ReadAll(io.LimitReader(f, relayMaxFile+1))
	if err != nil {
		return nil, fileSig{}, fmt.Errorf("read: %w", err)
	}
	return b, fileSig{fi.Size(), fi.ModTime()}, nil
}

// changed is what to push: files under the walked folders that differ from
// their record, files of this pod's to push again, and deletes of recorded
// files there that are gone.
func (r *Relay) changed(st *syncState) []pushOp {
	ops := r.sentAgain(st)
	seen := map[string]bool{}
	for _, dir := range st.Walk {
		walkRelay(r.root, dir, func(rel string, sig fileSig) {
			seen[rel] = true
			if !r.unchanged(st, rel, sig) {
				ops = r.addFile(ops, rel, sig)
			}
		})
	}
	for rel, f := range st.Files {
		if seen[rel] {
			continue
		}
		_, err := r.root.Lstat(rel)
		gone := errors.Is(err, fs.ErrNotExist)
		switch {
		case f.Size == -1 && gone:
			delete(st.Files, rel) // nothing left to push again
		case f.Size == -1:
			if sig, ok := r.statSig(rel); ok {
				ops = r.addFile(ops, rel, sig)
			}
		case gone && slices.ContainsFunc(st.Walk, func(d string) bool { return under(rel, d) }):
			ops = append(ops, pushOp{rel: rel, delete: true})
		}
	}
	return ops
}

// addFile adds rel to ops unless it is too big to push, which is logged
// once per version of it.
func (r *Relay) addFile(ops []pushOp, rel string, sig fileSig) []pushOp {
	if sig.size <= relayMaxFile {
		return append(ops, pushOp{rel: rel, sig: sig})
	}
	if r.tooBig == nil {
		r.tooBig = map[string]fileSig{}
	}
	if r.tooBig[rel] != sig {
		r.tooBig[rel] = sig
		r.Log.Warn("file too big to push to the store; it stays in this pod", "file", rel, "bytes", sig.size, "max_mib", relayMaxFile>>20)
	}
	return ops
}

// statSig is rel's size and mtime when it is a regular file, not
// following a symlink.
func (r *Relay) statSig(rel string) (fileSig, bool) {
	fi, err := r.root.Lstat(rel)
	if err != nil || !fi.Mode().IsRegular() {
		return fileSig{}, false
	}
	return fileSig{fi.Size(), fi.ModTime()}, true
}

// walkRelay calls fn for each regular file under dir (relative to root)
// by its slash path relative to root, through the root, so a symlinked
// folder is not followed out of it; temporary files (the relay's, and a
// record's .tmp before its rename) are left out.
func walkRelay(root *os.Root, dir string, fn func(rel string, sig fileSig)) {
	_ = fs.WalkDir(root.FS(), dir, func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a folder not there yet, or gone mid-walk: nothing to push from it
		}
		name := d.Name()
		if d.IsDir() || !d.Type().IsRegular() || strings.HasPrefix(name, relayTemp) || strings.HasSuffix(name, ".tmp") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil //nolint:nilerr // gone since the listing
		}
		fn(rel, fileSig{info.Size(), info.ModTime()})
		return nil
	})
}
