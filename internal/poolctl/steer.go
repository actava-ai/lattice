package poolctl

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
)

// AppendOnVolume adds text to the end of path on the volume through the
// hub, when path's folder is there: a retried unit's note reaches its
// folder whichever worker pod runs it next. The folder belongs
// to the unit's agent and is never made here, so a unit that never ran in
// a pod gets nothing on the volume.
func (c *Ctl) AppendOnVolume(ctx context.Context, path, text string) error {
	if c.hub == "" {
		return errors.New("pool: AppendOnVolume before Up")
	}
	// One try after a reload, not hubRetry: a try that wrote and then
	// failed would add the text twice.
	if err := c.reloadHub(ctx); err != nil {
		return fmt.Errorf("append to %s: %w", path, err)
	}
	vol := c.B.Volume()
	script := appendScript(vol, `[ -d "$(dirname "$1")" ] || exit 0; `) + commit(vol)
	_, err := c.hubExecIn(ctx, strings.NewReader(text), "sh", "-c", script, "append", path)
	if err != nil {
		return fmt.Errorf("append to %s: %w", path, err)
	}
	return nil
}

// localDisk is a sandbox's own disk: it allows everything.
var localDisk = pool.VolumeTraits{Rename: true, Append: true, Chmod: true}

// noteTarget is where a note to a running unit goes, and what that place
// allows. Where the volume cannot rename, the unit's folder is local in its
// sandbox and mirrored to the volume, so the note is appended
// there, on local disk, and the mirror carries it to the volume.
func noteTarget(vol pool.VolumeTraits, path string) (string, pool.VolumeTraits) {
	if vol.Rename {
		return path, vol
	}
	if local, ok := pool.LocalUnitPath(path); ok {
		return local, localDisk
	}
	return path, vol
}
