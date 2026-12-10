package pod

// The relay store, `lattice pod store`. On a pool with no
// shared volume the hub keeps the real /lattice on its own disk and serves
// it here; each pod keeps a local copy, pushes what it wrote and pulls what
// others wrote. Every write and delete gets the next number of one
// sequence, so a pull asks for what changed since the number it last saw.
// The log is in memory: a restart is a new id and a new sequence, and pods
// that see a new id push everything they own again.
//
// Endpoints, each with the store's bearer token:
//
//	GET  /v1/id                     {"id", "seq"}
//	POST /v1/push                   gzipped tar of writes and deletes, in order → {"id", "seq", "from"}
//	GET  /v1/pull?since=S&prefix=P  gzipped tar of what changed after S under the prefixes;
//	                                headers X-Store-Id and X-Store-Seq
//	GET  /v1/file?path=P            one file's bytes

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Store headers on a pull's reply.
const (
	StoreIDHeader  = "X-Store-Id"
	StoreSeqHeader = "X-Store-Seq"
)

// Store serves a root folder to the pods of a relay pool.
type Store struct {
	root  *os.Root
	token string
	log   *slog.Logger
	id    string

	mu    sync.Mutex
	seq   int64
	files map[string]*storeEntry // by path relative to the root
}

// storeEntry is one path's last change: its sequence number, and the
// file's size and mtime as the store last saw it (a delete: gone).
type storeEntry struct {
	seq  int64
	sig  fileSig
	gone bool
	hash string // its content's, while racy (racy.go)
}

// StoreReply is the store's answer to /v1/id and /v1/push. From is the
// sequence number before a push applied: a pod that had pulled up to it
// has seen everything up to Seq.
type StoreReply struct {
	ID   string `json:"id"`
	Seq  int64  `json:"seq"`
	From int64  `json:"from,omitempty"`
}

// NewStore serves dir, which must exist, with token as the bearer every
// request must carry.
func NewStore(dir, token string, log *slog.Logger) (*Store, error) {
	if token == "" {
		return nil, errors.New("store: no token")
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", dir, err)
	}
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails on supported platforms
	if log == nil {
		log = slog.Default().With("component", "store")
	}
	return &Store{root: r, token: token, log: log, id: hex.EncodeToString(b[:]), files: map[string]*storeEntry{}}, nil
}

// ID is this store's id, new at every start.
func (s *Store) ID() string { return s.id }

// Close releases the store's root.
func (s *Store) Close() error { return s.root.Close() }

// Handler is the store's HTTP API.
func (s *Store) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/id", s.handleID)
	mux.HandleFunc("POST /v1/push", s.handlePush)
	mux.HandleFunc("GET /v1/pull", s.handlePull)
	mux.HandleFunc("GET /v1/file", s.handleFile)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Store) reply(w http.ResponseWriter, v StoreReply) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v) // the client sees a broken reply as an error
}

func (s *Store) handleID(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	seq := s.seq
	s.mu.Unlock()
	s.reply(w, StoreReply{ID: s.id, Seq: seq})
}

// stagedOp is one entry of a push, written beside its target under a
// temporary name and not yet renamed into place.
type stagedOp struct {
	rel, tmp, hash string
	delete         bool
}

// handlePush applies a push in two steps: every file is first written
// beside its target under a temporary name, outside the lock; then, under
// it, each is renamed into place and each delete done, in the push's order,
// each taking the next sequence number. A push that fails to arrive whole
// changes nothing.
func (s *Store) handlePush(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, relayMaxBody)
	var ops []stagedOp
	err := readRelay(body, relayMaxFile, func(e relayEntry) error {
		if e.Delete {
			ops = append(ops, stagedOp{rel: e.Rel, delete: true})
			return nil
		}
		tmp, hash, err := s.stage(e)
		if err != nil {
			return err
		}
		ops = append(ops, stagedOp{rel: e.Rel, tmp: tmp, hash: hash})
		return nil
	})
	if err != nil {
		s.unstage(ops)
		s.log.Warn("push refused", "err", err)
		http.Error(w, "push: "+err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	from := s.seq
	err = s.apply(ops)
	seq := s.seq
	s.mu.Unlock()
	if err != nil {
		s.log.Warn("push", "err", err)
		http.Error(w, "push: "+err.Error(), http.StatusInternalServerError)
		return
	}
	s.reply(w, StoreReply{ID: s.id, Seq: seq, From: from})
}

// stage writes e beside its target under a temporary name and returns
// that name and the content's hash.
func (s *Store) stage(e relayEntry) (string, string, error) {
	dir := path.Dir(e.Rel)
	if err := s.root.MkdirAll(dir, 0o755); err != nil {
		return "", "", fmt.Errorf("make %s: %w", dir, err)
	}
	if fi, err := s.root.Lstat(e.Rel); err == nil && !fi.Mode().IsRegular() {
		return "", "", fmt.Errorf("%s: not a regular file on the store", e.Rel)
	}
	var b [8]byte
	_, _ = rand.Read(b[:]) // as in NewStore
	tmp := path.Join(dir, relayTemp+hex.EncodeToString(b[:]))
	f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", "", fmt.Errorf("write %s: %w", e.Rel, err)
	}
	h := newHash()
	_, err = io.CopyN(io.MultiWriter(f, h), e.Body, e.Size)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = s.root.Remove(tmp) // best effort: a stray temporary name is left out of every pull
		return "", "", fmt.Errorf("write %s: %w", e.Rel, err)
	}
	return tmp, hashSum(h), nil
}

