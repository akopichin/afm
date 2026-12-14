package main

import (
	"bufio"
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

// generateAndValidateFlow marshals f to YAML, writes it to outPath, and validates the result via
// flow.ParseFile.
const flowSchemaLine = "# yaml-language-server: $schema=https://raw.githubusercontent.com/akopichin/afm/main/schema/flow.schema.json\n"

func generateAndValidateFlow(f *flow.Flow, outPath string) (string, error) {
	body, err := yaml.Marshal(f)
	if err != nil {
		return "", fmt.Errorf("render flow.yaml: %w", err)
	}
	data := append([]byte(flowSchemaLine), body...)
	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		return "", fmt.Errorf("create flows dir: %w", err)
	}
	if err := os.WriteFile(outPath, data, 0644); err != nil {
		return "", fmt.Errorf("write flow file: %w", err)
	}
	if _, err := flow.ParseFile(outPath); err != nil {
		return string(data), fmt.Errorf("invalid flow.yaml: %w", err)
	}
	return string(data), nil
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

// writeValidFlow writes f to outPath and, while the file is invalid, asks what to do. Editing by hand only
// re-reads the file, so the user's fix is never overwritten by the wizard's flow.
func writeValidFlow(scanner *bufio.Scanner, f *flow.Flow, outPath string) (*flow.Flow, string, error) {
	_, err := generateAndValidateFlow(f, outPath)
	for err != nil {
		fmt.Printf("\n✗ %s — %v\n", outPath, err)
		choice := promptChoice(scanner, os.Stdout, "What next?", []string{
			"Edit the file manually, then re-validate",
			"Restart the wizard from scratch",
			"Exit (file stays on disk, but invalid)",
		}, 0)
		switch choice {
		case 0:
			fmt.Print("Press Enter once you've fixed the file: ")
			if !scanner.Scan() {
				return nil, "", fmt.Errorf("flow.yaml left invalid at %s: input ended before the file was fixed: %w", outPath, err)
			}
			f, err = flow.ParseFile(outPath)
		case 1:
			f = runInitWizard(scanner, os.Stdout)
			outPath = filepath.Join(flowsDir(), f.Name+".yaml")
			_, err = generateAndValidateFlow(f, outPath)
		default:
			return nil, "", fmt.Errorf("flow.yaml left invalid at %s: %w", outPath, err)
		}
	}
	return f, outPath, nil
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
