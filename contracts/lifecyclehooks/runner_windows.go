//go:build windows

package lifecyclehooks

import (
	"os/exec"
	"syscall"
)

// На Windows нет аналога отрицательного PID: сигналим только прямому потомку.
func killProcessGroup(cmd *exec.Cmd, sig syscall.Signal) {
	if cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(sig)
}

func setProcessGroup(cmd *exec.Cmd) {}
