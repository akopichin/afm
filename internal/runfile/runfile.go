// Package runfile reads agent-writable run files without following a symlink, waiting on a FIFO or reading past a
// limit: whatever an agent puts in a file's place cannot redirect, block or exhaust a reader.
package runfile

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
)

// ErrTooLarge is a file over the limit its reader allows.
var ErrTooLarge = errors.New("file is too large")

var errNotRegular = errors.New("not a regular file")

// LookupHook is a test seam that runs once the directory parts[:i+1] of rel is held by descriptor.
var LookupHook func(rel string, i int)

// OpenBeneath opens the slash-separated rel under root one component at a time from its parent's descriptor,
// refusing symlinks: a component swapped during the walk cannot redirect it, which no pathname recheck promises.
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

// Open opens the regular file rel names. Reads then come from the file the descriptor pinned, whatever is renamed
// afterwards.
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

// Read returns the whole regular file rel names, or ErrTooLarge when it holds more than limit bytes, also when it
// grows while it is read.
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
