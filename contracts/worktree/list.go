package worktree

import "strings"

// Entry is one record from `git worktree list --porcelain`.
type Entry struct {
	Path     string
	Branch   string // short name, "" when detached or bare
	Detached bool
	Locked   bool
	Prunable bool
}

// ParseList parses `git worktree list --porcelain` output only, not general git porcelain.
func ParseList(out string) []Entry {
	entries := make([]Entry, 0)
	var cur *Entry

	flush := func() {
		if cur != nil {
			entries = append(entries, *cur)
			cur = nil
		}
	}

	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &Entry{Path: strings.TrimPrefix(line, "worktree ")}
		case cur == nil:
		case strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case line == "detached":
			cur.Detached = true
		case line == "bare":
		case line == "locked" || strings.HasPrefix(line, "locked "):
			cur.Locked = true
		case line == "prunable" || strings.HasPrefix(line, "prunable "):
			cur.Prunable = true
		default:
		}
	}
	flush()

	return entries
}
