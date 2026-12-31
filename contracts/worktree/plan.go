// Package worktree manages per-flow git worktrees: paths, name validation and `git worktree list` parsing.
package worktree

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Plan is where a worktree lives.
type Plan struct {
	Base   string // the project root the worktree is anchored to (absolute)
	Dir    string // <Base>/.worktrees
	Path   string // <Base>/.worktrees/<name>
	Branch string // <name>
}

// PlanFor validates name (flow name or --worktree) and returns where its worktree belongs under base.
func PlanFor(base, name string) (Plan, error) {
	if err := ValidateName(name); err != nil {
		return Plan{}, err
	}
	dir := filepath.Join(base, ".worktrees")
	return Plan{
		Base:   base,
		Dir:    dir,
		Path:   filepath.Join(dir, name),
		Branch: name,
	}, nil
}

// ValidateName: name must work as a git branch and a single path component; a strict allowlist, not git's rules.
// Errors quote the name with %s: callers match the raw name, which %q would escape.
func ValidateName(name string) error {
	if name == "" {
		return fmt.Errorf("worktree: worktree name '%s' is empty", name)
	}
	if name == "." || name == ".." {
		return fmt.Errorf("worktree: worktree name '%s' is not a valid path component", name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("worktree: worktree name '%s' must not contain '..'", name)
	}
	if strings.HasSuffix(name, ".lock") {
		return fmt.Errorf("worktree: worktree name '%s' must not end in '.lock'", name)
	}
	first := rune(name[0])
	if first == '-' || first == '.' {
		return fmt.Errorf("worktree: worktree name '%s' must not start with '-' or '.'", name)
	}
	if strings.HasSuffix(name, ".") {
		return fmt.Errorf("worktree: worktree name '%s' must not end with '.'", name)
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return fmt.Errorf("worktree: worktree name '%s' contains invalid character %q (allowed: letters, digits, '.', '_', '-')", name, r)
		}
	}
	return nil
}
