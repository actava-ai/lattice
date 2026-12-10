package campaign

// A campaign without a runner. A campaign's log says what its
// units did, not whether anything still drives it: a runner killed by a
// signal, or one whose start failed, left campaigns that read "running"
// forever. Whether a runner drives it is runner.lock's (the kernel
// drops the lock when the process dies, however it dies); a start that
// fails writes EvEnded with why; and each step rewrites runner.json with
// its time, which says when the last runner stepped and whether one has
// stepped since a failed start. It also holds the runner's rate-limit brake
// (ratelimit.go), which lives in the runner's memory, so the view can say
// it: the runner is its only writer.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// RunnerStopped is a campaign's state while units are left and no runner
// drives it: `lattice campaign resume` picks it up.
const RunnerStopped = "runner stopped"

// beatFile is the last step's record, in a campaign's dir.
const beatFile = "runner.json"

// Beat is a runner's last step.
type Beat struct {
	At time.Time `json:"at"`
	// Cap is how many attempts may run at once since a rate limit halved
	// them (the runner's brake); 0 is no brake.
	Cap int `json:"cap,omitempty"`
	// Braked are the accounts whose cells a rate limit halved, by name:
	// with accounts the brake is each account's (accounts.Balancer).
	Braked []string `json:"braked,omitempty"`
}

// WriteBeat rewrites the last step's record in campaign dir dir.
func WriteBeat(dir string, b Beat) error {
	data, err := json.Marshal(b)
	if err != nil {
		return fmt.Errorf("runner heartbeat: %w", err)
	}
	tmp := filepath.Join(dir, beatFile+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("runner heartbeat: %w", err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, beatFile)); err != nil {
		return fmt.Errorf("runner heartbeat: %w", err)
	}
	return nil
}

// beat rewrites runner.json: this step's time and the brakes.
func (r *Runner) beat() {
	if r.Log.Path == "" { // a runner tested without a campaign dir
		return
	}
	if err := WriteBeat(filepath.Dir(r.Log.Path), Beat{At: r.Now().UTC(), Cap: r.cap, Braked: r.braked()}); err != nil {
		fmt.Fprintln(r.Out, "lattice campaign:", err)
	}
}

// braked is the accounts a rate limit halved, nil without accounts.
func (r *Runner) braked() []string {
	if r.Accounts == nil {
		return nil
	}
	return r.Accounts.Braked()
}

// ReadBeat is the last step's record in campaign dir dir; false when there
// is none (no runner has stepped since lattice kept one).
func ReadBeat(dir string) (Beat, bool) {
	data, err := os.ReadFile(filepath.Join(dir, beatFile))
	if err != nil {
		return Beat{}, false
	}
	var b Beat
	if json.Unmarshal(data, &b) != nil {
		return Beat{}, false
	}
	return b, true
}

// Unattended reports whether campaign id has units left and no runner
// holds its lock.
func Unattended(home, id string, st *State) bool {
	return !Finished(st) && !RunnerAlive(home, id)
}

// StartFailure is why the last runner could not start, when no runner has
// stepped since; "" once one has (an old failure is not the news).
func StartFailure(dir string, st *State) string {
	if b, ok := ReadBeat(dir); ok && b.At.After(st.HaltedAt) {
		return ""
	}
	return st.Halted
}

// Status is Summarize, with RunnerStopped in place of running when nothing
// drives the campaign (Unattended). A paused one stays paused: its Line
// reads "runner stopped (paused)".
func Status(home, id string, s Spec, st *State) Summary {
	sum := Summarize(s, st)
	if sum.State == "running" && Unattended(home, id, st) {
		sum.State = RunnerStopped
	}
	return sum
}

// ResumeHint is how to pick up a campaign whose runner stopped.
func ResumeHint(id string) string { return "resume with `lattice campaign resume " + id + "`" }
