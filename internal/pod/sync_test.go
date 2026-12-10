package pod

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// testPod is one pod's side of a relay: its local /lattice and its local folder.
type testPod struct {
	root  string
	r     *Relay
	pulls []string
}

func newTestPod(t *testing.T, srv *httptest.Server) testPod {
	t.Helper()
	root := t.TempDir()
	return testPod{root: root, r: &Relay{Store: storeRef(srv), Root: root, Local: t.TempDir()}, pulls: relayPulls}
}

var podWalk = []string{"pods", "feed", "mail", "runs/c/units/a", "runs/c/units/b"}

func (p testPod) push(t *testing.T) int {
	t.Helper()
	n, err := p.r.Push(t.Context(), podWalk)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (p testPod) pull(t *testing.T) int {
	t.Helper()
	n, err := p.r.Pull(t.Context(), p.pulls)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// read is a file under root, and whether it is there.
func read(t *testing.T, root, rel string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	return string(b), err == nil
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Two pods share through the hub: A's unit folder, finding and mail reach
// B; B delivers the mail (deletes it) and the delete reaches the hub and A;
// a file B changed and has not pushed survives B's pull.
func TestTwoPodsShareThroughTheStore(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	a, b := newTestPod(t, srv), newTestPod(t, srv)
	b.pulls = append(slices.Clone(relayPulls), "mail/c-b-1")
	a.pull(t)
	b.pull(t)

	write(t, a.root, "runs/c/units/a/summary.md", "a's answer")
	write(t, a.root, "feed/c/0001-c-a-1.json", `{"headline":"x"}`)
	write(t, a.root, "mail/c-b-1/0001-a.json", `{"text":"hi b"}`)
	if n := a.push(t); n != 3 {
		t.Errorf("A pushed %d files, want 3", n)
	}
	if n := a.push(t); n != 0 {
		t.Errorf("A pushed %d files again with nothing changed", n)
	}
	b.pull(t)
	for _, rel := range []string{"runs/c/units/a/summary.md", "feed/c/0001-c-a-1.json", "mail/c-b-1/0001-a.json"} {
		if _, ok := read(t, b.root, rel); !ok {
			t.Errorf("B did not get %s", rel)
		}
	}

	if err := os.Remove(filepath.Join(b.root, "mail/c-b-1/0001-a.json")); err != nil { // delivered
		t.Fatal(err)
	}
	if n := b.push(t); n != 1 {
		t.Errorf("B pushed %d, want the one delete", n)
	}
	if _, ok := read(t, hub, "mail/c-b-1/0001-a.json"); ok {
		t.Error("the delivered mail is still on the hub")
	}
	a.pull(t)
	if _, ok := read(t, a.root, "mail/c-b-1/0001-a.json"); ok {
		t.Error("the delivered mail is still in A")
	}

	// The laptop writes B's steer note on the hub while B has its own
	// unpushed version: B's pull keeps B's.
	write(t, hub, "runs/c/units/b/steer.md", "from the laptop")
	write(t, b.root, "runs/c/units/b/steer.md", "b's own")
	b.pull(t)
	if got, _ := read(t, b.root, "runs/c/units/b/steer.md"); got != "b's own" {
		t.Errorf("B's unpushed file became %q", got)
	}
	// B's own write it has not pushed survives a pulled delete too.
	write(t, a.root, "runs/c/units/a/notes.md", "v1")
	a.push(t)
	b.pull(t)
	write(t, b.root, "runs/c/units/a/notes.md", "b changed it")
	if err := os.Remove(filepath.Join(a.root, "runs/c/units/a/notes.md")); err != nil {
		t.Fatal(err)
	}
	a.push(t)
	b.pull(t)
	if got, _ := read(t, b.root, "runs/c/units/a/notes.md"); got != "b changed it" {
		t.Errorf("a pulled delete removed B's unpushed change: %q", got)
	}
}

// The laptop's units.json, written on the hub as a shell line, reaches a
// pod at its next pull.
func TestPodPullsTheLaptopsFile(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	p := newTestPod(t, srv)
	p.pull(t)
	write(t, hub, "runs/c/units.json", `{"units":[]}`)
	if n := p.pull(t); n != 1 {
		t.Errorf("pulled %d, want 1", n)
	}
	if got, _ := read(t, p.root, "runs/c/units.json"); got != `{"units":[]}` {
		t.Errorf("units.json = %q", got)
	}
	if n := p.push(t); n != 0 {
		t.Errorf("a pulled file was pushed back: %d", n)
	}
	// Binaries are not pulled; the store still serves one by its path.
	write(t, hub, "bin/lattice-v1", "binary")
	p.pull(t)
	if _, ok := read(t, p.root, "bin/lattice-v1"); ok {
		t.Error("a pull fetched bin/")
	}
	if got := storeReq(t, srv, "GET", "/v1/file?path=bin/lattice-v1", testToken, nil); string(got.body) != "binary" {
		t.Errorf("/v1/file of a binary: %d %q", got.code, got.body)
	}
}

// A lost hub: a new store with an empty disk and a new id. Each pod pushes
// everything it wrote again at its next sync, and the other pulls it.
func TestLostHubPodsPushAgain(t *testing.T) {
	_, srv1 := testStore(t, t.TempDir())
	a, b := newTestPod(t, srv1), newTestPod(t, srv1)
	write(t, a.root, "runs/c/units/a/summary.md", "a's answer")
	write(t, b.root, "runs/c/units/b/summary.md", "b's answer")
	a.push(t)
	b.push(t)
	a.pull(t)
	b.pull(t)
	srv1.Close()
	if _, _, err := a.r.Sync(t.Context()); err == nil {
		t.Fatal("sync with the store gone succeeded")
	}

	hub2 := t.TempDir()
	_, srv2 := testStore(t, hub2)
	a.r.Store, b.r.Store = storeRef(srv2), storeRef(srv2)
	if _, _, err := a.r.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := read(t, hub2, "runs/c/units/a/summary.md"); !ok {
		t.Error("A did not push its unit's folder to the new hub")
	}
	if _, _, err := b.r.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := read(t, hub2, "runs/c/units/b/summary.md"); !ok {
		t.Error("B did not push its unit's folder to the new hub")
	}
	if got, _ := read(t, b.root, "runs/c/units/a/summary.md"); got != "a's answer" {
		t.Errorf("B has A's answer as %q", got)
	}
	if _, _, err := a.r.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := read(t, a.root, "runs/c/units/b/summary.md"); got != "b's answer" {
		t.Errorf("A has B's answer as %q", got)
	}
}

// `lattice pod sync` finds the store and what to sync in the state the pod
// left; a pod with no store has none.
func TestOpenRelay(t *testing.T) {
	_, srv := testStore(t, t.TempDir())
	p := newTestPod(t, srv)
	if _, err := OpenRelay(p.root, p.r.Local, nil, nil); err == nil {
		t.Error("opened a relay where no pod set one up")
	}
	p.push(t)
	p.pull(t)
	r, err := OpenRelay(p.root, p.r.Local, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	write(t, p.root, "feed/c/2-x.json", "{}")
	pushed, _, err := r.Sync(t.Context())
	if err != nil || pushed != 1 {
		t.Errorf("sync pushed %d: %v", pushed, err)
	}
	if fi, err := os.Stat(filepath.Join(p.r.Local, SyncFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the state holding the token: %v, %v", fi.Mode(), err)
	}
}
