package e2bx

import (
	"errors"
	"strings"
	"testing"
)

// No test reaches E2B by accident: its control plane and its sandboxes'
// hosts are refused in a test binary unless it opts in; a test server is
// called.
func TestUnderTest(t *testing.T) {
	for _, u := range []string{DefaultURL + "/v2/sandboxes", "https://sandbox.e2b.app/process.Process/Start", "https://7070-sb1.e2b.app/v1/id", "https://api.e2b.dev/x"} {
		t.Setenv(LiveTestEnv, "")
		if err := underTest(u); !errors.Is(err, ErrUnderTest) {
			t.Errorf("%s: %v", u, err)
		}
		t.Setenv(LiveTestEnv, "1")
		if err := underTest(u); err != nil {
			t.Errorf("%s opted in: %v", u, err)
		}
	}
	t.Setenv(LiveTestEnv, "")
	if err := underTest("http://127.0.0.1:4321/v2/sandboxes"); err != nil {
		t.Errorf("a test server: %v", err)
	}
	t.Setenv(URLEnv, "")
	if err := Check(t.Context(), "e2b_k"); !errors.Is(err, ErrUnderTest) || !strings.Contains(err.Error(), LiveTestEnv+"=1") {
		t.Errorf("check on the real API: %v", err)
	}
	t.Setenv(SandboxURLEnv, "")
	if _, err := NewClient("k").exec(t.Context(), envd{id: "sb1"}, []string{"true"}, nil, execIO{}); !errors.Is(err, ErrUnderTest) {
		t.Errorf("exec on a real sandbox: %v", err)
	}
}
