package pod

// A pod's side of the relay store (store.go). The pod's
// /lattice is local disk; Push sends the store what changed there since the
// last push, Pull fetches what others wrote since the last pull. What the
// sync has seen is kept in sync.json beside the pod's inbox: the store's id,
// the last sequence number pulled, and each file's size and mtime as last
// pushed or pulled, so a file that differs from that is this pod's own
// unpushed write, which a pull never overwrites. The pod's tick and a
// `lattice pod sync` exec take turns at it under a file lock.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// SyncFile is the sync's state in a pod's local folder.
const SyncFile = "sync.json"

// Relay syncs a local /lattice with the pool's store.
type Relay struct {
	Store pool.StoreRef
	Root  string // the local /lattice
	Local string // the pod's local folder: sync.json and its lock
	HTTP  *http.Client
	// Owner is who pulled files and the folders made for them are handed
	// to (the agent user); nil leaves ownership alone.
	Owner *Owner
	Log   *slog.Logger
	// Now is the clock records are made by; nil is time.Now.
	Now func() time.Time

	root   *os.Root           // Root, opened for the current call: nothing is read or written outside it
	tooBig map[string]fileSig // files left out of pushes for their size, logged once per version
}

// syncState is sync.json. Store, Walk and Pull are what the pod last
// pushed from and pulled, so `lattice pod sync` does the same.
type syncState struct {
	Store *pool.StoreRef      `json:"store,omitempty"`
	Walk  []string            `json:"walk,omitempty"`
	Pull  []string            `json:"pull,omitempty"`
	ID    string              `json:"id,omitempty"`
	Seq   int64               `json:"seq"`
	Files map[string]syncFile `json:"files"`
	// Sent is mail handed to the store and kept off /lattice (sync_sent.go).
	Sent map[string]sentMail `json:"sent,omitempty"`
}

// syncFile is one file as last pushed or pulled; Own says this pod pushed
// it, and no other writer's bytes have replaced it since. A Size of -1 is
// an own file to push again (the store restarted). Hash is its content's,
// kept while the record is racy (racy.go).
type syncFile struct {
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"` // unix nanoseconds
	Own  bool   `json:"own,omitempty"`
	Hash string `json:"hash,omitempty"`
}

// record is a file's record as of now: its hash kept only while racy.
func (r *Relay) record(sig fileSig, own bool, hash string) syncFile {
	f := syncFile{Size: sig.size, Mod: sig.mod.UnixNano(), Own: own}
	if racy(sig.mod, r.now()) {
		f.Hash = hash
	}
	return f
}

func (r *Relay) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// sameSig compares a file on disk with its record, by size and mtime to
// the nanosecond (a fileSig's time carries a location; this does not).
func sameSig(a fileSig, f syncFile) bool { return a.size == f.Size && a.mod.UnixNano() == f.Mod }

// unchanged says whether rel, with sig on disk, is what st records: same
// size and mtime and, for a racy record, the same content. A racy record
// found unchanged once its mtime is well past is trusted from then on.
func (r *Relay) unchanged(st *syncState, rel string, sig fileSig) bool {
	f, ok := st.Files[rel]
	if !ok || !sameSig(sig, f) {
		return false
	}
	if f.Hash == "" {
		return true
	}
	h, err := hashFile(r.root, rel)
	if err != nil || h != f.Hash {
		return false
	}
	if !racy(sig.mod, r.now()) {
		f.Hash = ""
		st.Files[rel] = f
	}
	return true
}

// OpenRelay is the relay a pod set up in local over root, for `lattice
// pod sync`: an error when the pod there has no store.
func OpenRelay(root, local string, owner *Owner, log *slog.Logger) (*Relay, error) {
	st, err := loadSyncState(filepath.Join(local, SyncFile))
	if err != nil {
		return nil, err
	}
	if st.Store == nil || st.Store.URL == "" {
		return nil, errors.New("sync: this pod has no store (its pool shares a volume)")
	}
	return &Relay{Store: *st.Store, Root: root, Local: local, Owner: owner, Log: log}, nil
}

