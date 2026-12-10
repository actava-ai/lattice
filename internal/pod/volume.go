package pod

// The shared volume refuses writes for a moment while it is reloaded: the
// orchestrator reloads a worker's view from outside so the worker sees
// other sandboxes' writes, and in that window mkdir on the mount fails with
// "operation not permitted" even for folders that are there. Measured
// 2026-12-01, 1,000 units over 10 pods: about 200 unit starts failed that
// way in bursts, and 48 units failed twice and ran out of retries. The hub
// side already waits this out (poolctl hubRetry); the pod does the same.

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// Waiting out a reload: volTries attempts, volWait apart.
var (
	volTries = 8
	volWait  = 500 * time.Millisecond
	mkdirAll = os.MkdirAll
)

// mkdirVolume is os.MkdirAll that waits out a volume reload.
func mkdirVolume(dir string, perm fs.FileMode) error {
	var err error
	for i := range volTries {
		if err = mkdirAll(dir, perm); err == nil || !errors.Is(err, fs.ErrPermission) {
			return err
		}
		if i < volTries-1 {
			time.Sleep(volWait)
		}
	}
	return err
}
