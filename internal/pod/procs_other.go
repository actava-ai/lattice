//go:build !unix

package pod

import "os/exec"

// ownGroup leaves cmd in this process's group: there are no process
// groups to start it in here.
func ownGroup(*exec.Cmd) {}

// killGroup ends cmd itself.
func killGroup(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
