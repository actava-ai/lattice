package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// `lattice pod sync` fails with the reason where the pod has no store or
// the store does not answer; `lattice pod store` will not run without a token.
func TestPodSyncAndStoreRefuse(t *testing.T) {
	root, local := t.TempDir(), t.TempDir()
	if err := runPodSync(t.Context(), root, local, nil, nil); err == nil || !strings.Contains(err.Error(), "no store") {
		t.Errorf("sync with no store: %v", err)
	}
	srv := httptest.NewServer(nil)
	url := srv.URL
	srv.Close()
	r := &pod.Relay{Store: pool.StoreRef{URL: url, Token: "t"}, Root: root, Local: local}
	if _, err := r.Pull(t.Context(), []string{"runs"}); err == nil {
		t.Fatal("pull from a closed store succeeded")
	}
	if err := runPodSync(t.Context(), root, local, nil, nil); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Errorf("sync with the store down: %v", err)
	}
	t.Setenv(pool.StoreTokenEnv, "")
	if err := podStore(nil); err == nil || !strings.Contains(err.Error(), pool.StoreTokenEnv) {
		t.Errorf("store without a token: %v", err)
	}
}

// A pod on a relay pool runs only as root, so its agents (another user)
// cannot read the store's token; Modal's and Daytona's pods are unchanged.
func TestRelayPodMustBeRoot(t *testing.T) {
	relay, full := pool.RelayVolume, pool.FullVolume
	ref := &pool.StoreRef{URL: "http://h", Token: "t"}
	for _, tc := range []struct {
		name    string
		spec    pool.Spec
		euid    int
		refused bool
	}{
		{"relay as a user", pool.Spec{Volume: &relay, Store: ref}, 501, true},
		{"relay as root", pool.Spec{Volume: &relay, Store: ref}, 0, false},
		{"modal as a user", pool.Spec{Volume: &full}, 501, false},
		{"no traits as a user", pool.Spec{}, 501, false},
	} {
		if err := relayAsRoot(tc.spec, tc.euid); (err != nil) != tc.refused {
			t.Errorf("%s: %v, want refused %v", tc.name, err, tc.refused)
		}
	}
}
