//go:build unix

package runfile

import (
	"os"

	"golang.org/x/sys/unix"
)

// Never through a symlink; O_NONBLOCK keeps a FIFO from blocking the open, the caller rejects non-regular files.
func openAt(dir *os.File, name string, wantDir bool) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	if wantDir {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(int(dir.Fd()), name, flags, 0)
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	return os.NewFile(uintptr(fd), name), nil
}
