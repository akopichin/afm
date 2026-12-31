package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveRootDir(t *testing.T) {
	tests := []struct {
		name    string
		dirFlag string
		envDir  string
		want    string
	}{
		{"флаг важнее env", "/tmp/flag", "/tmp/env", "/tmp/flag"},
		{"только env", "", "/tmp/env", "/tmp/env"},
		{"пустой env при заданном флаге", "/tmp/flag", "", "/tmp/flag"},
		{"ничего не задано — текущая директория", "", "", "."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveRootDir(tt.dirFlag, tt.envDir); got != tt.want {
				t.Errorf("resolveRootDir(%q, %q) = %q, want %q", tt.dirFlag, tt.envDir, got, tt.want)
			}
		})
	}
}

func TestFmDir(t *testing.T) {
	prev := rootDir
	t.Cleanup(func() { rootDir = prev })

	cases := map[string]string{
		"":          ".afm",
		".":         ".afm",
		"/tmp/x":    "/tmp/x/.afm",
		"~/myflows": "~/myflows/.afm",
	}
	for root, want := range cases {
		rootDir = root
		if got := fmDir(); got != want {
			t.Errorf("fmDir() with rootDir=%q = %q, want %q", root, got, want)
		}
	}
}

func TestRunsDir(t *testing.T) {
	prev := rootDir
	t.Cleanup(func() { rootDir = prev })

	rootDir = "/tmp/x"
	want := "/tmp/x/.afm/runs"
	if got := runsDir(); got != want {
		t.Errorf("runsDir() with rootDir=%q = %q, want %q", rootDir, got, want)
	}
}

func TestFlowsDir(t *testing.T) {
	prev := rootDir
	t.Cleanup(func() { rootDir = prev })

	rootDir = "/tmp/x"
	want := "/tmp/x/.afm/flows"
	if got := flowsDir(); got != want {
		t.Errorf("flowsDir() with rootDir=%q = %q, want %q", rootDir, got, want)
	}
}

// cobra регистрирует --version только при cmd.Version != "".
func TestRootVersionOutput(t *testing.T) {
	root := newRootCmd()
	out := &bytes.Buffer{}
	root.SetOut(out)
	root.SetErr(out)
	root.SetArgs([]string{"--version"})

	if err := root.Execute(); err != nil {
		t.Fatalf("--version execute: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, version) {
		t.Errorf("--version output=%q, want it to contain %q", got, version)
	}
}

func TestResolveDebug(t *testing.T) {
	cases := []struct {
		flag bool
		env  string
		want bool
	}{
		{true, "", true},
		{true, "0", true}, // флаг важнее env
		{false, "1", true},
		{false, "true", true},
		{false, "ON", true},
		{false, "", false},
		{false, "nope", false},
	}
	for _, c := range cases {
		if got := resolveDebug(c.flag, c.env); got != c.want {
			t.Errorf("resolveDebug(%v,%q)=%v want %v", c.flag, c.env, got, c.want)
		}
	}
}

// Agents' CWD may be a worktree, so paths derived from afm-root must be absolute.
func TestAbsRootDir_IsAbsolute(t *testing.T) {
	prev := rootDir
	t.Cleanup(func() { rootDir = prev })
	rootDir = "."
	if got := absRootDir(); !filepath.IsAbs(got) {
		t.Errorf("absRootDir() with rootDir=%q = %q, want an absolute path", rootDir, got)
	}
}