func (s *Store) unstage(ops []stagedOp) {
	for _, op := range ops {
		if op.tmp != "" {
			_ = s.root.Remove(op.tmp) // best effort, as in stage
		}
	}
}

// apply puts staged ops in place, in order, under s.mu. On an error the
// ops already applied stay, with their numbers; the rest are dropped.
func (s *Store) apply(ops []stagedOp) error {
	for i, op := range ops {
		if op.delete {
			if err := s.root.Remove(op.rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
				s.unstage(ops[i:])
				return fmt.Errorf("delete %s: %w", op.rel, err)
			}
			s.record(op.rel, fileSig{}, true, "")
			continue
		}
		if err := s.root.Rename(op.tmp, op.rel); err != nil {
			s.unstage(ops[i:])
			return fmt.Errorf("place %s: %w", op.rel, err)
		}
		var sig fileSig
		if fi, err := s.root.Lstat(op.rel); err == nil {
			sig = fileSig{fi.Size(), fi.ModTime()}
		}
		s.record(op.rel, sig, false, op.hash)
	}
	return nil
}

// record gives rel the next sequence number, keeping its hash while the
// record is racy. Under s.mu.
func (s *Store) record(rel string, sig fileSig, gone bool, hash string) {
	s.seq++
	e := &storeEntry{seq: s.seq, sig: sig, gone: gone}
	if !gone && racy(sig.mod, time.Now()) {
		e.hash = hash
	}
	s.files[rel] = e
}

// handlePull answers with what changed after since under the prefixes
// (none: everything), each path at its latest, in the order they changed.
// The laptop writes on the hub without the API, so the prefixes are
// scanned first and what changed there takes new numbers.
func (s *Store) handlePull(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	since, err := strconv.ParseInt(q.Get("since"), 10, 64)
	if q.Get("since") == "" {
		since, err = 0, nil
	}
	if err != nil || since < 0 {
		http.Error(w, "pull: bad since", http.StatusBadRequest)
		return
	}
	prefixes, err := pullPrefixes(q["prefix"])
	if err != nil {
		http.Error(w, "pull: "+err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.scan(prefixes)
	changes, seq := s.changes(since, prefixes), s.seq
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set(StoreIDHeader, s.id)
	w.Header().Set(StoreSeqHeader, strconv.FormatInt(seq, 10))
	tw := newTarWriter(w)
	for _, c := range changes {
		if err := s.send(tw, c); err != nil {
			s.log.Warn("pull", "path", c.rel, "err", err)
			return // the reply ends short; the pod sees a broken tar and pulls again
		}
	}
	if err := tw.Close(); err != nil {
		s.log.Warn("pull", "err", err)
	}
}

func pullPrefixes(raw []string) ([]string, error) {
	var out []string
	for _, p := range raw {
		n, err := relayPrefix(p)
		if err != nil {
			return nil, err
		}
		if n == "" {
			return []string{""}, nil
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return []string{""}, nil
	}
	return out, nil
}

// send writes one change: the file as it is now, or its delete. A file
// gone since the scan is sent as a delete; the next scan numbers it.
func (s *Store) send(tw *tarWriter, c change) error {
	if c.gone {
		return tw.remove(c.rel)
	}
	f, err := s.root.Open(c.rel)
	if errors.Is(err, fs.ErrNotExist) {
		return tw.remove(c.rel)
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", c.rel, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat %s: %w", c.rel, err)
	}
	return tw.file(c.rel, fi.Size(), fi.ModTime(), f)
}

func (s *Store) handleFile(w http.ResponseWriter, r *http.Request) {
	rel, err := relayRel(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, "file: "+err.Error(), http.StatusBadRequest)
		return
	}
	f, err := s.root.Open(rel)
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "file: no "+rel, http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "file: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		http.Error(w, "file: "+rel+" is not a regular file", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	_, _ = io.Copy(w, f) // a broken copy is the client's short read
}
