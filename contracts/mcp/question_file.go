package mcp

import (
	"errors"
	"io"
	"os"
)

// readQuestionFile reads a question file the way the engine does: a FIFO, device, symlink or hard link in its place
// is refused unread, so a scan polled by the dashboard never blocks on it, reads it without end or repairs a file
// shared with another name. More than MaxQuestionBytes is never read: such a question is malformed anyway.
func readQuestionFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|openNoFollowNonBlocking, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("question is not a regular file")
	}
	if err := checkSingleLink(f, info); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(f, MaxQuestionBytes+1))
}
