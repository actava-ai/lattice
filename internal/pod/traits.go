package pod

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
)

// What the shared volume allows. The pod reads it from its spec;
// a `lattice pod` command an agent runs reads it from $LATTICE_POOL_VOLUME,
// which the pod gives every agent it starts (unset: a Modal Volume).

// envTraits is the volume's traits as this process's environment gives them.
func envTraits() pool.VolumeTraits { return pool.TraitsFromEnv(os.Getenv(pool.VolumeEnv)) }

// commitIf commits the volume at root where a write needs a commit to be
// seen; a volume that publishes a file when it is closed needs none, and on
// a relay pool the pod's tick pushes what changed (relay.go).
func commitIf(v pool.VolumeTraits, root string) error {
	if !v.NeedsRefresh || v.Relay {
		return nil
	}
	return commit(root)
}

// bareVolume says whether path is on a volume without modes or owners:
// it refuses chown and chmod there, and anyone may write anyway.
func (p *Pod) bareVolume(path string) bool {
	return !p.Spec.Traits().Chmod && strings.HasPrefix(path, p.Root+string(filepath.Separator))
}

// volumeDirs makes the volume's folders agents write in as the agent user,
// open to all (1777) where the volume has modes and agents are another
// user than the pod.
func (p *Pod) volumeDirs() error {
	for _, d := range []string{"mail", "runs", "feed"} {
		dir := filepath.Join(p.Root, d)
		if err := mkdirVolume(dir, 0o755); err != nil {
			return fmt.Errorf("pod: make %s: %w", dir, err)
		}
		if p.Chown == nil || p.bareVolume(dir) {
			continue // agents run as this user (the laptop), or the volume has no modes: nothing to open up
		}
		if err := os.Chmod(dir, 0o1777); err != nil {
			return fmt.Errorf("pod: open %s to agents: %w", dir, err)
		}
	}
	return nil
}
