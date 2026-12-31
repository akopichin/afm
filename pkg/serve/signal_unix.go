//go:build unix

package serve

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// The PID belongs to another process, or its identity cannot be proven.
var errIdentityChanged = errors.New("the process is not the one that was started")

// The handle is taken before the marker check: with pidfd a reused PID cannot get the signal.
func signalProcess(pid int, marker string, sig syscall.Signal) error {
	if marker == "" {
		return fmt.Errorf("pid %d: %w: no start marker recorded", pid, errIdentityChanged)
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	defer func() { _ = p.Release() }()
	got, err := processStart(pid)
	if err != nil {
		return fmt.Errorf("pid %d: %w", pid, err)
	}
	if got != marker {
		return fmt.Errorf("pid %d: %w", pid, errIdentityChanged)
	}
	return p.Signal(sig)
}
