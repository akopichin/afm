//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeDraftFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "draft.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Saving over a flow must not widen who can read it.
func TestSaveDraft_KeepsModeOfExistingFlow(t *testing.T) {
	out := filepath.Join(t.TempDir(), "flows", "team.yaml")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := saveDraft(writeDraftFile(t, "new"), out); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
}

// A flow that is a symlink to a shared file updates that file and stays a symlink.
func TestSaveDraft_WritesThroughSymlink(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "shared.yaml")
	if err := os.WriteFile(shared, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "flows", "team.yaml")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, out); err != nil {
		t.Fatal(err)
	}

	if err := saveDraft(writeDraftFile(t, "new"), out); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Lstat(out); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("flow is no longer a symlink: %v, %v", info, err)
	}
	if data, _ := os.ReadFile(shared); string(data) != "new" {
		t.Errorf("shared file = %q, want %q", data, "new")
	}
}

// A failed save removes only the directories it made: an existing symlink to a missing directory stays.
func TestSaveDraft_FailureKeepsExistingDanglingSymlink(t *testing.T) {
	afmDir := filepath.Join(t.TempDir(), ".afm")
	if err := os.MkdirAll(afmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	flows := filepath.Join(afmDir, "flows")
	if err := os.Symlink(filepath.Join(afmDir, "missing"), flows); err != nil {
		t.Fatal(err)
	}

	if err := saveDraft(writeDraftFile(t, "new"), filepath.Join(flows, "team.yaml")); err == nil {
		t.Fatal("save through a dangling symlink succeeded")
	}

	if _, err := os.Lstat(flows); err != nil {
		t.Errorf("the existing symlink was removed: %v", err)
	}
}
