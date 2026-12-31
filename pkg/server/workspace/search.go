package workspace

import (
	"cmp"
	"context"
	"os"
	"path"
	"slices"
	"strings"
)

// Lower rank is better.
type scoredEntry struct {
	entry Entry
	score int
}

func toLowerASCII(s string) string { return strings.ToLower(s) }

// Ranks: exact basename, basename prefix, basename substring, path substring.
func rankMatch(needle, name, fullPath string) (int, bool) {
	ln := strings.ToLower(name)
	switch {
	case ln == needle:
		return 0, true
	case strings.HasPrefix(ln, needle):
		return 1, true
	case strings.Contains(ln, needle):
		return 2, true
	case strings.Contains(strings.ToLower(fullPath), needle):
		return 3, true
	default:
		return 0, false
	}
}

func sortScored(rs []scoredEntry) {
	slices.SortFunc(rs, func(a, b scoredEntry) int {
		if a.score != b.score {
			return cmp.Compare(a.score, b.score)
		}
		if la, lb := len(a.entry.Path), len(b.entry.Path); la != lb {
			return cmp.Compare(la, lb)
		}
		return cmp.Compare(a.entry.Path, b.entry.Path)
	})
}

const maxSearchQueryBytes = 256

// maxSearchScan caps entries walked, maxSearchResults the ranked window.
var (
	maxSearchScan    = 100_000
	maxSearchResults = 200
)

var searchSkipDirs = map[string]bool{
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	".next":        true,
	"target":       true,
}

func (fs *fsImpl) Search(ctx context.Context, rootID, query string) (SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	if query == "" || len(query) > maxSearchQueryBytes {
		return SearchResult{}, ErrInvalidRootOrPath
	}
	rh, _, err := fs.resolve(rootID, ".")
	if err != nil {
		return SearchResult{}, err
	}
	needle := toLowerASCII(query)

	var (
		results   []scoredEntry
		scanned   int
		truncated bool
	)
	queue := []string{"."}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return SearchResult{}, err
		}
		dirRel := queue[0]
		queue = queue[1:]

		fd, err := rh.openat(dirRel, openDirReadOnly)
		if err != nil {
			// Best-effort over a live tree: a vanished or symlinked dir is skipped.
			continue
		}
		f := os.NewFile(uintptr(fd), dirRel)
		remaining := maxSearchScan - scanned
		// dirTruncated: more entries than the remaining budget.
		dirents, dirTruncated, rerr := readDirBounded(ctx, f, remaining)
		_ = f.Close()
		if rerr != nil {
			// Only cancellation aborts; other read errors skip this directory.
			if ctx.Err() != nil {
				return SearchResult{}, ctx.Err()
			}
			continue
		}

		for i, d := range dirents {
			// The frontend aborts on every keystroke and root switch.
			if i%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return SearchResult{}, err
				}
			}
			scanned++
			name := d.Name()
			if isHiddenName(name) {
				continue
			}
			if d.IsDir() {
				if !searchSkipDirs[name] {
					queue = append(queue, path.Join(dirRel, name))
				}
				continue
			}
			// Rank before buildEntry so only matches pay for its stat.
			relPath := path.Join(dirRel, name)
			score, ok := rankMatch(needle, name, relPath)
			if !ok {
				continue
			}
			e := buildEntry(dirRel, d, name)
			if !e.Selectable {
				continue
			}
			results = append(results, scoredEntry{entry: e, score: score})
		}

		// Checked after processing, so an entry exactly on the boundary is still ranked.
		if dirTruncated {
			truncated = true
			break
		}
		if scanned >= maxSearchScan {
			truncated = len(queue) > 0
			break
		}
	}

	sortScored(results)
	if len(results) > maxSearchResults {
		results = results[:maxSearchResults]
		truncated = true
	}
	entries := make([]Entry, len(results))
	for i, r := range results {
		entries[i] = r.entry
	}
	return SearchResult{Entries: entries, Truncated: truncated}, nil
}
