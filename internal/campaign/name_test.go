package campaign

import (
	"strings"
	"testing"
)

// [campaign] name is a short slug: lowercase letters, digits and "-", up
// to 16 characters; anything else is refused with a clear error.
func TestParseName(t *testing.T) {
	for _, tc := range []struct {
		name, want, err string
	}{
		{"", "", ""},
		{"lr-sweep", "lr-sweep", ""},
		{"sp500-10k", "sp500-10k", ""},
		{"abcdefghijklmnop", "abcdefghijklmnop", ""},
		{"abcdefghijklmnopq", "", "at most 16"},
		{"LR-Sweep", "", "lowercase letters"},
		{"lr sweep", "", "lowercase letters"},
		{"lr_sweep", "", "lowercase letters"},
		{"é", "", "lowercase letters"},
	} {
		text := "[campaign]\npool = \"p\"\n"
		if tc.name != "" {
			text += "name = \"" + tc.name + "\"\n"
		}
		s, err := Parse(text + "\n[unit.a]\ncmd = \"true\"\n")
		switch {
		case tc.err == "" && (err != nil || s.Name != tc.want):
			t.Errorf("name %q: got %q, %v; want %q", tc.name, s.Name, err, tc.want)
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("name %q: error %v, want one saying %q", tc.name, err, tc.err)
		}
	}
}
