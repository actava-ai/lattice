package pod

import (
	"errors"
	"io/fs"
	"testing"
	"time"
)

// A volume mid-reload refuses mkdir for a moment; a unit's start waits it
// out, and any other error comes back at once.
func TestMkdirVolumeWaitsOutAReload(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fail      int // calls that fail before one succeeds
		err       error
		wantCalls int
		wantErr   bool
	}{
		{"refused twice, then made", 2, fs.ErrPermission, 3, false},
		{"refused every time", 99, fs.ErrPermission, 8, true},
		{"another error is not retried", 99, fs.ErrExist, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			oldMk, oldWait := mkdirAll, volWait
			t.Cleanup(func() { mkdirAll, volWait = oldMk, oldWait })
			volWait = time.Millisecond
			mkdirAll = func(string, fs.FileMode) error {
				calls++
				if calls <= tc.fail {
					return &fs.PathError{Op: "mkdir", Path: "/lattice/runs", Err: tc.err}
				}
				return nil
			}
			err := mkdirVolume(t.TempDir(), 0o755)
			if calls != tc.wantCalls || (err != nil) != tc.wantErr {
				t.Fatalf("calls %d, err %v; want %d calls, error %v", calls, err, tc.wantCalls, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, tc.err) {
				t.Fatalf("err %v, want %v", err, tc.err)
			}
		})
	}
}
