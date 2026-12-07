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

// A symlink in a file's or a directory's place is refused, even one that stays inside the root.
func TestReadRefusesASymlinkAnywhereInThePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "s1", "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plan.md", "real/plan.md"} {
		if err := os.WriteFile(filepath.Join(dir, "s1", name), []byte("plan"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("plan.md", filepath.Join(dir, "s1", "alias.md")); err != nil {
		t.Skipf("symlinks are unavailable here: %v", err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "s1", "linked")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, rel := range []string{"s1/plan.md", "s1/real/plan.md"} {
		if raw, err := Read(root, rel, 8); err != nil || string(raw) != "plan" {
			t.Errorf("%s: %q, %v", rel, raw, err)
		}
	}
	for _, rel := range []string{"s1/alias.md", "s1/linked/plan.md"} {
		if raw, err := Read(root, rel, 8); err == nil {
			t.Errorf("%s was read through a symlink: %q", rel, raw)
		}
	}
}
