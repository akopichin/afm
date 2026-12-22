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
	"github.com/akopichin/afm/pkg/stagepack"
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

// saveDraft copies the draft file to outPath as it is. Directories made by a failed attempt are removed again.
func saveDraft(draftPath, outPath string) (err error) {
	data, err := os.ReadFile(draftPath)
	if err != nil {
		return fmt.Errorf("read draft: %w", err)
	}
	flowsDir := filepath.Dir(outPath)
	created := missingDirs(flowsDir)
	defer func() {
		if err != nil {
			for _, dir := range created {
				_ = os.Remove(dir) // fails, and keeps the directory, unless it is empty
			}
		}
	}()
	if err := os.MkdirAll(flowsDir, 0o755); err != nil {
		return fmt.Errorf("create flows dir: %w", err)
	}
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		return fmt.Errorf("write flow file: %w", err)
	}
	return nil
}

// missingDirs lists dir and its ancestors that do not exist yet, deepest first. A dangling symlink exists:
// it is not ours to remove.
func missingDirs(dir string) []string {
	var missing []string
	for {
		if _, err := os.Lstat(dir); err == nil {
			return missing
		}
		missing = append(missing, dir)
		parent := filepath.Dir(dir)
		if parent == dir {
			return missing
		}
		dir = parent
	}
}

// writeDraft renders f into the draft file.
func writeDraft(draftPath string, f *flow.Flow) error {
	data, err := renderFlow(f)
	if err != nil {
		return err
	}
	if err := os.WriteFile(draftPath, data, 0644); err != nil {
		return fmt.Errorf("write draft: %w", err)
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

// writeValidFlow saves f to outPath once it is valid. The flow lives in a draft file until then, so an invalid
// flow, or input that ends while the user repairs it, never touches a flow already in the flows directory.
func writeValidFlow(scanner *bufio.Scanner, f *flow.Flow, outPath string) (*flow.Flow, string, error) {
	draftDir, err := os.MkdirTemp("", "afm-flow-draft-")
	if err != nil {
		return nil, "", fmt.Errorf("create draft: %w", err)
	}
	defer func() { _ = os.RemoveAll(draftDir) }()
	draftPath := filepath.Join(draftDir, "flow.yaml")
	if err := writeDraft(draftPath, f); err != nil {
		return nil, "", err
	}

	for {
		// The draft lives in a temporary directory, where a local pack path would not resolve.
		parsed, err := stagepack.ParseWithoutPacks(draftPath)
		if err != nil {
			err = fmt.Errorf("invalid flow.yaml: %w", err)
		} else if err = saveDraft(draftPath, outPath); err == nil {
			return parsed, outPath, nil
		}
		fmt.Printf("\n✗ %s — %v\n", outPath, err)
		choice := promptChoice(scanner, os.Stdout, "What next?", []string{
			"Edit the draft manually, then re-validate",
			"Restart the wizard from scratch",
			"Exit (the draft is saved to the flow path as it is)",
		}, 0)
		switch choice {
		case 0:
			fmt.Printf("Press Enter once you've fixed %s: ", draftPath)
			if !scanner.Scan() {
				return nil, "", fmt.Errorf("flow.yaml not saved at %s: input ended before the draft was fixed: %w", outPath, err)
			}
		case 1:
			f = runInitWizard(scanner, os.Stdout)
			outPath = filepath.Join(flowsDir(), f.Name+".yaml")
			if err := writeDraft(draftPath, f); err != nil {
				return nil, "", err
			}
		default:
			saveErr := saveDraft(draftPath, outPath)
			return nil, "", errors.Join(fmt.Errorf("flow.yaml left invalid at %s: %w", outPath, err), saveErr)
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
