//go:build windows

package mcp

import (
	"errors"
	"os"
	"syscall"
)

// openNoFollowNonBlocking is empty on Windows: an open there does not wait for the other end of a pipe.
const openNoFollowNonBlocking = 0

func checkSingleLink(f *os.File, _ os.FileInfo) error {
	var attr syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &attr); err != nil {
		return err
	}
	if attr.NumberOfLinks != 1 || attr.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("question file is not a regular file with one link")
	}
	return nil
}
