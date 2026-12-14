package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

const cmdInit = "init"

const flowSchemaLine = "# yaml-language-server: $schema=https://raw.githubusercontent.com/akopichin/afm/main/schema/flow.schema.json\n"

// renderFlow marshals f into the text of a flow file.
func renderFlow(f *flow.Flow) ([]byte, error) {
	body, err := yaml.Marshal(f)
	if err != nil {
		return nil, fmt.Errorf("render flow.yaml: %w", err)
	}
	return append([]byte(flowSchemaLine), body...), nil
}

// validateDraft checks flow text through a scratch file, so a flow that is not valid yet never reaches the
// flows directory (and never replaces a flow already there).
func validateDraft(data []byte) error {
	scratch, err := os.CreateTemp("", "afm-flow-draft-*.yaml")
	if err != nil {
		return fmt.Errorf("create draft: %w", err)
	}
	defer func() { _ = os.Remove(scratch.Name()) }()
	_, writeErr := scratch.Write(data)
	if err := errors.Join(writeErr, scratch.Close()); err != nil {
		return fmt.Errorf("write draft: %w", err)
	}
	if _, err := flow.ParseFile(scratch.Name()); err != nil {
		return fmt.Errorf("invalid flow.yaml: %w", err)
	}
	return nil
}

func saveFlow(outPath string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		return fmt.Errorf("create flows dir: %w", err)
	}
	if err := os.WriteFile(outPath, data, 0644); err != nil {
		return fmt.Errorf("write flow file: %w", err)
	}
	return nil
}

func newInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   cmdInit,
		Short: "Create a flow.yaml interactively",
		RunE: func(cmd *cobra.Command, args []string) error {
			scanner := bufio.NewScanner(os.Stdin)
			f, outPath, err := createFlow(scanner)
			if err != nil {
				return err
			}

			if err := ensureGitignoreEntry(rootDir, ".afm/secrets.env"); err != nil {
				fmt.Fprintf(os.Stderr, "warning: could not update .gitignore: %v\n", err)
			}

			fmt.Printf("\n✓ Created: %s\n✓ Validated: %d stage(s), valid\n", outPath, len(f.Stages))
			fmt.Printf("\nRun it with:\n  afm run %s\n", outPath)
			return nil
		},
	}
}

// createFlow runs the wizard and writes the flow it built. Nothing is written when input ends mid-wizard.
func createFlow(scanner *bufio.Scanner) (f *flow.Flow, outPath string, err error) {
	defer func() {
		if r := recover(); r != nil {
			if r != errInputEnded {
				panic(r)
			}
			err = errInputEnded
		}
	}()
	f = runInitWizard(scanner, os.Stdout)
	return writeValidFlow(scanner, f, filepath.Join(flowsDir(), f.Name+".yaml"))
}

// writeValidFlow writes f to outPath once it is valid. An invalid flow reaches the disk only when the user
// picks "edit" or "exit", and a manual edit is never overwritten by the wizard's flow.
func writeValidFlow(scanner *bufio.Scanner, f *flow.Flow, outPath string) (*flow.Flow, string, error) {
	data, err := renderFlow(f)
	if err != nil {
		return nil, "", err
	}
	invalid := validateDraft(data)
	if invalid == nil {
		return f, outPath, saveFlow(outPath, data)
	}
	return repairFlow(scanner, data, outPath, invalid)
}

// repairFlow asks what to do with an invalid draft until the flow on disk is valid or the user gives up.
func repairFlow(scanner *bufio.Scanner, data []byte, outPath string, err error) (*flow.Flow, string, error) {
	onDisk := false
	for {
		fmt.Printf("\n✗ %s — %v\n", outPath, err)
		choice := promptChoice(scanner, os.Stdout, "What next?", []string{
			"Edit the file manually, then re-validate",
			"Restart the wizard from scratch",
			"Exit (file stays on disk, but invalid)",
		}, 0)
		if choice != 1 && !onDisk {
			if err := saveFlow(outPath, data); err != nil {
				return nil, "", err
			}
			onDisk = true
		}
		switch choice {
		case 0:
			fmt.Print("Press Enter once you've fixed the file: ")
			if !scanner.Scan() {
				return nil, "", fmt.Errorf("flow.yaml left invalid at %s: input ended before the file was fixed: %w", outPath, err)
			}
			var f *flow.Flow
			if f, err = flow.ParseFile(outPath); err == nil {
				return f, outPath, nil
			}
		case 1:
			f := runInitWizard(scanner, os.Stdout)
			outPath = filepath.Join(flowsDir(), f.Name+".yaml")
			if data, err = renderFlow(f); err != nil {
				return nil, "", err
			}
			onDisk = false
			if err = validateDraft(data); err == nil {
				return f, outPath, saveFlow(outPath, data)
			}
		default:
			return nil, "", fmt.Errorf("flow.yaml left invalid at %s: %w", outPath, err)
		}
	}
}

func splitComma(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := parts[:0]
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			result = append(result, t)
		}
	}
	return result
}

// ensureGitignoreEntry дописывает entry в .gitignore в repoDir, если его там ещё нет. Создаёт .gitignore
// при отсутствии.
func ensureGitignoreEntry(repoDir, entry string) error {
	giPath := filepath.Join(repoDir, ".gitignore")
	data, _ := os.ReadFile(giPath)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == entry {
			return nil // уже есть
		}
	}
	content := entry + "\n"
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		content = "\n" + content
	}
	f, err := os.OpenFile(giPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("open .gitignore: %w", err)
	}
	defer f.Close()
	_, err = f.WriteString(content)
	return err
}

// runInitWizard runs the full interactive flow: archetype selection, flow-level name/description, and
// per-stage questions. Returns the fully built Flow — nothing is written to disk yet.
func runInitWizard(scanner *bufio.Scanner, w io.Writer) *flow.Flow {
	name := promptLine(scanner, w, "Flow name (e.g. my-feature): ")
	for name == "" {
		name = promptLine(scanner, w, "Flow name cannot be empty: ")
	}
	description := promptLine(scanner, w, "Flow description: ")

	archetype := promptChoice(scanner, w, "\nWhat kind of flow are you building?", archetypeOptions, archetypeSingleChange)
	stages := buildArchetypeStages(archetype, scanner, w)

	return &flow.Flow{Name: name, Description: description, Stages: stages}
}
