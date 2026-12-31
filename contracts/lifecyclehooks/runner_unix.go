//go:build !windows

package lifecyclehooks

import (
	"os/exec"
	"syscall"
)

// setProcessGroup перед Start делает команду лидером группы, чтобы -pid дошёл до всех потомков.
func killProcessGroup(cmd *exec.Cmd, sig syscall.Signal) {
	if cmd.Process == nil {
		return
	}
	if err := syscall.Kill(-cmd.Process.Pid, sig); err != nil {
		_ = cmd.Process.Signal(sig)
	}
}

func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
