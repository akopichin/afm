package runfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadReturnsAFileUpToTheLimitAndRefusesALargerOne(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "s1"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{"fits.md": 8, "over.md": 9} {
		if err := os.WriteFile(filepath.Join(dir, "s1", name), []byte(strings.Repeat("x", size)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if raw, err := Read(root, "s1/fits.md", 8); err != nil || len(raw) != 8 {
		t.Fatalf("a file at the limit: %q, %v", raw, err)
	}
	if _, err := Read(root, "s1/over.md", 8); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a file over the limit: %v, want ErrTooLarge", err)
	}
	if _, err := Read(root, "s1", 8); err == nil {
		t.Fatal("a directory was read as a file")
	}
}
