package prefs

import (
	"path/filepath"
	"testing"
)

func TestAdmiralMaxClamped(t *testing.T) {
	t.Setenv("LATTICE_CONFIG", filepath.Join(t.TempDir(), "nope.toml"))
	if p, _ := Load(); p.AdmiralMax() != 3 {
		t.Errorf("default: %d", p.AdmiralMax())
	}
	for in, want := range map[string]int{"2": 2, "3": 3, "9": 3} {
		write(t, "[admiral]\nmax = "+in+"\n")
		p, err := Load()
		if err != nil || p.AdmiralMax() != want {
			t.Errorf("max %s: %d %v, want %d", in, p.AdmiralMax(), err, want)
		}
	}
}

func TestAdmiralTools(t *testing.T) {
	t.Setenv("LATTICE_CONFIG", filepath.Join(t.TempDir(), "nope.toml"))
	if p, _ := Load(); p.AdmiralTools() != "lattice" {
		t.Errorf("default: %q", p.AdmiralTools())
	}
	for _, tc := range []struct {
		in, want string
		isErr    bool
	}{
		{`"standard"`, AdmiralStandard, false},
		{`"lattice"`, "lattice", false},
		{`"all"`, "", true},
	} {
		write(t, "[admiral]\ntools = "+tc.in+"\n")
		p, err := Load()
		if (err != nil) != tc.isErr || (err == nil && p.AdmiralTools() != tc.want) {
			t.Errorf("tools %s: %v, %v; want %q (error %v)", tc.in, p, err, tc.want, tc.isErr)
		}
	}
}
