//go:build unix

package mcp

import (
	"errors"
	"os"
	"syscall"
)

// openNoFollowNonBlocking refuses a symlink and keeps the open of a FIFO from waiting for a writer.
const openNoFollowNonBlocking = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func checkSingleLink(_ *os.File, info os.FileInfo) error {
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 {
		return errors.New("question file has more than one link")
	}
	return nil
}
