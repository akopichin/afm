//go:build !unix

package serve

import "os/exec"

// No sessions here; managed runs are only verified on Linux.
func detach(*exec.Cmd) {}
