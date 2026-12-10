package pool

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A spec written without traits (before they existed, or for Modal) reads
// as a Modal Volume's; one that names them keeps them.
func TestSpecTraits(t *testing.T) {
	for _, tc := range []struct {
		name, js string
		want     VolumeTraits
	}{
		{"absent", `{"pool":"p","sandbox":"b"}`, FullVolume},
		{"bucket", `{"pool":"p","sandbox":"b","volume":{"rename":false,"append":false,"chmod":false,"needs_refresh":false}}`, VolumeTraits{}},
		{"partial", `{"volume":{"rename":true,"chmod":true}}`, VolumeTraits{Rename: true, Chmod: true}},
		{"relay", `{"volume":{"rename":true,"append":true,"chmod":true,"needs_refresh":true,"relay":true}}`, RelayVolume},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s Spec
			if err := json.Unmarshal([]byte(tc.js), &s); err != nil {
				t.Fatal(err)
			}
			if got := s.Traits(); got != tc.want {
				t.Errorf("Traits = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A relay pool's spec carries its store; Modal's and Daytona's carry none
// and say nothing of relay, so their specs read as before.
func TestSpecStore(t *testing.T) {
	relay := RelayVolume
	s := Spec{Pool: "p", Sandbox: "b", Volume: &relay, Store: &StoreRef{URL: "https://h", Token: "t", Headers: map[string]string{"X-A": "1"}}}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back Spec
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Store == nil || back.Store.URL != "https://h" || back.Store.Token != "t" || back.Store.Headers["X-A"] != "1" || !back.Traits().Relay {
		t.Errorf("round trip lost the store: %s", b)
	}
	for _, v := range []VolumeTraits{FullVolume, {}} {
		b, _ := json.Marshal(Spec{Pool: "p", Volume: &v})
		if strings.Contains(string(b), "relay") || strings.Contains(string(b), "store") {
			t.Errorf("a non-relay spec names relay or a store: %s", b)
		}
	}
}

// The traits survive the environment a pod gives its agents; Modal's is
// empty, so a Modal agent gets no new variable.
func TestTraitsEnvRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		t   VolumeTraits
		env string
	}{
		{FullVolume, ""},
		{VolumeTraits{}, "norename,noappend,nochmod,norefresh"},
		{VolumeTraits{Rename: true, NeedsRefresh: true}, "noappend,nochmod"},
	} {
		if got := tc.t.Env(); got != tc.env {
			t.Errorf("Env(%+v) = %q, want %q", tc.t, got, tc.env)
		}
		if got := TraitsFromEnv(tc.env); got != tc.t {
			t.Errorf("TraitsFromEnv(%q) = %+v, want %+v", tc.env, got, tc.t)
		}
	}
}

// ReadRetry tries a torn read again (ESTALE, JSON cut short) and returns
// any other error at once.
func TestReadRetry(t *testing.T) {
	old := readWait
	readWait = time.Millisecond
	t.Cleanup(func() { readWait = old })
	cut := json.Unmarshal([]byte(`{"a":`), &struct{}{})
	if _, ok := errors.AsType[*json.SyntaxError](cut); !ok {
		t.Fatalf("a cut read gives %T, want a SyntaxError", cut)
	}
	for _, tc := range []struct {
		name  string
		fail  error
		tries int
	}{
		{"estale", &fs.PathError{Op: "open", Path: "x", Err: syscall.ESTALE}, 3},
		{"cut json", fmt.Errorf("units: %w", cut), 3},
		{"other", fs.ErrNotExist, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			err := ReadRetry(t.Context(), func() error {
				n++
				if n < 3 {
					return tc.fail
				}
				return nil
			})
			if n != tc.tries || (tc.tries == 3) != (err == nil) {
				t.Errorf("%d tries, err %v; want %d tries", n, err, tc.tries)
			}
		})
	}
}
