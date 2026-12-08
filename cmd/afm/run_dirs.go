package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// runIDPattern is the shape of the IDs the engine gives its runs: "<name>-YYYYMMDD-HHMMSS[-<hex>]". The name is
// any text, so the start time is the last such group.
var runIDPattern = regexp.MustCompile(`(?s)^.*-([0-9]{8}-[0-9]{6})(?:-[0-9a-f]+)?$`)

// runStartTime returns the "YYYYMMDD-HHMMSS" of a run ID, which sorts as text in time order, and false when
// id cannot name a run directory.
func runStartTime(id string) (string, bool) {
	parts := runIDPattern.FindStringSubmatch(id)
	if parts == nil || !filepath.IsLocal(id) || filepath.Base(id) != id {
		return "", false
	}
	return parts[1], true
}

// latestRunDir returns the run under base that started last, as the engine picks it for the offline commands:
// only run IDs count, and a directory that holds no journal yet is not a run.
func latestRunDir(base string) (string, error) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return "", fmt.Errorf("no runs found in %s", base)
	}
	var latest, latestStart string
	for _, e := range entries {
		started, ok := runStartTime(e.Name())
		if !ok || !e.IsDir() || !hasRunJournal(filepath.Join(base, e.Name())) {
			continue
		}
		if started > latestStart || (started == latestStart && strings.Compare(e.Name(), latest) > 0) {
			latest, latestStart = e.Name(), started
		}
	}
	if latest == "" {
		return "", errors.New("no runs found")
	}
	return filepath.Join(base, latest), nil
}

// hasRunJournal: a run directory holds events.jsonl, or state.json of a run written before the journal.
func hasRunJournal(dir string) bool {
	for _, name := range []string{"events.jsonl", "state.json"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}
