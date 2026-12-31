package mcp

import (
	"errors"
	"io"
	"os"
)

// A polled scan must not block, read without end or repair a file shared with another name (FIFO, device, links).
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
