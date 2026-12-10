package pod

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// recorder serves a real store and records each push's entries in order.
type recorder struct {
	mu     sync.Mutex
	calls  int
	pushes [][]string
}

func recordingStore(t *testing.T, hub string) (*recorder, *httptest.Server) {
	t.Helper()
	s, err := NewStore(hub, testToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	h := s.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.calls++
		rec.mu.Unlock()
		if r.URL.Path == "/v1/push" {
			body, _ := io.ReadAll(r.Body)
			var got []string
			_ = readRelay(bytes.NewReader(body), 0, func(e relayEntry) error { got = append(got, e.Rel); return nil })
			rec.mu.Lock()
			rec.pushes = append(rec.pushes, got)
			rec.mu.Unlock()
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.Close(); s.Close() })
	return rec, srv
}

func relayPod(t *testing.T, vol pool.VolumeTraits, store *pool.StoreRef) *Pod {
	t.Helper()
	p := &Pod{Spec: pool.Spec{Pool: "p", Sandbox: "box", Volume: &vol, Store: store}, Root: t.TempDir(), Local: t.TempDir(),
		Units: t.TempDir(), Tmux: &fakeLauncher{}}
	p.defaults()
	return p
}

// A cell's end goes to the store after its files: in the push that carries
// both, the unit's answer comes before the status file that says it ended.
func TestRelayPushesACellsFilesBeforeItsEnd(t *testing.T) {
	rec, srv := recordingStore(t, t.TempDir())
	ref := storeRef(srv)
	p := relayPod(t, pool.RelayVolume, &ref)
	p.relayStart(t.Context())
	a := pool.Agent{Name: "c-u-1", Campaign: "c", Unit: "u", Dir: t.TempDir()}
	p.start(t.Context(), a)
	tr := p.byName[a.Name]
	if got := tr.spec; p.unitDir(got) != p.volUnitDir(got) {
		t.Fatal("a relay pod mirrors units' folders")
	}
	put(t, p.unitDir(a), "summary.md", []byte("the answer"), 1)
	put(t, p.unitDir(a), "zz/evidence.txt", []byte("e"), 1)
	p.finish(t.Context(), tr, 0, "", p.Now())
	if tr.st.State != pool.Done {
		t.Fatalf("unit %s: %s", tr.st.State, tr.st.Line)
	}
	p.flush(true)
	p.relayTick(t.Context())
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.pushes) != 1 {
		t.Fatalf("%d pushes, want 1: %q", len(rec.pushes), rec.pushes)
	}
	got := rec.pushes[0]
	status := slices.IndexFunc(got, func(s string) bool { return strings.HasPrefix(s, "pods/box.") })
	for _, f := range []string{"runs/c/units/u/summary.md", "runs/c/units/u/zz/evidence.txt"} {
		if i := slices.Index(got, f); i < 0 || status < 0 || i > status {
			t.Errorf("push order %q: %s not before the status", got, f)
		}
	}
}

// Modal's and Daytona's pods, and a relay spec with no store, run no sync:
// no request, no state.
func TestNoRelayWithoutRelayTraits(t *testing.T) {
	rec, srv := recordingStore(t, t.TempDir())
	ref := storeRef(srv)
	for _, tc := range []struct {
		name  string
		vol   pool.VolumeTraits
		store *pool.StoreRef
	}{
		{"modal", pool.FullVolume, &ref},
		{"daytona", pool.VolumeTraits{}, &ref},
		{"relay without a store", pool.RelayVolume, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := relayPod(t, tc.vol, tc.store)
			p.relayStart(t.Context())
			put(t, filepath.Join(p.Root, "feed", "c"), "1-a.json", []byte("{}"), 1)
			p.flush(true)
			p.relayTick(t.Context())
			p.relayEnd(t.Context())
			if p.relay != nil {
				t.Error("the pod set up a relay")
			}
			if _, err := os.Stat(filepath.Join(p.Local, SyncFile)); err == nil {
				t.Error("the pod wrote sync state")
			}
		})
	}
	if rec.calls != 0 {
		t.Errorf("%d calls to the store", rec.calls)
	}
}

// A relay pod pulls every relayPullEvery only while a running unit reads
// its peers as it goes.
func TestRelayPullsForPeersRead(t *testing.T) {
	for _, tc := range []struct {
		peers string
		pulls bool
	}{{"read", true}, {"finished", false}, {"", false}} {
		t.Run("peers="+tc.peers, func(t *testing.T) {
			hub := t.TempDir()
			_, srv := recordingStore(t, hub)
			ref := storeRef(srv)
			p := relayPod(t, pool.RelayVolume, &ref)
			now := tick0
			p.Now = func() time.Time { return now }
			p.relayStart(t.Context())
			p.start(t.Context(), pool.Agent{Name: "c-u-1", Campaign: "c", Unit: "u", Peers: tc.peers, Dir: t.TempDir()})
			write(t, hub, "runs/c/units/v/summary.md", "a peer's")
			now = now.Add(relayPullEvery)
			p.relayTick(t.Context())
			if _, got := read(t, p.Root, "runs/c/units/v/summary.md"); got != tc.pulls {
				t.Errorf("pulled a peer's answer: %v, want %v", got, tc.pulls)
			}
		})
	}
}

// A worker pod pulls before it starts an assignment: a retried unit finds
// the steer note the laptop left for it on the hub.
func TestRelayPullsBeforeAnAssignmentStarts(t *testing.T) {
	hub := t.TempDir()
	_, srv := recordingStore(t, hub)
	ref := storeRef(srv)
	p := relayPod(t, pool.RelayVolume, &ref)
	now := tick0
	p.Now = func() time.Time { return now }
	p.relayStart(t.Context())
	write(t, hub, "runs/c/units/u/steer.md", "try the other way")
	now = now.Add(2 * time.Second)
	if err := Enqueue(p.Local, []pool.Agent{{Name: "c-u-2", Campaign: "c", Unit: "u", Attempt: 2, Dir: t.TempDir()}}, now); err != nil {
		t.Fatal(err)
	}
	p.drainInbox(t.Context())
	if got, _ := read(t, p.Root, "runs/c/units/u/steer.md"); got != "try the other way" {
		t.Errorf("the unit's steer note before it started: %q", got)
	}
	if _, ok := p.byName["c-u-2"]; !ok {
		t.Error("the assignment did not start")
	}
}

// End to end on a lattice-test tmux server: a relay pod pulls the laptop's
// data before its unit starts, the unit writes its answer from it, and the
// hub ends up with the answer and the pod's status saying it is done.
func TestRelayPodRunsAUnitEndToEnd(t *testing.T) {
	hub := t.TempDir()
	_, srv := recordingStore(t, hub)
	write(t, hub, "data/in.txt", "from the laptop")
	ref := storeRef(srv)
	vol := pool.RelayVolume
	p, _ := newPod(t, pool.Agent{Name: "c-u-1", Campaign: "c", Unit: "u",
		Argv: []string{"sh", "-c", `cat "$LATTICE_POOL_ROOT/data/in.txt" > "$LATTICE_UNIT_DIR/summary.md"`}})
	p.Spec.Volume, p.Spec.Store = &vol, &ref
	if err := p.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := read(t, hub, "runs/c/units/u/summary.md"); got != "from the laptop" {
		t.Errorf("hub's answer = %q", got)
	}
	st, ok := readStatus(t, hub, "c-u-1")
	if !ok || st.State != pool.Done {
		t.Errorf("hub's status: %+v (found %v)", st, ok)
	}
}
