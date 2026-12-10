package pod

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A pull never writes or deletes through a symlink an agent made: a
// symlinked folder pointing out of /lattice gets nothing.
func TestPullDoesNotFollowSymlinksOut(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	p := newTestPod(t, srv)
	outside := t.TempDir()
	write(t, outside, "victim", "keep me")
	if err := os.MkdirAll(filepath.Join(p.root, "runs/c/units"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(p.root, "runs/c/units/u")); err != nil {
		t.Fatal(err)
	}
	write(t, hub, "runs/c/units/u/planted", "x")
	write(t, hub, "runs/c/units/u/victim", "overwritten")
	p.pull(t)
	if _, ok := read(t, outside, "planted"); ok {
		t.Error("a pull wrote through a symlink out of the root")
	}
	if got, _ := read(t, outside, "victim"); got != "keep me" {
		t.Errorf("a pull overwrote a file outside the root: %q", got)
	}
}

// A file swapped for a symlink after the walk saw it is not read through
// the link: not to a file outside the root, not to the sync's own state.
func TestPushDoesNotFollowASwappedSymlink(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	p := newTestPod(t, srv)
	p.push(t) // writes sync.json, which holds the token
	secret := filepath.Join(t.TempDir(), "secret")
	write(t, filepath.Dir(secret), "secret", "outside")
	for _, target := range []string{secret, filepath.Join(p.r.Local, SyncFile)} {
		write(t, p.root, "feed/c/1-a.json", "{}")
		_, err := p.r.locked(func(st *syncState) (int, error) {
			st.Walk = podWalk
			ops := p.r.changed(st)
			if err := os.Remove(filepath.Join(p.root, "feed/c/1-a.json")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(p.root, "feed/c/1-a.json")); err != nil {
				t.Fatal(err)
			}
			_, done, err := p.r.send(t.Context(), ops)
			if len(done) != 0 {
				t.Errorf("pushed %d entries through a symlink to %s", len(done), target)
			}
			return 0, err
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := read(t, hub, "feed/c/1-a.json"); ok {
			t.Errorf("the hub got %q through a symlink to %s", got, target)
		}
		if err := os.Remove(filepath.Join(p.root, "feed/c/1-a.json")); err != nil {
			t.Fatal(err)
		}
	}
}

// sameMtime rewrites rel under root with body, keeping its size and mtime.
func sameMtime(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(body)) != fi.Size() {
		t.Fatalf("not the same size: %d, %d", len(body), fi.Size())
	}
	write(t, root, rel, body)
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
}

// A rewrite of the same size within the clock's granularity is seen: by
// the pod's push, and by the store's scan of the laptop's writes.
func TestRacyRewritesAreSeen(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	p := newTestPod(t, srv)
	write(t, p.root, "runs/c/units/a/summary.md", "first")
	p.push(t)
	sameMtime(t, p.root, "runs/c/units/a/summary.md", "again")
	if n := p.push(t); n != 1 {
		t.Errorf("pushed %d after a same-size, same-mtime rewrite, want 1", n)
	}
	if got, _ := read(t, hub, "runs/c/units/a/summary.md"); got != "again" {
		t.Errorf("hub holds %q", got)
	}

	write(t, hub, "runs/c/units.json", `{"n":1}`)
	p.pull(t)
	sameMtime(t, hub, "runs/c/units.json", `{"n":2}`)
	p.pull(t)
	if got, _ := read(t, p.root, "runs/c/units.json"); got != `{"n":2}` {
		t.Errorf("the pod has units.json as %q after the laptop's racy rewrite", got)
	}
}

// A racy record is trusted again once its mtime is well past: the hash goes.
func TestRacyRecordSettles(t *testing.T) {
	_, srv := testStore(t, t.TempDir())
	p := newTestPod(t, srv)
	now := time.Now()
	p.r.Now = func() time.Time { return now }
	write(t, p.root, "feed/c/1.json", "{}")
	p.push(t)
	st, _ := loadSyncState(filepath.Join(p.r.Local, SyncFile))
	if st.Files["feed/c/1.json"].Hash == "" {
		t.Fatal("a fresh record has no hash")
	}
	now = now.Add(time.Minute)
	if n := p.push(t); n != 0 {
		t.Errorf("pushed %d unchanged", n)
	}
	st, _ = loadSyncState(filepath.Join(p.r.Local, SyncFile))
	if st.Files["feed/c/1.json"].Hash != "" {
		t.Error("the record kept its hash once settled")
	}
}

// A pod pulls only its own agents' inboxes; an agent that arrives gets the
// mail sent to it before.
func TestPullsOnlyItsAgentsInboxes(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	p := newTestPod(t, srv)
	p.pulls = append(slices.Clone(relayPulls), "mail/x-1")
	write(t, hub, "mail/x-1/1.json", "for x")
	write(t, hub, "mail/y-1/1.json", "for y, early")
	write(t, hub, "mail/z-1/1.json", "for another pod")
	p.pull(t)
	write(t, hub, "runs/c/later", "advance the sequence")
	p.pull(t)
	if _, ok := read(t, p.root, "mail/y-1/1.json"); ok {
		t.Error("pulled an inbox of an agent not here")
	}
	p.pulls = append(p.pulls, "mail/y-1") // y-1 arrives
	p.pull(t)
	if got, _ := read(t, p.root, "mail/y-1/1.json"); got != "for y, early" {
		t.Errorf("the arriving agent's earlier mail: %q", got)
	}
	if _, ok := read(t, p.root, "mail/z-1/1.json"); ok {
		t.Error("pulled another pod's inbox")
	}
}

// Mail this pod's agent sent to another pod's agent is handed over at its
// push: gone locally, so a new store never gets it twice.
func TestSentMailIsHandedOver(t *testing.T) {
	_, srv := testStore(t, t.TempDir())
	p := newTestPod(t, srv)
	p.pulls = append(slices.Clone(relayPulls), "mail/x-1")
	p.pull(t)
	write(t, p.root, "mail/z-1/1.json", "to z")
	write(t, p.root, "mail/x-1/2.json", "to a sibling here")
	p.push(t)
	if _, ok := read(t, p.root, "mail/z-1/1.json"); ok {
		t.Error("mail to another pod's agent stayed after its push")
	}
	if _, ok := read(t, p.root, "mail/x-1/2.json"); !ok {
		t.Error("mail to this pod's own agent was removed")
	}
}

// A pulled file whose bytes are another writer's is no longer the pod's
// own: a new store does not get it from this pod.
func TestPulledRewriteIsNotOwn(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	p := newTestPod(t, srv)
	write(t, p.root, "runs/c/units/a/steer.md", "mine")
	p.push(t)
	p.pull(t)
	write(t, hub, "runs/c/units/a/steer.md", "the laptop's longer note")
	p.pull(t)
	if got, _ := read(t, p.root, "runs/c/units/a/steer.md"); got != "the laptop's longer note" {
		t.Fatalf("pulled %q", got)
	}
	hub2 := t.TempDir()
	_, srv2 := testStore(t, hub2)
	p.r.Store = storeRef(srv2)
	if _, _, err := p.r.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, ok := read(t, hub2, "runs/c/units/a/steer.md"); ok {
		t.Errorf("the new store got another writer's file from this pod: %q", got)
	}
}

// Mail in flight survives a lost hub: A hands mail for B's agent to the
// store, the store is replaced before B pulls, A pushes its kept copy to
// the new store, and B gets it. The copy is dropped once it has sat on a
// live store for sentKeep.
func TestSentMailSurvivesALostHub(t *testing.T) {
	_, srv1 := testStore(t, t.TempDir())
	a, b := newTestPod(t, srv1), newTestPod(t, srv1)
	now := time.Now()
	a.r.Now = func() time.Time { return now }
	a.pulls = append(slices.Clone(relayPulls), "mail/a-1")
	b.pulls = append(slices.Clone(relayPulls), "mail/b-1")
	a.pull(t)
	write(t, a.root, "mail/b-1/1.json", "for b")
	a.push(t)
	if _, ok := read(t, a.root, "mail/b-1/1.json"); ok {
		t.Fatal("handed-over mail stayed in /lattice")
	}
	kept := filepath.Join(a.r.Local, sentDir, "mail/b-1/1.json")
	if fi, err := os.Stat(kept); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("no root-only kept copy: %v", err)
	}

	_, srv2 := testStore(t, t.TempDir())
	a.r.Store, b.r.Store = storeRef(srv2), storeRef(srv2)
	if _, _, err := a.r.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.pull(t)
	if got, _ := read(t, b.root, "mail/b-1/1.json"); got != "for b" {
		t.Errorf("B's mail after the lost hub: %q", got)
	}

	now = now.Add(sentKeep)
	a.push(t)
	if _, err := os.Stat(kept); err == nil {
		t.Error("the kept copy outlived sentKeep on a live store")
	}
}

// A file with a second hard link is not pushed: the link could be to a
// file outside /lattice.
func TestPushRefusesHardLinks(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	p := newTestPod(t, srv)
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(p.root, "feed/c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(p.root, "feed/c/1.json")); err != nil {
		t.Skipf("no hard link across these folders: %v", err)
	}
	p.push(t)
	if got, ok := read(t, hub, "feed/c/1.json"); ok {
		t.Errorf("pushed a hard-linked file: %q", got)
	}
}
