//go:build unix

package mcp_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/mcp"
)

// scanWithin runs the scan and fails the test instead of hanging when the scan blocks.
func scanWithin(t *testing.T, dir string) []mcp.QuestionFile {
	t.Helper()
	type result struct {
		qs  []mcp.QuestionFile
		err error
	}
	done := make(chan result, 1)
	go func() {
		qs, err := mcp.FindUnansweredQuestions(dir)
		done <- result{qs, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.qs
	case <-time.After(5 * time.Second):
		t.Fatal("the scan blocked")
		return nil
	}
}

func TestFindUnansweredQuestions_SkipsAFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "planning.q1.question.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("no FIFO support: %v", err)
	}
	// A writer opened last releases a reader the scan may have left blocked.
	t.Cleanup(func() {
		if f, err := os.OpenFile(fifo, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	if qs := scanWithin(t, dir); len(qs) != 0 {
		t.Fatalf("a FIFO was listed as a question: %+v", qs)
	}
}

func TestFindUnansweredQuestions_SkipsASymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere.json")
	if err := os.WriteFile(target, []byte(`{"id":"q1","question":"through a link?"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "planning.q1.question.json")); err != nil {
		t.Fatal(err)
	}
	if qs := scanWithin(t, dir); len(qs) != 0 {
		t.Fatalf("a symlink was read as a question: %+v", qs)
	}
}

func TestFindUnansweredQuestions_LeavesAHardLinkedQuestionUnread(t *testing.T) {
	dir := t.TempDir()
	// Unescaped quotes: a question the scan would repair, that is rewrite.
	raw := []byte(`{"id":"q1","question":"keep "this" quoted","options":["a","b"]}`)
	shared := filepath.Join(dir, "shared.txt")
	if err := os.WriteFile(shared, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(shared, filepath.Join(dir, "planning.q1.question.json")); err != nil {
		t.Skipf("no hard links: %v", err)
	}
	if qs := scanWithin(t, dir); len(qs) != 0 {
		t.Fatalf("a hard-linked question was read: %+v", qs)
	}
	if got, err := os.ReadFile(shared); err != nil || string(got) != string(raw) {
		t.Fatalf("the other link changed: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "planning.q1.question.json.raw")); !os.IsNotExist(err) {
		t.Fatalf("a repair of the hard-linked question started: %v", err)
	}
}

func TestFindUnansweredQuestions_ReadsAtMostTheQuestionLimit(t *testing.T) {
	dir := t.TempDir()
	huge := strings.Repeat("x", 4*mcp.MaxQuestionBytes)
	if err := os.WriteFile(filepath.Join(dir, "planning.q1.question.json"), []byte(huge), 0o644); err != nil {
		t.Fatal(err)
	}
	qs := scanWithin(t, dir)
	if len(qs) != 1 || !qs[0].Malformed {
		t.Fatalf("an oversized question must stay an open malformed question: %+v", qs)
	}
	if n := len(qs[0].Question); n > mcp.MaxQuestionBytes+1 {
		t.Fatalf("the scan read %d bytes of the question, want at most %d", n, mcp.MaxQuestionBytes+1)
	}
}
