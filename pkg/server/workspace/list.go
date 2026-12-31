package workspace

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
)

// Larger directories are paginated via NextCursor.
const listPageSize = 500

// Cap before sorting; beyond it Page.Truncated. Mutable for tests.
var maxDirEntries = 50000

// Keeps each ReadDir call bounded too.
const dirReadBatch = 4096

const (
	kindDirectory = "directory"
	kindFile      = "file"
	kindSymlink   = "symlink"
)

// Directories first, then files and symlinks together, both case-insensitive.
func (fs *fsImpl) List(ctx context.Context, rootID, relPath, cursor string) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}

	rh, clean, err := fs.resolve(rootID, relPath)
	if err != nil {
		return Page{}, err
	}

	after := ""
	if cursor != "" {
		after, err = decodeCursor(cursor, rootID, clean)
		if err != nil {
			return Page{}, err
		}
	}

	fd, err := rh.openat(clean, openDirReadOnly)
	if err != nil {
		return Page{}, err
	}
	f := os.NewFile(uintptr(fd), clean)
	defer f.Close()

	dirents, truncated, err := readDirBounded(ctx, f, maxDirEntries)
	if err != nil {
		if ctx.Err() != nil {
			return Page{}, ctx.Err()
		}
		return Page{}, fmt.Errorf("%w: %v", ErrReadFailed, err)
	}

	entries := buildEntries(clean, dirents)
	sortEntries(entries)
	entries = applyCursor(entries, after)

	page := Page{Entries: entries, Truncated: truncated}
	if len(page.Entries) > listPageSize {
		last := page.Entries[listPageSize-1]
		page.Entries = page.Entries[:listPageSize]
		page.NextCursor = encodeCursor(rootID, clean, last.Name)
	}
	return page, nil
}

// In batches, not one f.ReadDir of the whole directory.
func readDirBounded(ctx context.Context, f *os.File, limit int) (entries []os.DirEntry, truncated bool, err error) {
	for len(entries) < limit {
		if cerr := ctx.Err(); cerr != nil {
			return entries, false, cerr
		}
		n := dirReadBatch
		if remaining := limit - len(entries); remaining < n {
			n = remaining
		}
		chunk, derr := f.ReadDir(n)
		entries = append(entries, chunk...)
		if derr != nil {
			if errors.Is(derr, io.EOF) {
				return entries, false, nil
			}
			return entries, false, derr
		}
	}
	// An exact-boundary directory must not be flagged truncated.
	if _, derr := f.ReadDir(1); derr == nil {
		return entries, true, nil
	}
	return entries, false, nil
}

// .git/.afm are skipped.
func buildEntries(dirRelPath string, dirents []os.DirEntry) []Entry {
	entries := make([]Entry, 0, len(dirents))
	for _, d := range dirents {
		name := d.Name()
		if isHiddenName(name) {
			continue
		}
		entries = append(entries, buildEntry(dirRelPath, d, name))
	}
	return entries
}

func buildEntry(dirRelPath string, d os.DirEntry, name string) Entry {
	kind := kindFile
	regular := true
	switch t := d.Type(); {
	case d.IsDir():
		kind = kindDirectory
		regular = false
	case t&os.ModeSymlink != 0:
		kind = kindSymlink
		regular = false
	case t&os.ModeType != 0:
		//
		regular = false
	default:
	}

	e := Entry{
		Name:       name,
		Path:       path.Join(dirRelPath, name),
		Kind:       kind,
		Selectable: regular,
	}
	if regular {
		// A concurrent removal is not fatal: the entry is listed without a size.
		if info, err := d.Info(); err == nil {
			e.Size = info.Size()
		}
		e.Language = detectLanguage(name)
	}
	return e
}

func sortEntries(entries []Entry) {
	slices.SortFunc(entries, func(a, b Entry) int {
		if ad, bd := a.Kind == kindDirectory, b.Kind == kindDirectory; ad != bd {
			if ad {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})
}

func applyCursor(entries []Entry, after string) []Entry {
	if after == "" {
		return entries
	}
	for i, e := range entries {
		if e.Name == after {
			return entries[i+1:]
		}
	}
	return entries
}

const cursorSep = "\x00"

// Binds the position to root+relPath so reuse against another listing is detected.
func encodeCursor(rootID, relPath, name string) string {
	return rootID + cursorSep + relPath + cursorSep + name
}

func decodeCursor(cursor, rootID, relPath string) (string, error) {
	parts := strings.SplitN(cursor, cursorSep, 3)
	if len(parts) != 3 || parts[0] != rootID || parts[1] != relPath {
		return "", ErrInvalidRootOrPath
	}
	return parts[2], nil
}
