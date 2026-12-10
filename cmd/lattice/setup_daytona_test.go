package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/actava-ai/lattice/internal/daytonax"
	"github.com/actava-ai/lattice/internal/setup"
)

// fakeDaytona answers the key check as a Daytona v2 control plane would;
// nothing reaches Daytona.
func fakeDaytona(t *testing.T, status int, perms string) *[]string {
	t.Helper()
	var auths []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api-keys/current", func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"project_permissions":` + perms + `,"context":{"org_id":"o1"}}`))
		}
	})
	mux.HandleFunc("GET /orgs/o1/limits", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"sandboxes":{"concurrent":{"limit":100}}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv(daytonax.URLEnv, srv.URL)
	return &auths
}

// allScopes is a permission list with every scope lattice uses, as JSON.
func allScopes() string {
	scopes, _ := json.Marshal(daytonax.Scopes) // a list of strings always encodes
	return string(scopes)
}

// checkDaytona turns Daytona's answers into the errors setup tells apart.
func TestSetupCheckDaytona(t *testing.T) {
	all := allScopes()
	for _, tc := range []struct {
		name   string
		status int
		perms  string
		want   func(setup.DaytonaAccount, error) bool
	}{
		{"a key that works", http.StatusOK, all, func(a setup.DaytonaAccount, err error) bool { return err == nil && a.Concurrent == 100 }},
		{"refused", http.StatusUnauthorized, "", func(_ setup.DaytonaAccount, err error) bool { return errors.Is(err, setup.ErrDaytonaRefused) }},
		{"forbidden", http.StatusForbidden, "", func(_ setup.DaytonaAccount, err error) bool {
			var s setup.DaytonaScopes
			return errors.As(err, &s) && len(s) == 0
		}},
		{"answered, not about the key", http.StatusBadRequest, "", func(_ setup.DaytonaAccount, err error) bool {
			_, ok := errors.AsType[setup.DaytonaAnswered](err)
			return ok
		}},
		{"an empty permission list lacks every scope", http.StatusOK, `[]`, func(_ setup.DaytonaAccount, err error) bool {
			var s setup.DaytonaScopes
			return errors.As(err, &s) && slices.Equal([]string(s), daytonax.Scopes)
		}},
		{"short of scopes", http.StatusOK, `["read:sandboxes"]`, func(_ setup.DaytonaAccount, err error) bool {
			var s setup.DaytonaScopes
			return errors.As(err, &s) && slices.Contains(s, "read:limits")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeDaytona(t, tc.status, tc.perms)
			a, err := checkDaytona(t.Context(), t.TempDir(), "dtn_pasted")
			if !tc.want(a, err) {
				t.Errorf("checkDaytona = %+v, %v", a, err)
			}
		})
	}
}

// Key "" checks the key DAYTONA_API_KEY or the key file holds; a pasted
// key is kept 0600.
func TestSetupDaytonaKeyFile(t *testing.T) {
	auths := fakeDaytona(t, http.StatusOK, allScopes())
	t.Setenv(daytonax.KeyEnv, "")
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	env := setupEnv()
	if _, ok := env.DaytonaKey(); ok {
		t.Error("a key found in an empty home")
	}
	if _, err := env.CheckDaytona(t.Context(), ""); !errors.Is(err, daytonax.ErrNoKey) {
		t.Errorf("no key: %v", err)
	}
	if err := env.SaveDaytonaKey("dtn_file"); err != nil {
		t.Fatal(err)
	}
	if src, ok := env.DaytonaKey(); !ok || filepath.Base(src) != "key" {
		t.Errorf("key file not found: %q", src)
	}
	fi, err := os.Stat(filepath.Join(home, "daytona", "key"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v, %v", fi, err)
	}
	if _, err := checkDaytona(t.Context(), home, ""); err != nil || !slices.Equal(*auths, []string{"Bearer dtn_file"}) {
		t.Errorf("file key: %v, sent %q", err, *auths)
	}
	t.Setenv(daytonax.KeyEnv, "dtn_env")
	if _, err := checkDaytona(t.Context(), home, ""); err != nil || (*auths)[1] != "Bearer dtn_env" {
		t.Errorf("env key: %v, sent %q", err, *auths)
	}
}
