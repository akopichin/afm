package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/flow"
)

func TestEnsureGitignoreEntry(t *testing.T) {
	dir := t.TempDir()
	if err := ensureGitignoreEntry(dir, ".afm/secrets.env"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(data), ".afm/secrets.env") {
		t.Errorf("entry not written: %s", data)
	}
	// idempotent
	if err := ensureGitignoreEntry(dir, ".afm/secrets.env"); err != nil {
		t.Fatal(err)
	}
	data2, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if got := strings.Count(string(data2), ".afm/secrets.env"); got != 1 {
		t.Errorf("expected 1 entry, got %d: %s", got, data2)
	}
}

func TestRunInitWizard_SingleChangeArchetype(t *testing.T) {
	lines := []string{
		"my-feature",   // flow name
		"does a thing", // flow description
		"",             // archetype -> default (single change)
		"",             // stage id -> default "implementation"
		"",             // stage name -> default
		"",             // mode -> default standard
		"ship it",      // description
		"",             // plan mode -> default agent
		"",             // phases -> default implementation
		"n",            // advanced -> no
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer
	f := runInitWizard(scanner, &out)

	if f.Name != "my-feature" || f.Description != "does a thing" {
		t.Errorf("got name=%q description=%q", f.Name, f.Description)
	}
	if len(f.Stages) != 1 || f.Stages[0].ID != "implementation" {
		t.Fatalf("got stages: %+v", f.Stages)
	}
	parseGeneratedFlow(t, f)
}

func TestGenerateAndValidateFlow_ValidFlowWritesAndValidates(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "flow.yaml")
	f := &flow.Flow{
		Name:        "test-flow",
		Description: "desc",
		Stages: []flow.Stage{
			{ID: "implementation", Name: "Implementation", Description: "do it",
				Agents: []flow.AgentType{flow.AgentPlanning, flow.AgentImplementation}},
		},
	}
	if _, err := generateAndValidateFlow(f, outPath); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, statErr := os.Stat(outPath); statErr != nil {
		t.Errorf("file not written: %v", statErr)
	}
}

func TestGenerateAndValidateFlow_InvalidDependsOnReturnsErrorButStillWritesFile(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "flow.yaml")
	f := &flow.Flow{
		Name: "test-flow",
		Stages: []flow.Stage{
			{ID: "a", Description: "d", Agents: []flow.AgentType{flow.AgentPlanning, flow.AgentImplementation},
				DependsOn: []string{"nonexistent"}},
		},
	}
	_, err := generateAndValidateFlow(f, outPath)
	if err == nil {
		t.Fatal("expected error for bad depends_on")
	}
	if !strings.Contains(err.Error(), "unknown stage") {
		t.Errorf("error = %v", err)
	}
	if _, statErr := os.Stat(outPath); statErr != nil {
		t.Errorf("file should still be written even when invalid, for manual repair: %v", statErr)
	}
}

// editOnRead is a stdin that is "1\n" (the manual-edit choice) and then, when the scanner asks for the next
// line, runs edit and answers Enter: the way a user fixes the file while the prompt waits.
type editOnRead struct {
	choice io.Reader
	edit   func()
	done   bool
}

func (r *editOnRead) Read(p []byte) (int, error) {
	if n, err := r.choice.Read(p); n > 0 || err == nil {
		return n, nil
	}
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	r.edit()
	return copy(p, "\n"), nil
}

func invalidDependsOnFlow() *flow.Flow {
	return &flow.Flow{Name: "test-flow", Stages: []flow.Stage{
		{ID: "a", Description: "d", Agents: []flow.AgentType{flow.AgentPlanning, flow.AgentImplementation},
			DependsOn: []string{"nonexistent"}},
	}}
}

func TestWriteValidFlow_ManualEditIsNotOverwritten(t *testing.T) {
	root := chdirTemp(t)
	outPath := filepath.Join(root, "test-flow.yaml")
	fixed := flowSchemaLine + "name: test-flow\nstages:\n  - id: a\n    description: fixed by hand\n    agents: [planning, implementation]\n"
	in := &editOnRead{choice: strings.NewReader("1\n"), edit: func() {
		if err := os.WriteFile(outPath, []byte(fixed), 0o644); err != nil {
			t.Error(err)
		}
	}}

	f, _, err := captureStdoutValue(t, func() (*flow.Flow, string, error) {
		return writeValidFlow(bufio.NewScanner(in), invalidDependsOnFlow(), outPath)
	})
	if err != nil {
		t.Fatalf("writeValidFlow: %v", err)
	}
	data, _ := os.ReadFile(outPath)
	if string(data) != fixed {
		t.Errorf("the user's edit was overwritten:\n%s", data)
	}
	if f.Stages[0].Description != "fixed by hand" {
		t.Errorf("flow is not the edited file: %+v", f.Stages[0])
	}
}

func TestWriteValidFlow_EndOfInputIsAnError(t *testing.T) {
	root := chdirTemp(t)
	done := make(chan error, 1)
	go func() {
		_, _, err := captureStdoutValue(t, func() (*flow.Flow, string, error) {
			return writeValidFlow(bufio.NewScanner(strings.NewReader("")), invalidDependsOnFlow(), filepath.Join(root, "f.yaml"))
		})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("writeValidFlow must fail when stdin ends")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("writeValidFlow spins at the end of stdin")
	}
}

func TestInitCmd_GitignoreGoesToTheAfmRoot(t *testing.T) {
	cwd := chdirTemp(t)
	root := t.TempDir()
	prev := rootDir
	rootDir = root
	t.Cleanup(func() { rootDir = prev })

	wizard := "my-feature\ndoes a thing\n\n\n\n\nship it\n\n\nn\n"
	stdin, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.WriteString(wizard); err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	origStdin := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() { os.Stdin = origStdin })

	captureStdout(t, func() {
		if err := newInitCmd().RunE(newInitCmd(), nil); err != nil {
			t.Fatalf("init: %v", err)
		}
	})

	if _, err := os.Stat(filepath.Join(root, ".gitignore")); err != nil {
		t.Errorf("no .gitignore in the afm root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cwd, ".gitignore")); err == nil {
		t.Error(".gitignore was written to the working directory")
	}
}

// captureStdoutValue silences the prompts of fn and returns its results.
func captureStdoutValue[A, B, C any](t *testing.T, fn func() (A, B, C)) (a A, b B, c C) {
	t.Helper()
	captureStdout(t, func() { a, b, c = fn() })
	return a, b, c
}
