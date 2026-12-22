package stagepack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const validManifest = `schema_version: 2
kind: stage
name: review
version: 1.2.0
description: Independent review of a stage's diff with a gate.
agents: agents.yaml
resources: [scripts, skills]
requirements:
  tools: [git]
params:
  reviewer_command: {default: review-astra}
  max_failures: {type: int, default: 3}
  strict: {type: bool, default: true}
  skills: {type: list, default: [review, docs]}
  outputs: {type: list, default: [{name: report, path: report.md}]}
  target: {type: string}
  note: {}
stage:
  name: Independent review
  agents: [auto]
  command: review-opus
  skills_dir: skills
  verify:
    steps:
      - name: gate
        run: bash ${pack.dir}/scripts/gate.sh
      - name: review
        command: ${params.reviewer_command}
    max_failures: ${params.max_failures}
`

func TestLoadManifestValid(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ManifestFile, validManifest)
	m, err := LoadManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "review" || m.Version != "1.2.0" || m.Agents != "agents.yaml" || len(m.Resources) != 2 || len(m.Requirements.Tools) != 1 {
		t.Fatalf("package fields: %+v", m.Manifest)
	}
	if p := m.Params["max_failures"]; p.Type != ParamInt || p.Default.Value != "3" {
		t.Errorf("max_failures = %+v", p)
	}
	if p := m.Params["reviewer_command"]; p.Type != ParamString || p.Default.Value != "review-astra" {
		t.Errorf("reviewer_command = %+v", p)
	}
	if p := m.Params["target"]; p.Default.Kind != 0 {
		t.Errorf("target has a default: %+v", p.Default)
	}
	if p := m.Params["note"]; p.Type != ParamString || p.Default.Kind != 0 {
		t.Errorf("note = %+v, want a required string parameter", p)
	}
	if p := m.Params["outputs"]; p.Type != ParamList || len(p.Default.Content) != 1 || p.Default.Content[0].Kind != yaml.MappingNode {
		t.Errorf("outputs = %+v, want a list of one mapping", p)
	}
	if m.Stage.Kind != yaml.MappingNode || len(m.Stage.Content) != 10 {
		t.Fatalf("stage node kind %v with %d entries, want the five stage fields", m.Stage.Kind, len(m.Stage.Content)/2)
	}
}

func TestLoadManifestAcceptsAnEmptyStage(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ManifestFile, "schema_version: 2\nkind: stage\nname: review\nversion: 1\nstage: {}\n")
	if _, err := LoadManifest(root); err != nil {
		t.Fatal(err)
	}
}

func TestLoadManifestParamDeclaredThroughAnAnchor(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ManifestFile, "schema_version: 2\nkind: stage\nname: review\nversion: 1\n"+
		"params:\n  a: &count {type: int, default: 1}\n  b: *count\nstage: {}\n")
	m, err := LoadManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	if p := m.Params["b"]; p.Type != ParamInt || p.Default.Value != "1" {
		t.Fatalf("b = %+v, want the anchored int parameter", p)
	}
}

