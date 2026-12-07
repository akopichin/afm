package workspace

import (
	"path"
	"strings"
)

// Hidden service subtrees, invisible everywhere under a root: rejected by
// validateRelPath, and filtered out of directory listings in list.go.
const (
	hiddenGitDir = ".git"
	hiddenAfmDir = ".afm"
)

// isHiddenName ignores case: a case-insensitive bind mount serves ".GIT/config" as ".git/config".
func isHiddenName(name string) bool {
	return strings.EqualFold(name, hiddenGitDir) || strings.EqualFold(name, hiddenAfmDir)
}

// validateRelPath cleans and validates a path relative to a root: it rejects absolute paths, `..` escapes,
// NUL bytes, and hidden service subtrees anywhere in the path.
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
	// Reject any ".." segment in the RAW path before cleaning: path.Clean would silently resolve "a/../b" to
	// "b", masking a traversal attempt instead of rejecting it.
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", ErrInvalidRootOrPath
		}
	}
	clean := path.Clean(p)
	for _, seg := range strings.Split(clean, "/") {
		if isHiddenName(seg) {
			return "", ErrNotFound // hidden service subtrees
		}
	}
	return clean, nil
}
