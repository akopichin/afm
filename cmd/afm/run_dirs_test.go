package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/akopichin/afm/contracts/state"
)

func TestLatestRunDirOrdersByStartTimeOfTheRunID(t *testing.T) {
	base := t.TempDir()
	mkRun := func(name string, journal bool) {
		t.Helper()
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if journal {
			writeEventsLog(t, dir, []state.Transition{{Seq: 1, StageID: "s", From: state.StatusPending, To: state.StatusRunning, Event: "start"}})
		}
	}
	mkRun("zeta-20260101-090000-ab12", true)
	mkRun("alpha-20261207-100000-cd34", true)
	mkRun("tmp", false)                       // not a run ID
	mkRun("alpha-backup", true)               // not a run ID
	mkRun("beta-20270101-000000-ef56", false) // a run that has no journal yet

	got, err := latestRunDir(base)
	if err != nil {
		t.Fatalf("latestRunDir: %v", err)
	}
	if want := filepath.Join(base, "alpha-20261207-100000-cd34"); got != want {
		t.Errorf("latestRunDir = %s, want %s", got, want)
	}
}

func TestLatestRunDirWithoutRunsFails(t *testing.T) {
	base := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := latestRunDir(base); err == nil {
		t.Fatal("a directory that is not a run must not count as one")
	}
}
