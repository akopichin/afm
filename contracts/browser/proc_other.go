//go:build !unix

package browser

import "os/exec"

// no-op outside unix (live Chrome is macOS/Linux only)
func setPgid(cmd *exec.Cmd) {}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// no signal probe: assume alive so the sweep never deletes a live profile
var processAlive = func(pid int) bool { return pid > 0 }