func TestLoadManifestRejects(t *testing.T) {
	const head = "schema_version: 2\nkind: stage\nname: review\nversion: 1.0.0\n"
	const stage = "stage: {name: Review}\n"
	cases := []struct {
		name, body, want string
	}{
		{"no schema version", "kind: stage\nname: review\nversion: 1\n" + stage, "stage pack manifest stage.yaml: schema_version is required"},
		{"schema version 1", "schema_version: 1\nkind: stage\nname: review\nversion: 1\n" + stage, "unsupported schema_version 1"},
		{"no kind", "schema_version: 2\nname: review\nversion: 1\n" + stage, "kind: stage"},
		{"pipeline kind", "schema_version: 2\nkind: pipeline\nname: review\nversion: 1\n" + stage, `kind "pipeline"`},
		{"unknown key", head + stage + "setup: {}\n", "field setup not found"},
		{"bad name", "schema_version: 2\nkind: stage\nname: Review\nversion: 1\n" + stage, "name"},
		{"no version", "schema_version: 2\nkind: stage\nname: review\n" + stage, "version is required"},
		{"entrypoint", head + "entrypoint: flow.yaml\n" + stage, "entrypoint: a stage pack has no entrypoint flow"},
		{"empty entrypoint", head + "entrypoint: \"\"\n" + stage, "entrypoint: a stage pack has no entrypoint flow"},
		{"null entrypoint", head + "entrypoint: null\n" + stage, "entrypoint: a stage pack has no entrypoint flow"},
		{"roles", head + "roles: {writer: {command: review-writer}}\n" + stage, "roles: a stage pack has no roles"},
		{"empty roles", head + "roles: {}\n" + stage, "roles: a stage pack has no roles"},
		{"null roles", head + "roles: ~\n" + stage, "roles: a stage pack has no roles"},
		{"resource escapes", head + "resources: [../shared]\n" + stage, "leaves the package root"},
		{"nested resource escapes", head + "resources: [scripts/../../x]\n" + stage, "resources[0]"},
		{"absolute resource", head + "resources: [/etc]\n" + stage, "relative"},
		{"agents escape", head + "agents: ../agents.yaml\n" + stage, "leaves the package root"},
		{"unknown param type", head + "params: {x: {type: float}}\n" + stage, `params.x.type: unknown type "float"`},
		{"empty param type", head + "params: {x: {type: \"\"}}\n" + stage, `params.x.type: unknown type ""`},
		{"null param type", head + "params: {x: {type: null}}\n" + stage, `params.x.type: unknown type "null"`},
		{"null param", head + "params: {x: null}\n" + stage, "params.x: declare a parameter as a mapping {type, default}"},
		{"empty param", head + "params:\n  x:\n" + stage, "params.x: declare a parameter as a mapping {type, default}"},
		{"scalar param", head + "params: {x: 3}\n" + stage, "params.x: declare a parameter as a mapping {type, default}"},
		{"params not a mapping", head + "params: [x]\n" + stage, "params: must be a mapping of parameter names to {type, default}"},
		{"bad param name", head + "params: {Max-X: {}}\n" + stage, "params.Max-X"},
		{"unknown param key", head + "params: {x: {defualt: 1}}\n" + stage, "params.x.defualt: unknown key"},
		{"duplicate param key", head + "params: {x: {type: int, type: bool}}\n" + stage, "already defined"},
		{"string default not a string", head + "params: {x: {default: 3}}\n" + stage, "params.x.default: want string, got int"},
		{"int default not an int", head + "params: {x: {type: int, default: three}}\n" + stage, "params.x.default: want int, got string"},
		{"bool default not a bool", head + "params: {x: {type: bool, default: maybe}}\n" + stage, "params.x.default: want bool, got string"},
		{"list default not a list", head + "params: {x: {type: list, default: a}}\n" + stage, "params.x.default: want list, got string"},
		{"list default a mapping", head + "params: {x: {type: list, default: {a: 1}}}\n" + stage, "params.x.default: want list, got mapping"},
		{"null default", head + "params: {x: {default: null}}\n" + stage, "params.x.default: want string, got null"},
		{"no stage", head, "stage is required"},
		{"stage is a list", head + "stage: [a]\n", "stage: must be a mapping"},
		{"stage id", head + "stage: {id: review}\n", "stage.id: id, depends_on and inputs are set where a flow uses the pack"},
		{"stage depends_on", head + "stage: {depends_on: [implement]}\n", "stage.depends_on"},
		{"stage inputs", head + "stage: {inputs: [plan]}\n", "stage.inputs"},
		{"stage unknown field", head + "stage: {nmae: Review}\n", "stage.nmae: unknown key"},
		{"stage uses another pack", head + "stage: {use: ./other}\n", "stage.use: unknown key"},
		{"stage duplicate field", head + "stage: {name: a, name: b}\n", "stage.name: duplicate key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ManifestFile, tc.body)
			_, err := LoadManifest(root)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestLoadManifestRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "stage.yaml")
	if err := os.WriteFile(outside, []byte(validManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ManifestFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(root); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadManifestNamesTheMissingStageFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pipeline.yaml", "schema_version: 2\nname: review\nversion: 1\nentrypoint: flow.yaml\n")
	if _, err := LoadManifest(root); err == nil || !strings.Contains(err.Error(), ManifestFile) {
		t.Fatalf("err = %v, want it to name %s", err, ManifestFile)
	}
}
