package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/campaign"
)

// status prints a campaign's time limits and pause rules on a line of
// their own; a campaign without them prints none.
func TestCampaignStatusPrintsTheWatch(t *testing.T) {
	for _, tc := range []struct {
		name, top, want string
	}{
		{"rules", "unit_time = \"2h\"\nunit_time_max = \"3h\"\npause_on_fail = [\"reflect-*\"]\n", "  watch: units overtime at 2h, stopped at 3h, pauses when reflect-* fails\n"},
		{"none", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("LATTICE_HOME", home)
			t.Setenv("LATTICE_CONFIG", filepath.Join(home, "none.toml"))
			dir := campaign.Dir(home, "c")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			text := "[campaign]\npool = \"p\"\n" + tc.top + "[unit.reflect]\ncount = \"2\"\ncmd = \"true\"\n"
			if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			out := captureOut(t, func() error { return cmdCampaign([]string{"status", "c"}) })
			if got := strings.Contains(out, "watch:"); got != (tc.want != "") || tc.want != "" && !strings.Contains(out, tc.want) {
				t.Errorf("status:\n%s\nwant %q", out, tc.want)
			}
		})
	}
}
