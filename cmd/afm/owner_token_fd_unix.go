//go:build !windows

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Accepts only an inherited open pipe: afm's own files would reuse a free number, and a regular file is refused.
func adoptOwnerTokenFD(fd int) (*os.File, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, errors.New("is not an open descriptor")
	}
	if st.Mode&unix.S_IFMT != unix.S_IFIFO {
		return nil, errors.New("is not a pipe")
	}
	unix.CloseOnExec(fd)
	return os.NewFile(uintptr(fd), "owner-token"), nil
}
