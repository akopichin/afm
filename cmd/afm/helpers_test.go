package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // test fixture directory
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil { //nolint:gosec // test fixture file
		t.Fatal(err)
	}
}

// goJoined runs fn on a goroutine with its own context, which cleanup cancels and then joins, so the goroutine
// ends on every path, including an early failure of the test.
func goJoined(parent context.Context, t *testing.T, fn func(ctx context.Context)) (context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(loopTestTimeout):
			t.Error("a test goroutine did not end after its cancellation")
		}
	})
	return ctx, cancel
}

// runReportCmd runs `afm report` in-process against root and returns its streams and error.
func runReportCmd(t *testing.T, root string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	prevRoot, prevNow := rootDir, reportNow
	rootDir, reportNow = root, fixedReportNow
	t.Cleanup(func() { rootDir, reportNow = prevRoot, prevNow })
	stdout, stderr = captureStreams(t, func() {
		cmd := newReportCmd()
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs(args)
		err = cmd.Execute()
	})
	return stdout, stderr, err
}

// fixedReportNow is the as_of of every report test, so documents do not depend on the clock.
func fixedReportNow() time.Time { return time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC) }

// captureStreams redirects os.Stdout and os.Stderr to files, so a document larger than a pipe buffer cannot
// block the command while nobody reads.
func captureStreams(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	outFile, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	errFile, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outFile, errFile
	func() {
		defer func() { os.Stdout, os.Stderr = origOut, origErr }()
		fn()
	}()
	for _, f := range []*os.File{outFile, errFile} {
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	return read("stdout"), read("stderr")
}
