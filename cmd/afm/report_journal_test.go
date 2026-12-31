package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Two stages (one runtime-added), two attempts, priced, unpriced and unmetered usage, helpers and run agents.
const journalReportRun = "core-report-20261210-095721-43bd"

// The documents predate reading run meta from the engine: a change here changes what `afm report` says.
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