// Push sends what changed under walk (paths relative to Root) since the
// last push, and the deletes of files there that are gone. It returns how
// many files and deletes it sent.
func (r *Relay) Push(ctx context.Context, walk []string) (int, error) {
	return r.locked(func(st *syncState) (int, error) {
		st.Walk = walk
		return r.push(ctx, st, true)
	})
}

// Pull fetches what changed under prefixes since the last pull; a prefix
// not pulled before is fetched whole.
func (r *Relay) Pull(ctx context.Context, prefixes []string) (int, error) {
	return r.locked(func(st *syncState) (int, error) {
		return r.pull(ctx, st, prefixes, true)
	})
}

// Sync pushes and then pulls, from and into what the pod last named.
func (r *Relay) Sync(ctx context.Context) (pushed, pulled int, err error) {
	_, err = r.locked(func(st *syncState) (int, error) {
		if pushed, err = r.push(ctx, st, true); err != nil {
			return 0, err
		}
		pulled, err = r.pull(ctx, st, st.Pull, true)
		return 0, err
	})
	return pushed, pulled, err
}

// locked runs fn on the state under the sync's lock and saves it, even
// when fn failed part way: what it did is recorded.
func (r *Relay) locked(fn func(st *syncState) (int, error)) (int, error) {
	if r.Log == nil {
		r.Log = slog.Default().With("component", "sync")
	}
	if err := os.MkdirAll(r.Local, 0o755); err != nil {
		return 0, fmt.Errorf("sync: make %s: %w", r.Local, err)
	}
	unlock, err := lockFile(filepath.Join(r.Local, "sync.lock"))
	if err != nil {
		return 0, err
	}
	defer unlock()
	if err := os.MkdirAll(r.Root, 0o755); err != nil {
		return 0, fmt.Errorf("sync: make %s: %w", r.Root, err)
	}
	if r.root, err = os.OpenRoot(r.Root); err != nil {
		return 0, fmt.Errorf("sync: open %s: %w", r.Root, err)
	}
	defer func() { r.root.Close(); r.root = nil }()
	path := filepath.Join(r.Local, SyncFile)
	st, err := loadSyncState(path)
	if err != nil {
		return 0, err
	}
	store := r.Store
	st.Store = &store
	n, ferr := fn(st)
	if err := saveSyncState(path, st); err != nil {
		return n, errors.Join(ferr, err)
	}
	return n, ferr
}

// reset is the store come back new (a lost hub): every file this pod
// pushed is pushed again, and the next pull starts from the beginning.
func (st *syncState) reset(id string) {
	st.ID, st.Seq = id, 0
	for rel, f := range st.Files {
		if f.Own {
			f.Size = -1
			st.Files[rel] = f
		}
	}
}

func loadSyncState(path string) (*syncState, error) {
	st := &syncState{Files: map[string]syncFile{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sync: read state: %w", err)
	}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, fmt.Errorf("sync: read state: %w", err)
	}
	if st.Files == nil {
		st.Files = map[string]syncFile{}
	}
	return st, nil
}

// saveSyncState writes the state through a rename, readable only by this
// user: it holds the store's token.
func saveSyncState(path string, st *syncState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("sync: save state: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("sync: save state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("sync: save state: %w", err)
	}
	return nil
}

// call sends one request to the store and returns its reply when it is a
// success; the caller closes its body.
func (r *Relay) call(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(r.Store.URL, "/")+path, body)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+r.Store.Token)
	for k, v := range r.Store.Headers {
		req.Header.Set(k, v)
	}
	hc := r.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("store unreachable: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024)) // a short reason, if any
		resp.Body.Close()
		return nil, fmt.Errorf("store: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return resp, nil
}
