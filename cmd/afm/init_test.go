package main

import (
	"bufio"
	"bytes"
	"errors"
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

func TestWriteValidFlow_ValidFlowIsWritten(t *testing.T) {
	root := chdirTemp(t)
	outPath := filepath.Join(root, "flows", "flow.yaml")
	f := &flow.Flow{
		Name:        "test-flow",
		Description: "desc",
		Stages: []flow.Stage{
			{ID: "implementation", Name: "Implementation", Description: "do it",
				Agents: []flow.AgentType{flow.AgentPlanning, flow.AgentImplementation}},
		},
	}
	_, _, err := captureStdoutValue(t, func() (*flow.Flow, string, error) {
		return writeValidFlow(bufio.NewScanner(strings.NewReader("")), f, outPath)
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, statErr := os.Stat(outPath); statErr != nil {
		t.Errorf("file not written: %v", statErr)
	}
}

func TestValidateDraft_ReportsInvalidFlow(t *testing.T) {
	data, err := renderFlow(invalidDependsOnFlow())
	if err != nil {
		t.Fatal(err)
	}
	err = validateDraft(data)
	if err == nil || !strings.Contains(err.Error(), "unknown stage") {
		t.Errorf("error = %v, want one about an unknown stage", err)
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
		_, _, err := captureStdoutValue(t, func() (f *flow.Flow, path string, err error) {
			defer func() { // the prompts end the wizard by panic; createFlow turns it into an error
				if recover() == errInputEnded {
					err = errInputEnded
				}
			}()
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

// An invalid flow stays off the disk until the user chooses to edit or exit: input that ends at the menu must
// neither replace a flow that already exists nor leave a broken new one.
func TestWriteValidFlow_EndOfInputAtMenuWritesNothing(t *testing.T) {
	root := chdirTemp(t)
	existing := filepath.Join(root, "test-flow.yaml")
	const original = "name: test-flow\n"
	if err := os.WriteFile(existing, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(root, "fresh.yaml")

	for _, outPath := range []string{existing, fresh} {
		_, _, err := captureStdoutValue(t, func() (f *flow.Flow, path string, err error) {
			defer func() {
				if recover() == errInputEnded {
					err = errInputEnded
				}
			}()
			return writeValidFlow(bufio.NewScanner(strings.NewReader("")), invalidDependsOnFlow(), outPath)
		})
		if !errors.Is(err, errInputEnded) {
			t.Fatalf("%s: error = %v, want %v", outPath, err, errInputEnded)
		}
	}
	if data, _ := os.ReadFile(existing); string(data) != original {
		t.Errorf("existing flow was changed:\n%s", data)
	}
	if _, err := os.Stat(fresh); err == nil {
		t.Error("an invalid new flow was left on disk")
	}
}

func TestInitCmd_GitignoreGoesToTheAfmRoot(t *testing.T) {
	cwd := chdirTemp(t)
	root := t.TempDir()
	prev := rootDir
	rootDir = root
	t.Cleanup(func() { rootDir = prev })

	setStdin(t, "my-feature\ndoes a thing\n\n\n\n\nship it\n\n\nn\n")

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

func TestInitCmd_EndOfInputWritesNothing(t *testing.T) {
	for name, wizard := range map[string]string{
		"no input":         "",
		"inside the stage": "my-feature\ndoes a thing\n\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			chdirTemp(t)
			root := t.TempDir()
			prev := rootDir
			rootDir = root
			t.Cleanup(func() { rootDir = prev })
			setStdin(t, wizard)

			captureStdout(t, func() {
				if err := newInitCmd().RunE(newInitCmd(), nil); !errors.Is(err, errInputEnded) {
					t.Fatalf("init error = %v, want %v", err, errInputEnded)
				}
			})

			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("init wrote %d entries into the afm root, want none", len(entries))
			}
		})
	}
}

func TestRunInitWizard_EmptyFlowNameIsAskedAgain(t *testing.T) {
	lines := []string{"", "   ", "my-feature", "", "", "", "", "", "", "", "", "n"}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer

	f := runInitWizard(scanner, &out)

	if f.Name != "my-feature" {
		t.Errorf("name = %q, want my-feature", f.Name)
	}
	if got := strings.Count(out.String(), "Flow name cannot be empty"); got != 2 {
		t.Errorf("empty name was refused %d times, want 2:\n%s", got, out.String())
	}
}

// setStdin makes the next reads of os.Stdin return content, then end of input.
func setStdin(t *testing.T, content string) {
	t.Helper()
	stdin, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close() })
	if _, err := stdin.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	origStdin := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() { os.Stdin = origStdin })
}

// captureStdoutValue silences the prompts of fn and returns its results.
func captureStdoutValue[A, B, C any](t *testing.T, fn func() (A, B, C)) (a A, b B, c C) {
	t.Helper()
	captureStdout(t, func() { a, b, c = fn() })
	return a, b, c
}
