package docker_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
)

// templateOnlyFlow names its commands nowhere but in templates.
func templateOnlyFlow(t *testing.T) *flow.Flow {
	t.Helper()
	path := filepath.Join(t.TempDir(), "flow.yaml")
	if err := os.WriteFile(path, []byte(`
name: f
templates:
  baker: {agents: [auto], command: oven, verify: {command: taster}}
  icer: {agents: [auto], verify: [{run: "true"}, {command: codex-as-claude}]}
stages:
  - {id: pick, script: echo}
  - {id: cakes, depends_on: [pick], stages_from: pick/cakes.json}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := flow.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// The container is prepared once, before any stage is added: what only a template uses must be found too.
func TestPreparationSeesTemplates(t *testing.T) {
	f := templateOnlyFlow(t)
	recipes := map[string]config.AgentRecipe{"oven": {}, "taster": {}, "unused": {}}

	if got, want := docker.CommandNames(f, "claude", nil), []string{"codex-as-claude", "oven", "taster"}; !slices.Equal(got, want) {
		t.Errorf("CommandNames = %v, want %v", got, want)
	}
	if got := docker.UsedRecipeCommands(f, "claude", recipes); len(got) != 2 || !got["oven"] || !got["taster"] {
		t.Errorf("UsedRecipeCommands = %v, want oven and taster", got)
	}
	used := docker.UsedRecipes(f, "claude", recipes)
	if _, ok := used["oven"]; !ok || len(used) != 2 {
		t.Errorf("UsedRecipes = %v, want oven and taster", used)
	}
	if !docker.UsesCodex(f, "claude", nil) {
		t.Error("UsesCodex = false for a template verified by codex")
	}

	bin := t.TempDir()
	for _, name := range []string{"oven", "taster"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	mounts := docker.ScanCommands(f, "claude", nil)
	if len(mounts) != 2 || mounts[0].ContainerName != "oven" || mounts[1].ContainerName != "taster" {
		t.Errorf("ScanCommands = %+v, want oven and taster", mounts)
	}
}

func TestUsesCodex_TemplateCommand(t *testing.T) {
	f := &flow.Flow{Templates: map[string]flow.Stage{"t": {Command: "codex-as-claude"}}}
	if !docker.UsesCodex(f, "claude", nil) {
		t.Error("UsesCodex = false for a template run by codex")
	}
}
