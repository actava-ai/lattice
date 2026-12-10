package daytonax

import (
	"errors"
	"strings"
	"testing"
)

// No test reaches Daytona by accident: a client on the real control plane
// refuses in a test binary before it sends anything, whatever key the
// machine has, and says how a test opts in; a test server is called.
func TestCallRefusesUnderTest(t *testing.T) {
	t.Setenv(URLEnv, "")
	for _, v := range []string{"", "0", "true"} {
		t.Setenv(LiveTestEnv, v)
		_, err := NewClient("dtn_k").check(t.Context())
		if !errors.Is(err, ErrUnderTest) || !strings.Contains(err.Error(), LiveTestEnv+"=1") {
			t.Errorf("%s=%q: check = %v; want the refusal that names the opt-in", LiveTestEnv, v, err)
		}
	}
	t.Setenv(LiveTestEnv, "1")
	if err := NewClient("dtn_k").underTest(); err != nil {
		t.Errorf("opted in: %v", err)
	}
	t.Setenv(LiveTestEnv, "")
	_, c := newFake(t, nil)
	if err := c.underTest(); err != nil {
		t.Errorf("a test server: %v", err)
	}
}
