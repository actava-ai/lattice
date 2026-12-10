package daytonax

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

func TestEnsureImage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		get    func(w http.ResponseWriter, polls int32) // GET /images/{ref}; polls counts the waits
		post   func(w http.ResponseWriter)
		posted bool
		errHas string
	}{
		{"exists: no build", func(w http.ResponseWriter, _ int32) {
			reply(w, 200, map[string]string{"id": "img_1", "status": "ready"})
		}, nil, false, ""},
		{"missing: built, then polled to ready", func(w http.ResponseWriter, polls int32) {
			switch {
			case polls == 0:
				apiErr(w, 404, "IMAGE_NOT_FOUND", "")
			case polls < 3:
				reply(w, 200, map[string]string{"id": "img_1", "status": "building"})
			default:
				reply(w, 200, map[string]string{"id": "img_1", "status": "ready"})
			}
		}, func(w http.ResponseWriter) { reply(w, 202, map[string]string{"id": "img_1", "status": "pending"}) }, true, ""},
		{"failed build says why", func(w http.ResponseWriter, polls int32) {
			if polls == 0 {
				apiErr(w, 404, "NOT_FOUND", "")
				return
			}
			reply(w, 200, map[string]any{"id": "img_1", "status": "failed", "last_build": map[string]string{"status": "failed", "error": "E: Unable to locate package nope"}})
		}, func(w http.ResponseWriter) { reply(w, 202, map[string]string{"id": "img_1", "status": "pending"}) }, true, "Unable to locate package nope"},
		{"failed with the image's own reason", func(w http.ResponseWriter, polls int32) {
			if polls == 0 {
				apiErr(w, 404, "NOT_FOUND", "")
				return
			}
			reply(w, 200, map[string]any{"id": "img_1", "status": "failed", "error": "base image not found", "last_build": nil})
		}, func(w http.ResponseWriter) { reply(w, 202, map[string]string{"id": "img_1", "status": "pending"}) }, true, "base image not found"},
		{"name taken: polled by name", func(w http.ResponseWriter, polls int32) {
			if polls == 0 {
				apiErr(w, 404, "IMAGE_NOT_FOUND", "")
				return
			}
			reply(w, 200, map[string]string{"id": "img_2", "status": "ready"})
		}, func(w http.ResponseWriter) { apiErr(w, 409, "IMAGE_NAME_TAKEN", "") }, true, ""},
		{"found failed: deleted and built again", func(w http.ResponseWriter, polls int32) {
			if polls == 0 {
				reply(w, 200, map[string]any{"id": "img_old", "status": "failed", "last_build": map[string]string{"error": "network blip"}})
				return
			}
			reply(w, 200, map[string]string{"id": "img_1", "status": "ready"})
		}, func(w http.ResponseWriter) { reply(w, 202, map[string]string{"id": "img_1", "status": "pending"}) }, true, ""},
		{"found failed, fails again: says how to recover", func(w http.ResponseWriter, _ int32) {
			reply(w, 200, map[string]any{"id": "img_old", "status": "failed", "last_build": map[string]string{"error": "bad line"}})
		}, func(w http.ResponseWriter) { reply(w, 202, map[string]string{"id": "img_1", "status": "pending"}) }, true, "bad line (fix the pool's image or setup lines"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var polls atomic.Int32
			f, c := newFake(t, map[string]http.HandlerFunc{
				"GET /images/{ref}":    func(w http.ResponseWriter, _ *http.Request) { tc.get(w, polls.Add(1)-1) },
				"DELETE /images/{ref}": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(202) },
				"POST /images": func(w http.ResponseWriter, _ *http.Request) {
					if tc.post != nil {
						tc.post(w)
					}
				},
			})
			cfg := pool.Defaults("p")
			err := c.ensureImage(t.Context(), imageName(cfg), dockerfile(cfg), "eu")
			if (err == nil) != (tc.errHas == "") || (err != nil && !strings.Contains(err.Error(), tc.errHas)) {
				t.Fatalf("err %v, want %q", err, tc.errHas)
			}
			if dels := f.seen("DELETE /images/"); strings.HasPrefix(tc.name, "found failed") != (len(dels) == 1 && dels[0].Path == "/images/img_old") {
				t.Errorf("deletes %+v", dels)
			}
			posts := f.seen("POST /images")
			if (len(posts) == 1) != tc.posted {
				t.Fatalf("%d builds, want posted %v", len(posts), tc.posted)
			}
			if tc.posted {
				var b struct {
					Name, Dockerfile string
					Region           string `json:"region_id"`
				}
				decode(t, posts[0].Body, &b)
				if b.Name != imageName(cfg) || b.Region != "eu" || !strings.HasPrefix(b.Dockerfile, "FROM "+cfg.Image+"\n") || !strings.Contains(b.Dockerfile, "tmux") || !strings.Contains(b.Dockerfile, "claude-code") {
					t.Errorf("build body %+v", b)
				}
			}
		})
	}
}

// An image is named by its contents: other setup lines, another name.
func TestImageName(t *testing.T) {
	a, b := pool.Defaults("p"), pool.Defaults("q")
	if imageName(a) != imageName(b) || !strings.HasPrefix(imageName(a), "lattice-") {
		t.Errorf("same contents, names %s %s", imageName(a), imageName(b))
	}
	b.Setup = append(b.Setup, "RUN echo more")
	if imageName(a) == imageName(b) {
		t.Error("other setup lines kept the name")
	}
}

func TestEnsureVolume(t *testing.T) {
	var made atomic.Bool
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /volumes/{name}": func(w http.ResponseWriter, _ *http.Request) {
			if !made.Load() {
				apiErr(w, 404, "NOT_FOUND", "")
				return
			}
			reply(w, 200, map[string]string{"id": "vol_1", "status": "ready"})
		},
		"POST /volumes": func(w http.ResponseWriter, _ *http.Request) {
			made.Store(true)
			reply(w, 201, map[string]string{"id": "vol_1", "status": "pending"})
		},
	})
	if err := c.ensureVolume(t.Context(), "lattice-shared"); err != nil {
		t.Fatal(err)
	}
	posts := f.seen("POST /volumes")
	if len(posts) != 1 {
		t.Fatalf("%d creates", len(posts))
	}
	var b map[string]string
	decode(t, posts[0].Body, &b)
	if b["name"] != "lattice-shared" || b["type"] != "bucket" {
		t.Errorf("create body %v, want a bucket volume", b)
	}
}
