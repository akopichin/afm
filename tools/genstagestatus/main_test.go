package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Catches a forgotten `make generate` without `make lint-ci`.
func TestGenerate_StageStatusTsInSync(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	want := Generate()
	got, err := os.ReadFile(filepath.Join(repoRoot, OutPath))
	if err != nil {
		t.Fatalf("read %s: %v", OutPath, err)
	}
	if string(got) != string(want) {
		t.Fatalf("%s is stale — run `make generate` and commit the result.\n--- committed ---\n%s\n--- regenerated ---\n%s", OutPath, got, want)
	}
}
