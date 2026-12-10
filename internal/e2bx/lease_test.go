package e2bx

import (
	"net/http"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// A lease is 30 minutes, or what is left of the sandbox's life.
func TestLeaseFor(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		age    time.Duration
		life   time.Duration
		want   time.Duration
		wantOK bool
	}{
		{"young on Pro", time.Hour, 24 * time.Hour, Lease, true},
		{"young on Hobby", 10 * time.Minute, time.Hour, Lease, true},
		{"near Hobby's hour", 50 * time.Minute, time.Hour, 10 * time.Minute, true},
		{"past its life", 61 * time.Minute, time.Hour, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := leaseFor(now, now.Add(-tc.age), tc.life)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("lease %s %v, want %s %v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// Extend renews a box whose lease ends within renewBelow, capped by its
// life from its start; one with longer left is skipped; a box gone is
// forgotten, not an error.
func TestExtend(t *testing.T) {
	f, c := newFake(t, map[string]http.HandlerFunc{
		"POST /sandboxes/{id}/timeout": func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue("id") == "gone" {
				reply(w, 404, map[string]any{"code": 404, "message": "not found"})
				return
			}
			w.WriteHeader(http.StatusNoContent)
		},
	})
	p := testPool(t, c, pool.E2BHobby, nil)
	now := time.Now()
	p.boxes["old"] = &box{role: "pod", started: now.Add(-50 * time.Minute), ends: now.Add(5 * time.Minute)}
	p.boxes["new"] = &box{role: "pod", started: now.Add(-time.Minute), ends: now.Add(29 * time.Minute)}
	p.boxes["gone"] = &box{role: "pod", started: now, ends: now.Add(time.Minute)}
	if err := p.Extend(t.Context(), []string{"old", "new", "gone"}); err != nil {
		t.Fatal(err)
	}
	old := f.at("POST /sandboxes/old/timeout")
	if len(old) != 1 {
		t.Fatalf("%d extensions of old", len(old))
	}
	var b struct {
		Timeout int `json:"timeout"`
	}
	decode(t, old[0].Body, &b)
	if b.Timeout < 590 || b.Timeout > 600 {
		t.Errorf("old extended by %ds, want the ~600 left of Hobby's hour", b.Timeout)
	}
	if len(f.at("POST /sandboxes/new/timeout")) != 0 {
		t.Error("a box with 29 minutes left was renewed")
	}
	if _, ok := p.boxes["gone"]; ok {
		t.Error("a box gone is still known")
	}
	if err := p.Extend(t.Context(), []string{"old"}); err != nil || len(f.at("POST /sandboxes/old/timeout")) != 1 {
		t.Errorf("a second round renewed again: %v", err)
	}
}

// A new process (a fresh Pool) learns its boxes from the list it already
// makes, never a read of each: boxes whose leases end far ahead cost no
// call; one ending soon is renewed; the hub's life is the plan's.
func TestExtendFromTheList(t *testing.T) {
	now := time.Now()
	listed := []any{
		map[string]any{"sandboxID": "far", "metadata": map[string]string{MetaRole: "pod"}, "startedAt": now.Add(-time.Hour), "endAt": now.Add(25 * time.Minute)},
		map[string]any{"sandboxID": "h", "metadata": map[string]string{MetaRole: "hub"}, "startedAt": now.Add(-time.Hour), "endAt": now.Add(2 * time.Minute)},
	}
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /v2/sandboxes": func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, listed) },
	})
	p := testPool(t, c, pool.E2BPro, func(cfg *pool.Config) { cfg.Timeout = 2 * time.Minute })
	running, err := p.Running(t.Context())
	if err != nil || len(running) != 2 {
		t.Fatalf("running %v %v", running, err)
	}
	if err := p.Extend(t.Context(), []string{"far", "h"}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.at("POST /sandboxes/far/timeout")); n != 0 {
		t.Errorf("%d extensions of a box with 25 minutes left", n)
	}
	var b struct {
		Timeout int `json:"timeout"`
	}
	ext := f.at("POST /sandboxes/h/timeout")
	if len(ext) != 1 {
		t.Fatalf("%d extensions of the hub", len(ext))
	}
	decode(t, ext[0].Body, &b)
	if b.Timeout != int(Lease/time.Second) {
		t.Errorf("hub extended by %ds, want the lease", b.Timeout)
	}
	if n := len(f.at("GET /sandboxes/far")) + len(f.at("GET /sandboxes/h")); n != 0 {
		t.Errorf("%d reads of single boxes", n)
	}
	// Unknown boxes: one list of the pool, then the same rule.
	q := testPool(t, c, pool.E2BPro, nil)
	lists := len(f.at("GET /v2/sandboxes"))
	if err := q.Extend(t.Context(), []string{"far", "gone-already"}); err != nil {
		t.Fatal(err)
	}
	if len(f.at("GET /v2/sandboxes")) != lists+1 || len(f.at("POST /sandboxes/far/timeout")) != 0 || len(f.at("POST /sandboxes/gone-already/timeout")) != 0 {
		t.Error("unknown boxes were not learned from one list")
	}
}
