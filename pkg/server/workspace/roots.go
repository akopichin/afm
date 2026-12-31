package workspace

import (
	"path"
	"strings"
)

// Invisible everywhere under a root: rejected by validateRelPath and left out of listings.
const (
	hiddenGitDir = ".git"
	hiddenAfmDir = ".afm"
)

// A case-insensitive bind mount serves ".GIT/config" as ".git/config".
func isHiddenName(name string) bool {
	return strings.EqualFold(name, hiddenGitDir) || strings.EqualFold(name, hiddenAfmDir)
}

func validateRelPath(p string) (string, error) {
	if strings.ContainsRune(p, 0) {
		return "", ErrInvalidRootOrPath
	}
	if p == "" || p == "." {
		return ".", nil
	}
	if path.IsAbs(p) || strings.HasPrefix(p, "/") {
		return "", ErrInvalidRootOrPath
	}
	// Checked on the raw path: path.Clean would resolve "a/../b" and mask a traversal.
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", ErrInvalidRootOrPath
		}
	}
	clean := path.Clean(p)
	for _, seg := range strings.Split(clean, "/") {
		if isHiddenName(seg) {
			return "", ErrNotFound
		}
	}
	return clean, nil
}
