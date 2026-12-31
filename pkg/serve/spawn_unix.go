//go:build unix

package serve

import (
	"os/exec"
	"syscall"
)

// Own session: the child must survive the host and not receive the terminal's signals.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
