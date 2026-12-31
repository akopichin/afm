package docker_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
)

// a profile-only command gets a mount too
func TestPrepare_DockerMountsAndCredentialsReady(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"frontend-reviewer", "glm-build"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	f := &flow.Flow{
		Name:   "test",
		Stages: []flow.Stage{{ID: "build", Command: "glm-build"}},
	}

	before := docker.ScanCommands(f, "claude", nil)
	if len(before) != 1 || before[0].ContainerName != "glm-build" {
		t.Fatalf("ScanCommands baseline = %+v, want exactly the flow-stage command", before)
	}

	after := docker.ScanCommandsWithExtra(f, "claude", nil, []string{"frontend-reviewer"})
	names := make(map[string]bool, len(after))
	for _, m := range after {
		names[m.ContainerName] = true
	}
	if !names["glm-build"] {
		t.Error("flow-stage command missing from ScanCommandsWithExtra result")
	}
	if !names["frontend-reviewer"] {
		t.Error("assistant profile command missing from ScanCommandsWithExtra result — not pre-prepared for Docker")
	}
}

func TestScanCommandsWithExtra_DedupesAgainstStageCommands(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "shared-cmd")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	f := &flow.Flow{Name: "test", Stages: []flow.Stage{{ID: "s1", Command: "shared-cmd"}}}
	mounts := docker.ScanCommandsWithExtra(f, "claude", nil, []string{"shared-cmd"})
	if len(mounts) != 1 {
		t.Fatalf("expected exactly 1 mount (deduped), got %d: %+v", len(mounts), mounts)
	}
}
