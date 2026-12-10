package poolctl

import (
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

// A note to a running unit goes to its folder on the volume where the
// volume can rename, and to its local folder, appended, where it cannot:
// the pod mirrors that folder to the volume.
func TestNoteByTraits(t *testing.T) {
	const vol = "/lattice/runs/c/units/u/steer.md"
	for _, tc := range []struct {
		name   string
		traits pool.VolumeTraits
		path   string
	}{
		{"modal", pool.FullVolume, vol},
		{"bucket", bucket, "/home/agent/units/u/steer.md"}, // local disk appends
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, fb := fakeCtl(t, tc.traits)
			reg := Registry{Boxes: map[string]Box{"c-w001": {ID: "sb-1", Agents: []string{"c-u-1"}}}}
			if err := reg.save(c.registryPath()); err != nil {
				t.Fatal(err)
			}
			if err := c.Note(t.Context(), "c-u-1", vol, "note\n"); err != nil {
				t.Fatal(err)
			}
			s := fb.scripts()
			if !strings.HasSuffix(strings.TrimSpace(s), " note "+tc.path) {
				t.Errorf("note went to:\n%s\nwant %s", s, tc.path)
			}
			if !strings.Contains(s, `cat >> "$1"`) {
				t.Errorf("the note is not appended:\n%s", s)
			}
		})
	}
}

// Only a file in a unit's folder has a local place.
func TestNoteTargetOutsideAUnit(t *testing.T) {
	for _, p := range []string{"/lattice/runs/c/units.json", "/lattice/mail/a/x.json", "/lattice/runs/c/other/u/x"} {
		if got, v := noteTarget(bucket, p); got != p || v != bucket {
			t.Errorf("noteTarget(%q) = %q, %+v; want it unchanged", p, got, v)
		}
	}
}
