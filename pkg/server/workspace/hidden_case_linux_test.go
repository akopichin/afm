//go:build linux

package workspace

import (
	"context"
	"path/filepath"
	"testing"
)

func TestListAndSearch_HideServiceDirectoriesInAnyCase(t *testing.T) {
	dir := t.TempDir()
	for _, hidden := range []string{".GIT", ".Afm"} {
		mustMkdirAll(t, filepath.Join(dir, hidden))
		mustWriteFile(t, filepath.Join(dir, hidden, "secretconfig"), "x")
	}
	mustWriteFile(t, filepath.Join(dir, "visibleconfig"), "x")
	fs := newSearchFS(t, dir)

	page, err := fs.List(context.Background(), "project", ".", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range page.Entries {
		if e.Name != "visibleconfig" {
			t.Errorf("listed %q", e.Name)
		}
	}
	res, err := fs.Search(context.Background(), "project", "config")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 1 || res.Entries[0].Path != "visibleconfig" {
		t.Fatalf("search found %+v, want only visibleconfig", res.Entries)
	}
}
