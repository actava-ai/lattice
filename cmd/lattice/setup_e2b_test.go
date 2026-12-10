package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/actava-ai/lattice/internal/e2bx"
	"github.com/actava-ai/lattice/internal/setup"
)

// fakeE2B answers the key check as E2B's control plane would; nothing
// reaches E2B.
func fakeE2B(t *testing.T, status int) *[]string {
	t.Helper()
	var keys []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2/sandboxes", func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("X-API-Key"))
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`{"message":"boom"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv(e2bx.URLEnv, srv.URL)
	return &keys
}

// checkE2B turns E2B's answers into the errors setup tells apart.
func TestSetupCheckE2B(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   func(error) bool
	}{
		{"a key that works", http.StatusOK, func(err error) bool { return err == nil }},
		{"refused", http.StatusUnauthorized, func(err error) bool { return errors.Is(err, setup.ErrE2BRefused) }},
		{"answered, not about the key", http.StatusBadRequest, func(err error) bool {
			_, ok := errors.AsType[setup.E2BAnswered](err)
			return ok
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeE2B(t, tc.status)
			if err := checkE2B(t.Context(), t.TempDir(), "e2b_pasted"); !tc.want(err) {
				t.Errorf("checkE2B = %v", err)
			}
		})
	}
}

// Key "" checks the key E2B_API_KEY or the key file holds; a pasted key
// is kept 0600.
func TestSetupE2BKeyFile(t *testing.T) {
	keys := fakeE2B(t, http.StatusOK)
	t.Setenv(e2bx.KeyEnv, "")
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	env := setupEnv()
	if _, ok := env.E2BKey(); ok {
		t.Error("a key found in an empty home")
	}
	if err := env.CheckE2B(t.Context(), ""); !errors.Is(err, e2bx.ErrNoKey) {
		t.Errorf("no key: %v", err)
	}
	if err := env.SaveE2BKey("e2b_file"); err != nil {
		t.Fatal(err)
	}
	if src, ok := env.E2BKey(); !ok || filepath.Base(src) != "key" {
		t.Errorf("key file not found: %q", src)
	}
	fi, err := os.Stat(filepath.Join(home, "e2b", "key"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v, %v", fi, err)
	}
	if err := checkE2B(t.Context(), home, ""); err != nil || !slices.Equal(*keys, []string{"e2b_file"}) {
		t.Errorf("file key: %v, sent %q", err, *keys)
	}
	t.Setenv(e2bx.KeyEnv, "e2b_env")
	if src, _ := env.E2BKey(); src != e2bx.KeyEnv {
		t.Errorf("source with %s set: %q", e2bx.KeyEnv, src)
	}
	if err := checkE2B(t.Context(), home, ""); err != nil || (*keys)[1] != "e2b_env" {
		t.Errorf("env key: %v, sent %q", err, *keys)
	}
}
