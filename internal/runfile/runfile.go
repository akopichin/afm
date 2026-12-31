// Package runfile reads agent-writable run files so no symlink, FIFO or huge file can redirect, block or exhaust.
package runfile

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
)

var ErrTooLarge = errors.New("file is too large")

var errNotRegular = errors.New("not a regular file")

// LookupHook is a test seam, run once the directory parts[:i+1] of rel is held by descriptor.
var LookupHook func(rel string, i int)

// Opens component by component from the parent's descriptor: a swap during the walk cannot redirect it.
func OpenBeneath(root *os.Root, rel string, wantDir bool) (*os.File, error) {
	parts := strings.Split(rel, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\\x00") {
			return nil, errors.New("invalid run file path")
		}
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	last := len(parts) - 1
	for i, part := range parts[:last] {
		next, err := openAt(dir, part, true)
		_ = dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
		if LookupHook != nil {
			LookupHook(rel, i)
		}
	}
	defer dir.Close()
	return openAt(dir, parts[last], wantDir)
}

// Reads come from the file the descriptor pinned, whatever is renamed afterwards.
func Open(root *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	f, err := OpenBeneath(root, rel, false)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errNotRegular
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// Read returns ErrTooLarge past limit, also when the file grows while read.
func Read(root *os.Root, rel string, limit int64) ([]byte, error) {
	f, info, err := Open(root, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info.Size() > limit {
		return nil, ErrTooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, ErrTooLarge
	}
	return raw, nil
}
