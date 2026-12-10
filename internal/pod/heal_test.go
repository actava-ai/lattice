package pod

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

func TestServerGone(t *testing.T) {
	for msg, want := range map[string]bool{
		"tmux list-panes: exit status 1: no server running on /tmp/lattice-pod/tmux.sock":                     true,
		"tmux list-panes: exit status 1: error connecting to /tmp/lattice-pod/tmux.sock (Connection refused)": true,
		"tmux list-panes: signal: killed": false,
	} {
		if got := serverGone(errors.New(msg)); got != want {
			t.Errorf("serverGone(%q) = %v, want %v", msg, got, want)
		}
	}
}

// When the pod's tmux server is killed, its running agents end as failed
// with the reason, and a new server takes the pod's next assignment.
func TestPodTmuxGoneFailsItsAgentsAndRestarts(t *testing.T) {
	p, root := newPod(t)
	p.Spec.Worker, p.Spec.Slots = true, 4
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()
	poll(t, "the pod file", func() bool { r, _ := Index(root); return len(r.Pods) == 1 })
	long := pool.Agent{Name: "long", Campaign: "c", Unit: "long", Attempt: 1, Dir: t.TempDir(), Argv: []string{"sleep", "60"}}
	if err := Enqueue(p.Local, []pool.Agent{long}, time.Now()); err != nil {
		t.Fatal(err)
	}
	tm := p.Tmux.(Tmux)
	poll(t, "the agent's session", func() bool { _, err := tm.Run(ctx, "has-session", "-t", "=long"); return err == nil })
	if _, err := tm.Run(ctx, "kill-server"); err != nil {
		t.Fatal(err)
	}
	poll(t, "the agent to end", func() bool { st, _ := readStatus(t, root, "long"); return st.Finished() })
	if st, _ := readStatus(t, root, "long"); st.State != pool.Failed || st.Line != TmuxGone {
		t.Fatalf("status %+v, want failed with %q", st, TmuxGone)
	}
	next := pool.Agent{Name: "next", Campaign: "c", Unit: "next", Attempt: 1, Dir: t.TempDir(), Argv: []string{"sh", "-c", "exit 0"}}
	if err := Enqueue(p.Local, []pool.Agent{next}, time.Now()); err != nil {
		t.Fatal(err)
	}
	poll(t, "the next assignment to end", func() bool { st, _ := readStatus(t, root, "next"); return st.Finished() })
	if st, _ := readStatus(t, root, "next"); st.State != pool.Done {
		t.Fatalf("next assignment %+v, want done on the restarted server", st)
	}
}

// A unit whose end is held for its files keeps TmuxGone as its reason:
// the restarted server does not list it, and that is not a second end.
func TestTmuxGoneKeptWhileItsEndIsHeld(t *testing.T) {
	vol := &bucketFS{fail: finalTries, failName: "summary.md"}
	p, tr, _ := mirrorPod(t, vol)
	p.Now = func() time.Time { return tick0 }
	put(t, p.unitDir(tr.spec), "summary.md", []byte("the answer"), 1)
	p.restartTmux(t.Context())
	if tr.st.Finished() {
		t.Fatalf("ended with its answer not on the volume: %+v", tr.st)
	}
	p.step(t.Context()) // the new server has no such session; the copy goes through
	if tr.st.State != pool.Failed || tr.st.Line != TmuxGone || tr.st.Exit == nil || *tr.st.Exit != -1 {
		t.Fatalf("status %s %q exit %v, want failed with %q", tr.st.State, tr.st.Line, tr.st.Exit, TmuxGone)
	}
}
