package main

import (
	"os"
	"path/filepath"
	"testing"
)

// journalReportRun is a run of the engine kept as files: two stages, one added at runtime, a stage with two
// attempts, priced, unpriced and unmetered usage, stage helpers and run agents of both mesh identities.
const journalReportRun = "core-report-20261210-095721-43bd"

// The report of a stopped run is a function of its files alone: these documents were taken before the run
// analytics meta came from the engine, and a change in them is a change in what `afm report` says about a run.
func TestReportOfAJournalFixtureIsStable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AFM_DIR", "")
	t.Setenv("AFM_ACCOUNTING", "1")
	t.Setenv("AFM_ACCOUNTING_SHOW_MONEY", "1")
	root := t.TempDir()
	runDir := filepath.Join(root, ".afm", "runs", journalReportRun)
	copyDir(t, filepath.Join("testdata", "report-journal", journalReportRun), runDir)

	for _, format := range []string{"json", "markdown"} {
		stdout, stderr, err := runReportCmd(t, root, "--format", format, journalReportRun)
		if err != nil {
			t.Fatalf("report --format %s: %v\n%s", format, err, stderr)
		}
		name := map[string]string{"json": "journal.json.golden", "markdown": "journal.md.golden"}[format]
		goldenCompare(t, name, stdout)
	}
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	entries, err := os.ReadDir(from)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(from, e.Name())) //nolint:gosec // reads the test fixture
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(to, e.Name()), string(data))
	}
}
