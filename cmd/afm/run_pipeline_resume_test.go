package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/pkg/pipeline"
)

// Checking a run for a holder reads: it creates no lock file, and a holder is seen.
func TestEnsureRunUnlocked_IsARead(t *testing.T) {
	runDir := t.TempDir()

	if err := ensureRunUnlocked(runDir); err != nil {
		t.Fatalf("a run nobody holds: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(runDir, ".lock")); !os.IsNotExist(err) {
		t.Fatalf("the check created the lock file: %v", err)
	}

	holder, err := implstate.TryLockRun(runDir)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	err = ensureRunUnlocked(runDir)
	if err == nil || !strings.Contains(err.Error(), "run "+filepath.Base(runDir)+" is held by another afm process") {
		t.Fatalf("err = %v, want the held run named", err)
	}
}

// addOlderBinding records a second, older run of the same name whose snapshot is gone and, with the run directory
// kept or not, answers whether it was written.
func (pf *pipelineFixture) addOlderBinding(runID string, keepRunDir bool) {
	pf.t.Helper()
	b := pf.bindings()[0]
	b.RunID = runID
	b.SnapshotDir = filepath.Join(pf.root, "no-such-snapshot")
	b.CreatedAt, b.UpdatedAt = b.CreatedAt.Add(-time.Hour), b.UpdatedAt.Add(-time.Hour)
	if err := pipeline.WriteBinding(pipeline.BindingsDir(pf.root), b); err != nil {
		pf.t.Fatal(err)
	}
	if keepRunDir {
		if err := os.MkdirAll(filepath.Join(pf.root, ".afm", "runs", runID), 0o755); err != nil {
			pf.t.Fatal(err)
		}
	}
}

// The engine reopens the newest run of a name. An older run of the name whose snapshot is gone is not that run, so
// it does not stop the continuation of the newest one, whether its directory is still there or not.
func TestPipelineResume_OlderRunWithoutSnapshotDoesNotBlockTheNewest(t *testing.T) {
	for _, keepRunDir := range []bool{true, false} {
		t.Run(map[bool]string{true: "run kept", false: "run gone"}[keepRunDir], func(t *testing.T) {
			pf := newPipelineFixture(t)
			dir := pf.writePackage("tpkg", "pkgflow", nil)
			if code, _, stderr := pf.runAfm("--pipeline", dir); code != 0 {
				t.Fatalf("first start: code=%d %s", code, stderr)
			}
			newest := pf.runDirs()[0]
			pf.addOlderBinding("pkgflow-20200101-000000-aaaa", keepRunDir)
			pf.openGate()

			code, stdout, stderr := pf.runAfm("--pipeline", dir)
			if code != 0 || !strings.Contains(stdout, "continuing run "+newest) {
				t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
			}
		})
	}
}

// A binding of a run that is gone and has no snapshot is no reason to stop a start.
func TestPipelineResume_BindingOfAGoneRunIsIgnored(t *testing.T) {
	pf := newPipelineFixture(t)
	dir := pf.writePackage("tpkg", "pkgflow", nil)
	if code, _, stderr := pf.runAfm("--pipeline", dir); code != 0 {
		t.Fatalf("first start: code=%d %s", code, stderr)
	}
	b := pf.bindings()[0]
	if err := os.RemoveAll(filepath.Join(pf.root, ".afm", "runs", b.RunID)); err != nil {
		t.Fatal(err)
	}
	unlockTree(b.SnapshotDir)
	if err := os.RemoveAll(b.SnapshotDir); err != nil {
		t.Fatal(err)
	}

	if code, stdout, stderr := pf.runAfm("--pipeline", dir); code != 0 {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
}

// The engine reopens the newest run of a name. When that run's snapshot is gone, the start stops, even though an
// older run of the name has a readable snapshot: starting on the current package would run it over that progress.
func TestPipelineResume_LostSnapshotOfTheRunTheEngineReopensStopsTheStart(t *testing.T) {
	pf := newPipelineFixture(t)
	dir := pf.writePackage("tpkg", "pkgflow", nil)
	if code, _, stderr := pf.runAfm("--pipeline", dir); code != 0 {
		t.Fatalf("first start: code=%d %s", code, stderr)
	}
	older := pf.runDirs()[0]
	const newer = "pkgflow-20991231-000000-bbbb"
	runs := filepath.Join(pf.root, ".afm", "runs")
	if err := os.CopyFS(filepath.Join(runs, newer), os.DirFS(filepath.Join(runs, older))); err != nil {
		t.Fatal(err)
	}
	b := pf.bindings()[0]
	b.RunID = newer
	b.SnapshotDir = filepath.Join(pf.root, "no-such-snapshot")
	b.CreatedAt, b.UpdatedAt = b.CreatedAt.Add(time.Hour), b.UpdatedAt.Add(time.Hour)
	if err := pipeline.WriteBinding(pipeline.BindingsDir(pf.root), b); err != nil {
		t.Fatal(err)
	}
	pf.openGate()

	code, stdout, stderr := pf.runAfm("--pipeline", dir)
	if code == 0 || !strings.Contains(stderr, "run "+newer+" of pipeline") || !strings.Contains(stderr, "cannot be continued") {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
}

// An older unfinished run without a snapshot does not stop a start when the newest run of the name is finished and
// has no binding: the engine reopens nothing, so there is nothing to continue.
func TestPipelineResume_OlderRunWithoutSnapshotDoesNotBlockAfterAnUnboundFinishedRun(t *testing.T) {
	pf := newPipelineFixture(t)
	dir := pf.writePackage("tpkg", "pkgflow", nil)
	pf.openGate()
	if code, _, stderr := pf.runAfm("--pipeline", dir); code != 0 {
		t.Fatalf("first start: code=%d %s", code, stderr)
	}
	finished := pf.bindings()[0].RunID
	pf.addOlderBinding("pkgflow-20200101-000000-aaaa", true)
	if err := os.Remove(filepath.Join(pipeline.BindingsDir(pf.root), finished+".json")); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := pf.runAfm("--pipeline", dir)
	if code != 0 || strings.Contains(stdout, "continuing run") {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
}
