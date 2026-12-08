package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountingDisplay_ReportsAConfigThatFailsToLoad(t *testing.T) {
	isolateHome(t)
	root := chdirTemp(t)
	if err := os.MkdirAll(filepath.Join(root, ".afm"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".afm", "config.yaml"), []byte("accounting: [broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := rootDir
	rootDir = "."
	t.Cleanup(func() { rootDir = prev })

	var enabled, showMoney bool
	_, stderr := captureOutput(t, func() { enabled, showMoney = accountingDisplay() })

	if !strings.Contains(stderr, "config not loaded") {
		t.Errorf("the load error was dropped, stderr = %q", stderr)
	}
	if !enabled || showMoney {
		t.Errorf("enabled = %v, showMoney = %v, want the defaults (on, no money)", enabled, showMoney)
	}
}
