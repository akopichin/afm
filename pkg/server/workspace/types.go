// Package workspace is the core of the Docker project file browser; its values are served as JSON.
package workspace

import "time"

// Never serialized: Path is the absolute path inside the container.
type Root struct {
	ID, Label, Path, Kind string
	MountReadOnly         bool
}

// HasWorktrees is filled by the roots handler (Roots() stays git-free) and gates the "vs base" view.
type RootView struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Kind          string `json:"kind"`
	MountReadOnly bool   `json:"mount_read_only"`
	HasWorktrees  bool   `json:"has_worktrees"`
}

type Entry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Size       int64  `json:"size,omitempty"`
	Language   string `json:"language,omitempty"`
	Selectable bool   `json:"selectable"`
}

type Page struct {
	Entries    []Entry `json:"entries"`
	NextCursor string  `json:"next_cursor,omitempty"`
	Truncated  bool    `json:"truncated,omitempty"`
}

type SearchResult struct {
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated,omitempty"`
}

type File struct {
	Path        string    `json:"path"`
	DisplayPath string    `json:"display_path"`
	Reference   string    `json:"reference"`
	Language    string    `json:"language"`
	Size        int64     `json:"size"`
	ModifiedAt  time.Time `json:"modified_at"`
	Content     string    `json:"content"`
	ETag        string    `json:"-"` // sent as an HTTP header, never in the JSON body
}

type Reference struct {
	Path        string `json:"path"`
	DisplayPath string `json:"display_path"`
	Reference   string `json:"reference"`
}

type Diff struct {
	Path      string `json:"path"`
	Baseline  string `json:"baseline"`
	Status    string `json:"status"` // clean | modified | added
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
	Diff      string `json:"diff"`
}

type ChangeStatus string

const (
	ChangeModified ChangeStatus = "modified"
	ChangeAdded    ChangeStatus = "added"
	ChangeDeleted  ChangeStatus = "deleted"
)

// Selectable only for a currently regular file; others are listed but not openable.
type Change struct {
	Name       string       `json:"name"`
	Path       string       `json:"path"` // root-relative, slash-separated
	Status     ChangeStatus `json:"status"`
	Selectable bool         `json:"selectable"`
}

// Truncated on any entry or byte cap; never an error.
type ChangeList struct {
	Entries   []Change `json:"entries"`
	Truncated bool     `json:"truncated,omitempty"`
}
