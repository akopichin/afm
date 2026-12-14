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
	ownTempDir(t)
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

// ownTempDir points the temp directory at this test's own one, so drafts of other tests never show up.
func ownTempDir(t *testing.T) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
}

// draftPaths lists the draft files writeValidFlow keeps while the user repairs a flow.
func draftPaths(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(os.TempDir(), "afm-flow-draft-*", "flow.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestWriteValidFlow_ManualEditOfTheDraftIsSaved(t *testing.T) {
	ownTempDir(t)
	root := chdirTemp(t)
	outPath := filepath.Join(root, "test-flow.yaml")
	fixed := flowSchemaLine + "name: test-flow\nstages:\n  - id: a\n    description: fixed by hand\n    agents: [planning, implementation]\n"
	in := &editOnRead{choice: strings.NewReader("1\n"), edit: func() {
		drafts := draftPaths(t)
		if len(drafts) != 1 {
			t.Fatalf("drafts while the user edits = %v, want one", drafts)
		}
		if err := os.WriteFile(drafts[0], []byte(fixed), 0o644); err != nil {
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
		t.Errorf("the saved flow is not the user's edit:\n%s", data)
	}
	if drafts := draftPaths(t); len(drafts) != 0 {
		t.Errorf("draft files left behind: %v", drafts)
	}
	if f.Stages[0].Description != "fixed by hand" {
		t.Errorf("flow is not the edited file: %+v", f.Stages[0])
	}
}

func TestWriteValidFlow_EndOfInputIsAnError(t *testing.T) {
	ownTempDir(t)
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

// An invalid flow stays in the draft until the user chooses to exit: input that ends at the menu, or after
// choosing to edit, must neither replace a flow that already exists nor leave a broken new one.
func TestWriteValidFlow_EndOfInputWritesNothing(t *testing.T) {
	ownTempDir(t)
	root := chdirTemp(t)
	existing := filepath.Join(root, "test-flow.yaml")
	const original = "name: test-flow\n"
	if err := os.WriteFile(existing, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(root, "fresh.yaml")

	for name, typed := range map[string]string{"at the menu": "", "after choosing to edit": "1\n"} {
		for _, outPath := range []string{existing, fresh} {
			_, _, err := captureStdoutValue(t, func() (f *flow.Flow, path string, err error) {
				defer func() {
					if recover() == errInputEnded {
						err = errInputEnded
					}
				}()
				return writeValidFlow(bufio.NewScanner(strings.NewReader(typed)), invalidDependsOnFlow(), outPath)
			})
			if err == nil {
				t.Fatalf("%s, %s: writeValidFlow succeeded at the end of input", name, outPath)
			}
		}
		if data, _ := os.ReadFile(existing); string(data) != original {
			t.Errorf("%s: existing flow was changed:\n%s", name, data)
		}
		if _, err := os.Stat(fresh); err == nil {
			t.Errorf("%s: an invalid new flow was left on disk", name)
		}
	}
}

// A flow that cannot be saved is not lost: the menu offers to start over under another name.
func TestWriteValidFlow_SaveFailureOffersAnotherName(t *testing.T) {
	ownTempDir(t)
	cwd := chdirTemp(t)
	root := t.TempDir()
	prev := rootDir
	rootDir = root
	t.Cleanup(func() { rootDir = prev })
	blocker := filepath.Join(cwd, "blocker")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	validFlow := &flow.Flow{Name: "blocked", Stages: []flow.Stage{
		{ID: "a", Description: "d", Agents: []flow.AgentType{flow.AgentPlanning, flow.AgentImplementation}},
	}}
	restart := "2\nmy-feature\ndoes a thing\n\n\n\n\nship it\n\n\nn\n"

	f, outPath, err := captureStdoutValue(t, func() (*flow.Flow, string, error) {
		return writeValidFlow(bufio.NewScanner(strings.NewReader(restart)), validFlow, filepath.Join(blocker, "blocked.yaml"))
	})
	if err != nil {
		t.Fatalf("writeValidFlow: %v", err)
	}
	if want := filepath.Join(flowsDir(), "my-feature.yaml"); outPath != want || f.Name != "my-feature" {
		t.Errorf("saved %q as %q, want my-feature as %q", f.Name, outPath, want)
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Errorf("flow not saved: %v", err)
	}
}

// A save that fails leaves no directory behind, and input ending at the menu that follows still writes nothing.
func TestWriteValidFlow_FailedSaveThenEndOfInputWritesNothing(t *testing.T) {
	ownTempDir(t)
	chdirTemp(t)
	root := t.TempDir()
	prev := rootDir
	rootDir = root
	t.Cleanup(func() { rootDir = prev })
	// Most file systems refuse a 260-byte file name, so the save fails after the flows directory could be made.
	name := strings.Repeat("a", 255)
	validFlow := &flow.Flow{Name: name, Stages: []flow.Stage{
		{ID: "a", Description: "d", Agents: []flow.AgentType{flow.AgentPlanning, flow.AgentImplementation}},
	}}

	var err error
	captureStdoutValue(t, func() (int, int, int) {
		defer func() {
			if recover() == errInputEnded {
				err = errInputEnded
			}
		}()
		_, _, err = writeValidFlow(bufio.NewScanner(strings.NewReader("")), validFlow, filepath.Join(flowsDir(), name+".yaml"))
		return 0, 0, 0
	})

	if !errors.Is(err, errInputEnded) {
		t.Fatalf("error = %v, want %v", err, errInputEnded)
	}
	if _, statErr := os.Stat(filepath.Join(root, ".afm")); statErr == nil {
		t.Error("a failed save left the .afm directory behind")
	}
	if leftovers := draftPaths(t); len(leftovers) != 0 {
		t.Errorf("drafts left behind: %v", leftovers)
	}
}

func TestInitCmd_GitignoreGoesToTheAfmRoot(t *testing.T) {
	ownTempDir(t)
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
			ownTempDir(t)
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
