//go:build !linux

package workspace

import "errors"

// New treats it like ENOSYS: zero roots, no error, capability off.
var errUnsupported = errors.New("workspace: secure file browser is only supported on Linux (openat2)")

// Stubs so list.go/content.go compile cross-platform.
const (
	openDirReadOnly      = 0
	openFileReadNonblock = 0
)

type rootHandle struct {
	root Root
	dirf int
}

func openRootDir(string) (int, error) { return -1, errUnsupported }

//nolint:unused // parity stub for the Linux openat; called by Tasks 7-9 read paths
func (r *rootHandle) openat(string, int) (int, error) { return -1, errUnsupported }

func probeOpenat2Supported(int) error { return errUnsupported }

func closeFD(int) error { return nil }

//nolint:unused // parity stub for the Linux gitEntry; called by Diff's repo walk
func (r *rootHandle) gitEntry(string) (isDir, isRegular bool, content []byte, err error) {
	return false, false, nil, errUnsupported
}
