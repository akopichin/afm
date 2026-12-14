package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A write that fails after it has started must leave the previous flow as it was and no temporary file.
func TestReplaceFile_FailedWriteKeepsExistingFlow(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "team.yaml")
	if err := os.WriteFile(out, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	diskFull := errors.New("disk full")

	err := replaceFile(out, func(w io.Writer) error {
		if _, err := w.Write([]byte("par")); err != nil {
			return err
		}
		return diskFull
	})

	if !errors.Is(err, diskFull) {
		t.Fatalf("error = %v, want %v", err, diskFull)
	}
	if data, _ := os.ReadFile(out); string(data) != "old" {
		t.Errorf("flow = %q, want the old content", data)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("directory holds %v, want only team.yaml", entries)
	}
}

// A failed first save leaves no flow file at all.
func TestReplaceFile_FailedWriteOfNewFlowCreatesNothing(t *testing.T) {
	dir := t.TempDir()

	err := replaceFile(filepath.Join(dir, "team.yaml"), func(io.Writer) error { return errors.New("boom") })

	if err == nil {
		t.Fatal("expected an error")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("directory holds %v, want it empty", entries)
	}
}

// Only directories this call made are reported, so a rollback cannot remove one that already existed or
// appeared meanwhile.
func TestMakeDirs_ReportsOnlyDirectoriesItCreated(t *testing.T) {
	afmDir := filepath.Join(t.TempDir(), ".afm")
	flows := filepath.Join(afmDir, "flows")
	if err := os.Mkdir(afmDir, 0o755); err != nil {
		t.Fatal(err)
	}

	created, err := makeDirs(flows)
	if err != nil || len(created) != 1 || created[0] != flows {
		t.Fatalf("makeDirs = %v, %v; want only %s", created, err, flows)
	}
	created, err = makeDirs(flows)
	if err != nil || len(created) != 0 {
		t.Fatalf("second makeDirs = %v, %v; want nothing created", created, err)
	}
}

// A failed save keeps a flows directory that was already there.
func TestSaveDraft_FailureKeepsExistingFlowsDir(t *testing.T) {
	flows := filepath.Join(t.TempDir(), ".afm", "flows")
	if err := os.MkdirAll(flows, 0o755); err != nil {
		t.Fatal(err)
	}
	draft := filepath.Join(t.TempDir(), "draft.yaml")
	if err := os.WriteFile(draft, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := saveDraft(draft, filepath.Join(flows, strings.Repeat("a", 255)+".yaml")); err == nil {
		t.Fatal("save with a 260-byte file name succeeded")
	}

	if _, err := os.Stat(flows); err != nil {
		t.Errorf("flows directory is gone: %v", err)
	}
}
