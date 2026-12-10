package poolctl

import "testing"

func TestStaleEnv(t *testing.T) {
	now := Fingerprints(map[string]string{"LATTICE_ACCT_A": "tok-a", "LATTICE_ACCT_B": "tok-b"})
	for _, tc := range []struct {
		name string
		have map[string]string
		want bool
	}{
		{"same accounts", Fingerprints(map[string]string{"LATTICE_ACCT_A": "tok-a", "LATTICE_ACCT_B": "tok-b"}), false},
		{"one since removed", Fingerprints(map[string]string{"LATTICE_ACCT_A": "tok-a", "LATTICE_ACCT_B": "tok-b", "LATTICE_ACCT_C": "c"}), false},
		{"one added since", Fingerprints(map[string]string{"LATTICE_ACCT_A": "tok-a"}), true},
		{"one signed in again", Fingerprints(map[string]string{"LATTICE_ACCT_A": "tok-a", "LATTICE_ACCT_B": "old"}), true},
		{"from before pods were stamped", nil, true},
	} {
		if got := StaleEnv(tc.have, now); got != tc.want {
			t.Errorf("%s: stale %v, want %v", tc.name, got, tc.want)
		}
	}
	if StaleEnv(nil, nil) {
		t.Error("no accounts: nothing is stale")
	}
	for k, v := range now {
		if v == "tok-a" || v == "tok-b" || len(v) != 16 {
			t.Errorf("%s fingerprint %q: want 16 hex digits, never the value", k, v)
		}
	}
}
