package pipeline

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// A symlink or, on Windows, any reparse point.
var errLink = errors.New("symlink")

// Test seam: lets a test change the tree just before a path element is opened.
var beforeOpenComponent = func(rel, prefix string) {}

// Each element is opened from the previous directory, so a symlink swapped in even briefly fails the open.
func openNoFollow(root *os.Root, rel string) (*os.File, error) {
	if !fs.ValidPath(rel) {
		return nil, &fs.PathError{Op: "open", Path: rel, Err: fs.ErrInvalid}
	}
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return f, nil
	}
	names := strings.Split(rel, "/")
	for i, name := range names {
		prefix := strings.Join(names[:i+1], "/")
		beforeOpenComponent(rel, prefix)
		next, err := openComponent(f, name)
		f.Close()
		if errors.Is(err, errLink) {
			return nil, fmt.Errorf("%s is a symlink; symlinks are not supported in a package", prefix)
		}
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: prefix, Err: err}
		}
		f = next
	}
	return f, nil
}

// So fs.WalkDir neither follows nor lists through a symlink.
type noFollowFS struct{ root *os.Root }

func (n noFollowFS) Open(name string) (fs.File, error) { return openNoFollow(n.root, name) }

func (n noFollowFS) Stat(name string) (fs.FileInfo, error) {
	f, err := openNoFollow(n.root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
}

// Readdir stats relative to the opened directory; a lazy DirEntry.Info would look the path up again.
func (n noFollowFS) ReadDir(name string) ([]fs.DirEntry, error) {
	f, err := openNoFollow(n.root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	infos, err := f.Readdir(-1)
	if err != nil {
		return nil, err
	}
	entries := make([]fs.DirEntry, len(infos))
	for i, info := range infos {
		entries[i] = fs.FileInfoToDirEntry(info)
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}
