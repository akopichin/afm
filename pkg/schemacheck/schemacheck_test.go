package schemacheck_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/pkg/stagepack"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

const (
	flowSchemaPath   = "../../contracts/schema/flow.schema.json"
	configSchemaPath = "../../contracts/schema/config.schema.json"
)

type schemaDocument map[string]any

func loadSchemaDocument(t *testing.T, path string) schemaDocument {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read schema %s: %v", path, err)
	}
	var doc schemaDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("parse schema %s: %v", path, err)
	}
	return doc
}

func compileSchema(t *testing.T, path string) *jsonschema.Schema {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatalf("absolute schema path %s: %v", path, err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft7)
	sch, err := compiler.Compile(abs)
	if err != nil {
		t.Fatalf("compile schema %s: %v", path, err)
	}
	return sch
}

func jsonInstance(t *testing.T, yamlData []byte) any {
	t.Helper()
	var value any
	if err := yaml.Unmarshal(yamlData, &value); err != nil {
		t.Fatalf("parse YAML instance: %v", err)
	}
	data, err := json.Marshal(stringKeys(value))
	if err != nil {
		t.Fatalf("normalize YAML instance as JSON: %v", err)
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode JSON instance: %v", err)
	}
	return instance
}

// stringKeys turns the map[any]any yaml.v3 builds for a mapping with a non-string key tag (a `!!binary` key) into
// the string-keyed object JSON needs; such a key decodes to a string already.
func stringKeys(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			v[k] = stringKeys(e)
		}
	case map[any]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			out[fmt.Sprint(k)] = stringKeys(e)
		}
		return out
	case []any:
		for i, e := range v {
			v[i] = stringKeys(e)
		}
	default: // a scalar
	}
	return v
}

func schemaAcceptsYAML(t *testing.T, sch *jsonschema.Schema, body string) bool {
	t.Helper()
	return sch.Validate(jsonInstance(t, []byte(body))) == nil
}

// resolveLocalRef follows the local references used by these schemas.
func resolveLocalRef(t *testing.T, doc schemaDocument, node map[string]any, at string) map[string]any {
	t.Helper()
	ref, _ := node["$ref"].(string)
	if ref == "" {
		return node
	}
	if !strings.HasPrefix(ref, "#/") {
		t.Fatalf("%s: unsupported non-local schema reference %q", at, ref)
	}
	var current any = map[string]any(doc)
	for _, token := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		obj, ok := current.(map[string]any)
		if !ok {
			t.Fatalf("%s: %q does not resolve to an object", at, ref)
		}
		current, ok = obj[token]
		if !ok {
			t.Fatalf("%s: unresolved schema reference %q", at, ref)
		}
	}
	resolved, ok := current.(map[string]any)
	if !ok {
		t.Fatalf("%s: %q does not resolve to a schema object", at, ref)
	}
	return resolveLocalRef(t, doc, resolved, at)
}

func schemaForType(t *testing.T, doc schemaDocument, node map[string]any, want, at string) map[string]any {
	t.Helper()
	node = resolveLocalRef(t, doc, node, at)
	if got, _ := node["type"].(string); got == want {
		return node
	}
	for _, keyword := range []string{"anyOf", "oneOf", "allOf"} {
		alternatives, _ := node[keyword].([]any)
		for _, alternative := range alternatives {
			candidate, ok := alternative.(map[string]any)
			if !ok {
				continue
			}
			candidate = resolveLocalRef(t, doc, candidate, at)
			if got, _ := candidate["type"].(string); got == want {
				return candidate
			}
		}
	}
	t.Fatalf("%s: schema does not contain a %s shape", at, want)
	return nil
}

var (
	buttonsType       = reflect.TypeOf(flow.Buttons{})
	eventSelectorType = reflect.TypeOf(lifecyclehooks.EventSelector{})
	verifySpecType    = reflect.TypeOf(flow.VerifySpec{})
	repeatConfigType  = reflect.TypeOf(flow.RepeatConfig{})
)

func assertTypeCovered(t *testing.T, doc schemaDocument, node map[string]any, typ reflect.Type, at string) {
	t.Helper()
	for typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}

	// Buttons has a deliberately different YAML shape from its Go slice: YAML is an ordered label:prompt
	// mapping. Its field-level shape is covered by the behavioral tests below.
	if typ == buttonsType {
		schemaForType(t, doc, node, "object", at)
		return
	}

	// EventSelector accepts scalar 'all' or an event list; ensure its schema includes the array alternative.
	if typ == eventSelectorType {
		schemaForType(t, doc, node, "array", at)
		return
	}

	// VerifySpec is a deliberate union, not a plain object: the schema is oneOf[string, run-step object,
	// command-step object, array of step objects].
	if typ == verifySpecType {
		schemaForType(t, doc, node, "object", at)
		return
	}

	// RepeatConfig is a boolean-or-object union with custom YAML parsing and no yaml tags on its fields,
	// so the generic struct walk cannot see its keys: check them explicitly.
	if typ == repeatConfigType {
		schemaForType(t, doc, node, "boolean", at)
		obj := schemaForType(t, doc, node, "object", at)
		props, _ := obj["properties"].(map[string]any)
		for _, name := range []string{"max_cycles", "keep_runs"} {
			if _, ok := props[name]; !ok {
				t.Errorf("%s: missing repeat field %q", at, name)
			}
		}
		return
	}

	switch typ.Kind() {
	case reflect.Struct:
		obj := schemaForType(t, doc, node, "object", at)
		props, ok := obj["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s: object schema has no properties", at)
		}
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			if field.PkgPath != "" {
				continue
			}
			name := strings.Split(field.Tag.Get("yaml"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			child, ok := props[name].(map[string]any)
			if !ok {
				t.Errorf("%s: missing yaml field %q from %s", at, name, typ)
				continue
			}
			assertTypeCovered(t, doc, child, field.Type, at+"."+name)
		}
	case reflect.Slice, reflect.Array:
		array := schemaForType(t, doc, node, "array", at)
		items, ok := array["items"].(map[string]any)
		if !ok {
			t.Fatalf("%s: array schema has no object-valued items", at)
		}
		assertTypeCovered(t, doc, items, typ.Elem(), at+"[]")
	case reflect.Map:
		obj := schemaForType(t, doc, node, "object", at)
		additional, ok := obj["additionalProperties"].(map[string]any)
		if !ok {
			t.Fatalf("%s: map schema has no object-valued additionalProperties", at)
		}
		assertTypeCovered(t, doc, additional, typ.Elem(), at+".*")
	default:
		// Scalar fields need no deeper structural walk: their presence in the
		// containing object's properties map was already checked by the caller.
	}
}

func assertCovered(t *testing.T, schemaPath string, structType reflect.Type) {
	t.Helper()
	doc := loadSchemaDocument(t, schemaPath)
	assertTypeCovered(t, doc, map[string]any(doc), structType, structType.Name())
}

func TestFlowSchemaCoversStructAtCorrectPaths(t *testing.T) {
	assertCovered(t, flowSchemaPath, reflect.TypeOf(flow.Flow{}))
}

func TestConfigSchemaCoversStructAtCorrectPaths(t *testing.T) {
	assertCovered(t, configSchemaPath, reflect.TypeOf(config.Config{}))
}

func TestSchemasCompileAsDraft7(t *testing.T) {
	compileSchema(t, flowSchemaPath)
	compileSchema(t, configSchemaPath)
}

func TestFlowSchemaMatchesParserEdgeCases(t *testing.T) {
	sch := compileSchema(t, flowSchemaPath)
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"planning stage", "name: f\nstages:\n  - id: s\n    agents: [planning]\n", true},
		{"autonomous stage", "name: f\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"script stage", "name: f\nstages:\n  - id: s\n    script: echo ok\n", true},
		{"interactive stage", "name: f\nstages:\n  - id: s\n    interactive: true\n", true},
		{"ready plan stage", "name: f\nstages:\n  - id: s\n    plan: docs/plan.md\n", true},
		{"zero max rules uses default", "name: f\nmemory:\n  path: memory\n  max_rules: 0\nstages:\n  - id: s\n    agents: [planning]\n", true},
		{"buttons", "name: f\nstages:\n  - id: s\n    agents: [planning]\n    buttons:\n      Lint: Run the linter\n", true},
		{"dot id", "name: f\nstages:\n  - id: .\n    agents: [planning]\n", false},
		{"dot-dot id", "name: f\nstages:\n  - id: ..\n    agents: [planning]\n", false},
		{"no runnable mode", "name: f\nstages:\n  - id: s\n", false},
		{"auto mixed with review", "name: f\nstages:\n  - id: s\n    agents: [auto, review]\n", false},
		{"script mixed with agents", "name: f\nstages:\n  - id: s\n    script: echo ok\n    agents: [planning]\n", false},
		{"script mixed with command", "name: f\nstages:\n  - id: s\n    script: echo ok\n    command: claude\n", false},
		{"script mixed with interactive", "name: f\nstages:\n  - id: s\n    script: echo ok\n    interactive: true\n", false},
		{"script mixed with plan", "name: f\nstages:\n  - id: s\n    script: echo ok\n    plan: plan.md\n", false},
		{"script mixed with verify", "name: f\nstages:\n  - id: s\n    script: echo ok\n    verify: go test ./...\n", false},
		{"script mixed with object verify", "name: f\nstages:\n  - id: s\n    script: echo ok\n    verify:\n      run: go test ./...\n", false},
		{"script mixed with list verify", "name: f\nstages:\n  - id: s\n    script: echo ok\n    verify:\n      - run: go test ./...\n", false},
		{"verify run object", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      run: go test ./...\n", true},
		{"verify command object", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      command: codex\n      prompt: check it\n", true},
		{"verify list of steps", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      - run: go test ./...\n      - command: codex\n", true},
		{"verify run and command together", "name: f\nstages:\n  - id: s\n    agents: [implementation]\n    verify:\n      run: go test ./...\n      command: codex\n", false},
		{"verify unknown agent field", "name: f\nstages:\n  - id: s\n    agents: [implementation]\n    verify:\n      agent: codex\n", false},
		{"verify empty object", "name: f\nstages:\n  - id: s\n    agents: [implementation]\n    verify: {}\n", false},
		{"verify empty list", "name: f\nstages:\n  - id: s\n    agents: [implementation]\n    verify: []\n", false},
		{"verify container form", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - run: go test ./...\n        - command: codex\n      max_failures: 3\n", true},
		{"verify container zero max_failures", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - run: go test ./...\n      max_failures: 0\n", true},
		{"verify container without max_failures", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - run: go test ./...\n", true},
		{"verify container negative max_failures", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - run: go test ./...\n      max_failures: -1\n", false},
		{"verify container empty steps", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps: []\n      max_failures: 2\n", false},
		{"verify container unknown key", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - run: go test ./...\n      bogus: x\n", false},
		{"verify container review_patience", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - command: codex\n      review_patience: 2\n", true},
		{"verify container max_failures and review_patience", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - run: go test ./...\n        - command: codex\n      max_failures: 6\n      review_patience: 2\n", true},
		{"verify container zero review_patience", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - command: codex\n      review_patience: 0\n", true},
		{"verify container negative review_patience", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - command: codex\n      review_patience: -1\n", false},
		{"verify run step name", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      run: go test ./...\n      name: Unit tests\n", true},
		{"verify command step name", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      command: codex\n      name: Code review\n", true},
		{"verify list step names", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      - run: go test ./...\n        name: Unit tests\n      - command: codex\n", true},
		{"verify container step names", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - run: go test ./...\n          name: Unit tests\n        - command: codex\n          name: Code review\n", true},
		{"verify blank step name", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      run: go test ./...\n      name: \"  \"\n", false},
		{"verify empty step name", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      run: go test ./...\n      name: \"\"\n", false},
		{"verify numeric step name", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      run: go test ./...\n      name: 123\n", false},
		{"verify null step name", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      run: go test ./...\n      name: null\n", false},
		{"verify container level name", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      name: Unit tests\n      steps:\n        - run: go test ./...\n", false},
		{"verify container fresh_correction false", "name: f\nstages:\n  - id: s\n    agents: [planning, implementation]\n    verify:\n      steps:\n        - run: go test ./...\n      fresh_correction: false\n", true},
		{"script mixed with buttons", "name: f\nstages:\n  - id: s\n    script: echo ok\n    buttons:\n      Retry: Try again\n", false},
		{"empty button label", "name: f\nstages:\n  - id: s\n    agents: [planning]\n    buttons:\n      \"\": Try again\n", false},
		{"empty button prompt", "name: f\nstages:\n  - id: s\n    agents: [planning]\n    buttons:\n      Retry: \"\"\n", false},
		{"reflect without memory path", "name: f\nstages:\n  - id: s\n    agents: [planning]\n    reflect:\n      file: stage.md\n", false},
		{"parent reflect path", "name: f\nmemory:\n  path: memory\nstages:\n  - id: s\n    agents: [planning]\n    reflect:\n      file: ../escape.md\n", false},
		{"absolute reflect path", "name: f\nmemory:\n  path: memory\nstages:\n  - id: s\n    agents: [planning]\n    reflect:\n      file: /tmp/escape.md\n", false},
		{"reserved reflect path", "name: f\nmemory:\n  path: memory\nstages:\n  - id: s\n    agents: [planning]\n    reflect:\n      file: ./memory.md\n", false},
		{"collaboration max_depth", "name: f\ncollaboration:\n  max_depth: 2\nstages:\n  - id: s\n    agents: [planning]\n", true},
		{"collaboration max_depth zero", "name: f\ncollaboration:\n  max_depth: 0\nstages:\n  - id: s\n    agents: [planning]\n", true},
		{"collaboration negative max_depth", "name: f\ncollaboration:\n  max_depth: -1\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"collaboration mode team", "name: f\ncollaboration:\n  mode: team\nstages:\n  - id: s\n    agents: [planning]\n", true},
		{"collaboration mode assistants", "name: f\ncollaboration:\n  mode: assistants\nstages:\n  - id: s\n    agents: [planning]\n", true},
		{"collaboration mode with max_depth", "name: f\ncollaboration:\n  max_depth: 2\n  mode: assistants\nstages:\n  - id: s\n    agents: [planning]\n", true},
		{"collaboration mode unknown", "name: f\ncollaboration:\n  mode: solo\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"collaboration mode wrong case", "name: f\ncollaboration:\n  mode: Team\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"collaboration mode empty string", "name: f\ncollaboration:\n  mode: \"\"\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"collaboration mode null", "name: f\ncollaboration:\n  mode: null\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"collaboration mode bare key", "name: f\ncollaboration:\n  mode:\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"collaboration mode number", "name: f\ncollaboration:\n  mode: 1\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"collaboration mode list", "name: f\ncollaboration:\n  mode: [team]\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"collaboration hide_attach_helpers is rejected (no per-flow override)", "name: f\ncollaboration:\n  hide_attach_helpers: true\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"collaboration enabled is rejected (no per-flow enable)", "name: f\ncollaboration:\n  enabled: true\nstages:\n  - id: s\n    agents: [planning]\n", false},
		{"assistants scalar", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants: reviewer\n", true},
		{"assistants list of names", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants: [reviewer, qa]\n", true},
		{"assistants object form", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        title: QA gate\n        instruction: check coverage\n        mode: required\n        trigger: on_completion\n", true},
		{"assistants trigger on_message", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n", true},
		{"assistants trigger unknown", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_messages\n", false},
		{"assistants mixed list", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - reviewer\n      - profile: qa\n        mode: required\n", true},
		{"assistants mixed with script", "name: f\nstages:\n  - id: s\n    script: echo ok\n    assistants: reviewer\n", false},
		{"assistants empty profile name", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants: [\"\"]\n", false},
		{"assistants duplicate profile", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants: [reviewer, reviewer]\n", false},
		{"assistants invalid mode", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: reviewer\n        mode: advisry\n", false},
		{"assistants invalid trigger", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: reviewer\n        trigger: on_complete\n", false},
		{"assistants explicit empty mode and trigger", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: reviewer\n        mode: \"\"\n        trigger: \"\"\n", true},
		{"assistants loop object", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: 5m\n          prompt: ping\n", true},
		{"assistants loop single object form", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      profile: qa\n      trigger: on_message\n      loop:\n        every: 5m\n        prompt: ping\n", true},
		{"assistants loop in list", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - reviewer\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: 1h30m\n          prompt: ping\n", true},
		{"assistants loop every plus sign", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: \"+1m\"\n          prompt: ping\n", true},
		{"assistants loop every leading dot", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: \".5m\"\n          prompt: ping\n", true},
		{"assistants loop every trailing dot", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: \"1.s\"\n          prompt: ping\n", true},
		{"assistants loop every micro sign U+03BC", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: \"1μs1s\"\n          prompt: ping\n", true},
		{"assistants loop every micro sign U+00B5", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: \"1µs1s\"\n          prompt: ping\n", true},
		{"assistants loop every days", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: 1d\n          prompt: ping\n", false},
		{"assistants loop without trigger", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        loop:\n          every: 5m\n          prompt: ping\n", false},
		{"assistants loop trigger one_shot", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: one_shot\n        loop:\n          every: 5m\n          prompt: ping\n", false},
		{"assistants loop null", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop: null\n", false},
		{"assistants loop scalar", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop: 5m\n", false},
		{"assistants loop list", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop: []\n", false},
		{"assistants loop empty object", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop: {}\n", false},
		{"assistants loop without every", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          prompt: ping\n", false},
		{"assistants loop numeric every", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: 5\n          prompt: ping\n", false},
		{"assistants loop without prompt", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: 5m\n", false},
		{"assistants loop numeric prompt", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: 5m\n          prompt: 7\n", false},
		{"assistants loop unknown field", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        trigger: on_message\n        loop:\n          every: 5m\n          prompt: ping\n          evry: 1\n", false},
		{"assistants aliased helper in another stage", "name: f\nstages:\n  - id: a\n    agents: [auto]\n    assistants: &h {profile: qa, trigger: on_message, loop: {every: 5m, prompt: ping}}\n  - id: b\n    agents: [auto]\n    assistants: [*h]\n", true},
		{"assistants aliased loop object", "name: f\nstages:\n  - id: a\n    agents: [auto]\n    assistants: {profile: qa, trigger: on_message, loop: &l {every: 5m, prompt: ping}}\n  - id: b\n    agents: [auto]\n    assistants: {profile: qa, trigger: on_message, loop: *l}\n", true},
		{"assistants aliased loop prompt", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants: {profile: qa, instruction: &p ping, trigger: on_message, loop: {every: 5m, prompt: *p}}\n", true},
		{"assistants trigger aliased to loop prompt", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants: {profile: qa, loop: {every: 5m, prompt: &p ping}, trigger: *p}\n", false},
		{"team member", "name: f\nteam:\n  - id: arch\n    profile: rev-arch\n    title: Architecture\n    instruction: Review when asked.\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"team member without instruction", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"team member without id", "name: f\nteam:\n  - profile: qa\n    title: QA\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team member unsafe id", "name: f\nteam:\n  - id: a/b\n    profile: qa\n    title: QA\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team member without profile", "name: f\nteam:\n  - id: qa\n    title: QA\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team member empty title", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: \"\"\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team member unknown key", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    alias: q\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team null", "name: f\nteam: null\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team empty value", "name: f\nteam:\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team empty list", "name: f\nteam: []\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"team as object", "name: f\nteam:\n  id: qa\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat missing key", "name: f\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat false", "name: f\nrepeat: false\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat true", "name: f\nrepeat: true\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat mapping defaults", "name: f\nrepeat:\n  max_cycles: 3\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat empty mapping", "name: f\nrepeat: {}\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat explicit keep_runs zero", "name: f\nrepeat:\n  keep_runs: 0\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat explicit max_cycles zero", "name: f\nrepeat:\n  max_cycles: 0\n  keep_runs: 5\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat full mapping", "name: f\nrepeat:\n  max_cycles: 4\n  keep_runs: 1\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat negative max_cycles", "name: f\nrepeat:\n  max_cycles: -1\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat negative keep_runs", "name: f\nrepeat:\n  keep_runs: -1\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat unknown key", "name: f\nrepeat:\n  max_cycle: 3\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat string instead of bool", "name: f\nrepeat: \"true\"\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat number", "name: f\nrepeat: 3\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat list", "name: f\nrepeat: [1]\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat max_cycles not a number", "name: f\nrepeat:\n  max_cycles: many\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat fractional keep_runs", "name: f\nrepeat:\n  keep_runs: 1.5\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat yaml 1.1 bool yes", "name: f\nrepeat: yes\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat yaml 1.1 bool on", "name: f\nrepeat: on\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat quoted yaml 1.1 bool", "name: f\nrepeat: \"yes\"\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat integral float max_cycles", "name: f\nrepeat:\n  max_cycles: 1.0\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat exponent float max_cycles", "name: f\nrepeat:\n  max_cycles: 1e0\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"repeat fractional max_cycles", "name: f\nrepeat:\n  max_cycles: 1.5\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat null", "name: f\nrepeat: null\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"repeat bare key", "name: f\nrepeat:\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"stage skills scalar", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: tdd\n", true},
		{"stage skills list", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: [tdd, verification, tdd]\n", true},
		{"stage skills namespace", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: superpowers:test-driven-development\n", true},
		{"stage skills empty list", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: []\n", true},
		{"stage skills empty name", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: \"\"\n", false},
		{"stage skills control character", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: \"a\\tb\"\n", false},
		{"stage skills control character in list", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: [ok, \"a\\u0085b\"]\n", false},
		{"stage skills blank name in list", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: [a, \"  \"]\n", false},
		{"stage skills null", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: null\n", false},
		{"stage skills bare key", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills:\n", false},
		{"stage skills number", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: 5\n", false},
		{"stage skills mixed list", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: [a, 1]\n", false},
		{"stage skills object", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: {a: b}\n", false},
		{"stage skills nested list", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills: [[a]]\n", false},
		{"stage skills_dir", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills_dir: ./skills\n", true},
		{"stage skills_dir empty", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills_dir: \"\"\n", false},
		{"stage skills_dir blank", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills_dir: \"  \"\n", false},
		{"stage skills_dir null", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills_dir: null\n", false},
		{"stage skills_dir bare key", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills_dir:\n", false},
		{"stage skills_dir number", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills_dir: 5\n", false},
		{"stage skills_dir tilde", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills_dir: ~/skills\n", false},
		{"assistant skills", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        skills: [review, docs]\n        skills_dir: ./skills\n", true},
		{"assistant skills scalar", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants: {profile: qa, skills: review}\n", true},
		{"assistant skills number", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        skills: 5\n", false},
		{"assistant skills null", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        skills:\n", false},
		{"assistant skills_dir empty", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        skills_dir: \"\"\n", false},
		{"assistant skills_dir tilde", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        skills_dir: ~/skills\n", false},
		{"flow skills_dir", "name: f\nskills_dir: /opt/skills\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"flow skills_dir empty", "name: f\nskills_dir: \"\"\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"flow skills_dir null", "name: f\nskills_dir: null\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"flow skills_dir bare key", "name: f\nskills_dir:\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"flow skills_dir newline", "name: f\nskills_dir: \"a\\nb\"\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"stage skills_dir newline", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    skills_dir: \"a\\nb\"\n", false},
		{"team skills_dir newline", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills_dir: \"a\\nb\"\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"flow skills_dir tilde", "name: f\nskills_dir: ~/skills\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"flow skills_dir list", "name: f\nskills_dir: [a]\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills scalar", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills: tdd\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"team skills list and dir", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills: [tdd, verification]\n    skills_dir: ./skills\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"team skills empty list", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills: []\nstages:\n  - id: s\n    agents: [auto]\n", true},
		{"team skills control character", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills: \"a\\nb\"\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills empty name", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills: \"\"\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills null", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills: null\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills bare key", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills:\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills number", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills: 5\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills mixed list", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills: [a, 1]\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills object", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills: {a: b}\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills_dir empty", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills_dir: \"\"\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills_dir null", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills_dir: null\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills_dir number", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills_dir: 5\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"team skills_dir tilde", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    skills_dir: ~/skills\nstages:\n  - id: s\n    agents: [auto]\n", false},
		{"assistants unknown object key", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: reviewer\n        triger: on_completion\n", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := schemaAcceptsYAML(t, sch, tt.body)
			if got != tt.want {
				t.Errorf("schema accepts = %v, want %v", got, tt.want)
			}

			path := filepath.Join(t.TempDir(), "flow.yaml")
			if err := os.WriteFile(path, []byte(tt.body), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := flow.ParseFile(path)
			runtimeAccepts := err == nil
			if runtimeAccepts != tt.want {
				t.Errorf("flow.ParseFile accepts = %v, want %v (error: %v)", runtimeAccepts, tt.want, err)
			}
		})
	}
}

// budgetValues are the shapes of a budget: value, shared by every place that can declare one.
var budgetValues = []struct {
	name  string
	value string
	want  bool
}{
	{"tokens k suffix", "{tokens: 500k}", true},
	{"tokens m suffix", "{tokens: 1.5m}", true},
	{"tokens decimal k", "{tokens: 1.5k}", true},
	{"tokens integer", "{tokens: 100000}", true},
	{"money dollar suffix", "{money: 5$}", true},
	{"money cents", "{money: 0.50$}", true},
	{"money number", "{money: 2.5}", true},
	{"tokens and money", "{tokens: 1m, money: 10$}", true},
	{"policy hard", "{tokens: 1k, stop_policy: hard}", true},
	{"policy medium", "{tokens: 1k, stop_policy: medium}", true},
	{"policy info", "{money: 1$, stop_policy: info}", true},
	{"unknown policy", "{tokens: 1k, stop_policy: soft}", false},
	{"policy wrong case", "{tokens: 1k, stop_policy: HARD}", false},
	{"null", "null", false},
	{"bare key", "", false},
	{"empty mapping", "{}", false},
	{"scalar", "5", false},
	{"unknown key", "{tokens: 1k, limit: 5}", false},
	{"policy only", "{stop_policy: hard}", false},
	{"tokens zero", "{tokens: 0}", false},
	{"tokens negative", "{tokens: -5}", false},
	{"tokens without suffix", "{tokens: \"500\"}", false},
	{"tokens bad suffix", "{tokens: 5x}", false},
	{"tokens too many decimals", "{tokens: 1.5555k}", false},
	{"tokens null", "{tokens: null}", false},
	{"money zero", "{money: 0$}", false},
	{"money negative", "{money: -5}", false},
	{"money without suffix", "{money: \"5\"}", false},
	{"money null", "{money: null}", false},
}

// budgetPlaces put a budget value where the flow can declare one; %s is the value.
var budgetPlaces = []struct{ name, flow string }{
	{"run", "name: f\nbudget: %s\nstages:\n  - id: s\n    agents: [auto]\n"},
	{"stage", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    budget: %s\n"},
	{"stage assistant", "name: f\nstages:\n  - id: s\n    agents: [auto]\n    assistants:\n      - profile: qa\n        budget: %s\n"},
	{"team member", "name: f\nteam:\n  - id: qa\n    profile: qa\n    title: QA\n    budget: %s\nstages:\n  - id: s\n    agents: [auto]\n"},
}

func TestFlowSchemaMatchesParserBudget(t *testing.T) {
	sch := compileSchema(t, flowSchemaPath)
	for _, place := range budgetPlaces {
		for _, v := range budgetValues {
			t.Run(place.name+"/"+v.name, func(t *testing.T) {
				body := fmt.Sprintf(place.flow, v.value)
				if got := schemaAcceptsYAML(t, sch, body); got != v.want {
					t.Errorf("schema accepts = %v, want %v", got, v.want)
				}
				path := filepath.Join(t.TempDir(), "flow.yaml")
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := flow.ParseFile(path); (err == nil) != v.want {
					t.Errorf("flow.ParseFile accepts = %v, want %v (error: %v)", err == nil, v.want, err)
				}
			})
		}
	}
}

// A profile's budget is the default for the helpers it creates; it takes the same value shapes.
func TestConfigSchemaMatchesProfileBudget(t *testing.T) {
	sch := compileSchema(t, configSchemaPath)
	for _, v := range budgetValues {
		t.Run(v.name, func(t *testing.T) {
			body := fmt.Sprintf("collaboration:\n  profiles:\n    p:\n      command: /abs/x.sh\n      budget: %s\n", v.value)
			if got := schemaAcceptsYAML(t, sch, body); got != v.want {
				t.Errorf("schema accepts = %v, want %v", got, v.want)
			}
			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, "config.yaml"), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := config.LoadFrom(t.TempDir(), projectDir); (err == nil) != v.want {
				t.Errorf("config.LoadFrom accepts = %v, want %v (error: %v)", err == nil, v.want, err)
			}
		})
	}
}

func TestRepositoryYAMLExamplesMatchSchemas(t *testing.T) {
	flowSchema := compileSchema(t, flowSchemaPath)
	flowExamples, err := filepath.Glob("../../examples/*/flow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(flowExamples) == 0 {
		t.Fatal("no flow examples found")
	}
	packExamples, err := filepath.Glob("../../examples/stage-packs/flows/*.yaml")
	if err != nil || len(packExamples) == 0 {
		t.Fatalf("no stage pack examples found: %v", err)
	}
	for _, path := range append(flowExamples, packExamples...) {
		t.Run(strings.TrimPrefix(path, "../../examples/"), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := flowSchema.Validate(jsonInstance(t, data)); err != nil {
				t.Errorf("%s does not match flow schema: %v", path, err)
			}
		})
	}

	configSchema := compileSchema(t, configSchemaPath)
	exampleConfigs, err := filepath.Glob("../../examples/*/.afm/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range append([]string{"../../config.example.yaml"}, exampleConfigs...) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := configSchema.Validate(jsonInstance(t, data)); err != nil {
			t.Errorf("%s does not match config schema: %v", path, err)
		}
	}
}

func TestConfigSchemaMatchesSkillsDir(t *testing.T) {
	sch := compileSchema(t, configSchemaPath)
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"absolute path", "skills_dir: /opt/skills\n", true},
		{"relative path", "skills_dir: ./skills\n", true},
		{"empty string", "skills_dir: \"\"\n", false},
		{"blank string", "skills_dir: \"  \"\n", false},
		{"null", "skills_dir: null\n", false},
		{"bare key", "skills_dir:\n", false},
		{"number", "skills_dir: 5\n", false},
		{"list", "skills_dir: [a]\n", false},
		{"tilde", "skills_dir: ~/skills\n", false},
		{"newline", "skills_dir: \"a\\nb\"\n", false},
		{"c1 control character", "skills_dir: \"a\\u0085b\"\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := schemaAcceptsYAML(t, sch, tt.body); got != tt.want {
				t.Errorf("schema accepts = %v, want %v", got, tt.want)
			}
			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, "config.yaml"), []byte(tt.body), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := config.LoadFrom(t.TempDir(), projectDir)
			if runtimeAccepts := err == nil; runtimeAccepts != tt.want {
				t.Errorf("config.LoadFrom accepts = %v, want %v (error: %v)", runtimeAccepts, tt.want, err)
			}
		})
	}
}

func TestConfigSchemaMatchesDockerRunArgs(t *testing.T) {
	sch := compileSchema(t, configSchemaPath)
	for _, tt := range []struct {
		name  string
		body  string
		valid bool
	}{
		{name: "flag with a value", body: "docker: {run_args: ['--add-host=db:host-gateway']}\n", valid: true},
		{name: "flag without a value", body: "docker: {run_args: [--privileged]}\n", valid: true},
		{name: "own flag as a prefix", body: "docker: {run_args: [--userns=host]}\n", valid: true},
		{name: "empty list", body: "docker: {run_args: []}\n", valid: true},
		{name: "value after a space", body: "docker: {run_args: ['--memory 8g']}\n"},
		{name: "separate word", body: "docker: {run_args: [--memory, 8g]}\n"},
		{name: "short flag", body: "docker: {run_args: [-it]}\n"},
		{name: "flag of afm", body: "docker: {run_args: [--user=0]}\n"},
		{name: "flag of afm without a value", body: "docker: {run_args: [--detach]}\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, "config.yaml"), []byte(tt.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := config.LoadFrom(t.TempDir(), projectDir)
			if runtimeAccepts := err == nil; runtimeAccepts != tt.valid {
				t.Errorf("config.LoadFrom accepts = %v, want %v (error: %v)", runtimeAccepts, tt.valid, err)
			}
			if got := schemaAcceptsYAML(t, sch, tt.body); got != tt.valid {
				t.Errorf("schema accepts = %v, want %v", got, tt.valid)
			}
		})
	}
}

func TestConfigSchemaMatchesCommandNames(t *testing.T) {
	sch := compileSchema(t, configSchemaPath)
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"names", "command_names:\n  /opt/a.sh: Agent A\n  claude: Main\n", true},
		{"empty mapping", "command_names: {}\n", true},
		{"padded value", "command_names:\n  /a.sh: \" Name \"\n", true},
		{"numeric string value", "command_names:\n  /a.sh: \"123\"\n", true},
		{"empty value", "command_names:\n  /a.sh: \"\"\n", false},
		{"blank value", "command_names:\n  /a.sh: \"  \"\n", false},
		{"null value", "command_names:\n  /a.sh: null\n", false},
		{"bare value", "command_names:\n  /a.sh:\n", false},
		{"number value", "command_names:\n  /a.sh: 123\n", false},
		{"bool value", "command_names:\n  /a.sh: true\n", false},
		{"map value", "command_names:\n  /a.sh:\n    x: y\n", false},
		{"list value", "command_names:\n  /a.sh: [x]\n", false},
		{"empty key", "command_names:\n  \"\": Name\n", false},
		{"blank key", "command_names:\n  \"  \": Name\n", false},
		{"null section", "command_names:\n", false},
		{"list section", "command_names: [a]\n", false},
		{"string section", "command_names: Name\n", false},
		{"unknown name", "unknown_command_name: test\n", true},
		{"unknown name padded", "unknown_command_name: \" test \"\n", true},
		{"unknown name empty", "unknown_command_name: \"\"\n", false},
		{"unknown name blank", "unknown_command_name: \"  \"\n", false},
		{"unknown name null", "unknown_command_name: null\n", false},
		{"unknown name bare", "unknown_command_name:\n", false},
		{"unknown name number", "unknown_command_name: 5\n", false},
		{"unknown name bool", "unknown_command_name: true\n", false},
		{"unknown name list", "unknown_command_name: [a]\n", false},
		{"merged names", "command_names:\n  <<: {claude: Main}\n", true},
		{"top-level merged names", "<<: {command_names: {claude: Main}, unknown_command_name: Top}\n", true},
		{"aliased names", "unknown_command_name: &label Shared\ncommand_names:\n  claude: *label\n", true},
		{"merged number value", "command_names:\n  <<: {claude: 123}\n", false},
		{"top-level merged number value", "<<: {command_names: {claude: 123}}\n", false},
		{"top-level merged blank unknown name", "<<: {unknown_command_name: \"  \"}\n", false},
		{"top-level merged number unknown name", "<<: {unknown_command_name: 123}\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := schemaAcceptsYAML(t, sch, tt.body); got != tt.want {
				t.Errorf("schema accepts = %v, want %v", got, tt.want)
			}
			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, "config.yaml"), []byte(tt.body), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := config.LoadFrom(t.TempDir(), projectDir)
			if runtimeAccepts := err == nil; runtimeAccepts != tt.want {
				t.Errorf("config.LoadFrom accepts = %v, want %v (error: %v)", runtimeAccepts, tt.want, err)
			}
		})
	}
}

func TestConfigSchemaMatchesAddStageSwitch(t *testing.T) {
	sch := compileSchema(t, configSchemaPath)
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"enabled false", "add_stage:\n  enabled: false\n", true},
		{"enabled true", "add_stage:\n  enabled: true\n", true},
		{"empty mapping", "add_stage: {}\n", true},
		{"string instead of bool", "add_stage:\n  enabled: \"false\"\n", false},
		{"number instead of bool", "add_stage:\n  enabled: 0\n", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := schemaAcceptsYAML(t, sch, tt.body); got != tt.want {
				t.Errorf("schema accepts = %v, want %v", got, tt.want)
			}

			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, "config.yaml"), []byte(tt.body), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := config.LoadFrom(t.TempDir(), projectDir)
			if runtimeAccepts := err == nil; runtimeAccepts != tt.want {
				t.Errorf("config.LoadFrom accepts = %v, want %v (error: %v)", runtimeAccepts, tt.want, err)
			}
		})
	}
}

func TestConfigSchemaMatchesHideAttachHelpers(t *testing.T) {
	sch := compileSchema(t, configSchemaPath)
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"true", "collaboration:\n  hide_attach_helpers: true\n", true},
		{"false", "collaboration:\n  hide_attach_helpers: false\n", true},
		{"with neighbour", "collaboration:\n  mode: assistants\n  hide_attach_helpers: true\n", true},
		{"string instead of bool", "collaboration:\n  hide_attach_helpers: \"true\"\n", false},
		{"number instead of bool", "collaboration:\n  hide_attach_helpers: 1\n", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := schemaAcceptsYAML(t, sch, tt.body); got != tt.want {
				t.Errorf("schema accepts = %v, want %v", got, tt.want)
			}

			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, "config.yaml"), []byte(tt.body), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := config.LoadFrom(t.TempDir(), projectDir)
			if runtimeAccepts := err == nil; runtimeAccepts != tt.want {
				t.Errorf("config.LoadFrom accepts = %v, want %v (error: %v)", runtimeAccepts, tt.want, err)
			}
		})
	}
}

func TestConfigSchemaMatchesCollaborationRuntimeContext(t *testing.T) {
	sch := compileSchema(t, configSchemaPath)
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"collaboration isolated", "collaboration:\n  runtime_context: isolated\n", true},
		{"collaboration wrapper", "collaboration:\n  runtime_context: wrapper\n", true},
		{"profile wrapper without command", "collaboration:\n  profiles:\n    p:\n      runtime_context: wrapper\n", true},
		{"profile with command", "collaboration:\n  profiles:\n    p:\n      command: /abs/x.sh\n      runtime_context: isolated\n", true},
		{"unknown value", "collaboration:\n  runtime_context: host\n", false},
		{"wrong case", "collaboration:\n  runtime_context: Wrapper\n", false},
		{"empty string", "collaboration:\n  runtime_context: \"\"\n", false},
		{"explicit null", "collaboration:\n  runtime_context: null\n", false},
		{"number", "collaboration:\n  runtime_context: 1\n", false},
		{"profile unknown value", "collaboration:\n  profiles:\n    p:\n      runtime_context: host\n", false},
		{"profile explicit null", "collaboration:\n  profiles:\n    p:\n      runtime_context: null\n", false},
		{"merge-tag key null", "collaboration: { !!merge runtime_context: null }\n", false},
		{"binary key null", "collaboration: { !!binary cnVudGltZV9jb250ZXh0: null }\n", false},
		{"profile binary key null", "collaboration:\n  profiles:\n    p: { !!binary cnVudGltZV9jb250ZXh0: null }\n", false},
		{"binary key host", "collaboration: { !!binary cnVudGltZV9jb250ZXh0: host }\n", false},
		{"merged null", "collaboration: { <<: { !!merge runtime_context: null } }\n", false},
		{"binary key overrides merged host", "collaboration: { <<: { runtime_context: host }, !!binary cnVudGltZV9jb250ZXh0: isolated }\n", true},
		{"merge-tag key overrides merged host", "collaboration: { <<: { runtime_context: host }, !!merge runtime_context: isolated }\n", true},
		{"profile binary key shadows merged null", "collaboration:\n  profiles:\n    p: { <<: { runtime_context: null }, !!binary cnVudGltZV9jb250ZXh0: isolated }\n", true},
		{"earlier tagged mapping in merge sequence", "collaboration: { <<: [ { !!binary cnVudGltZV9jb250ZXh0: isolated }, { runtime_context: host } ] }\n", true},
		{"earlier host in merge sequence", "collaboration: { <<: [ { runtime_context: host }, { !!binary cnVudGltZV9jb250ZXh0: isolated } ] }\n", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := schemaAcceptsYAML(t, sch, tt.body); got != tt.want {
				t.Errorf("schema accepts = %v, want %v", got, tt.want)
			}

			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, "config.yaml"), []byte(tt.body), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := config.LoadFrom(t.TempDir(), projectDir)
			if runtimeAccepts := err == nil; runtimeAccepts != tt.want {
				t.Errorf("config.LoadFrom accepts = %v, want %v (error: %v)", runtimeAccepts, tt.want, err)
			}
		})
	}
}

func TestConfigSchemaMatchesProfileStageContext(t *testing.T) {
	sch := compileSchema(t, configSchemaPath)
	profile := func(block string) string {
		return "collaboration:\n  profiles:\n    p:\n      command: /abs/x.sh\n" + block
	}
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"no block", profile(""), true},
		{"empty inputs", profile("      stage_context: {inputs: []}\n"), true},
		{"valid references", profile("      stage_context: {inputs: [prep.rules, prep.results.json]}\n"), true},
		{"explicit null", profile("      stage_context: null\n"), false},
		{"empty mapping", profile("      stage_context: {}\n"), false},
		{"inputs null", profile("      stage_context: {inputs: null}\n"), false},
		{"inputs scalar", profile("      stage_context: {inputs: prep.rules}\n"), false},
		{"number item", profile("      stage_context: {inputs: [123]}\n"), false},
		{"reference without dot", profile("      stage_context: {inputs: [rules]}\n"), false},
		{"unknown key", profile("      stage_context: {inputs: [], extra: x}\n"), false},
		{"list instead of mapping", profile("      stage_context: []\n"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := schemaAcceptsYAML(t, sch, tt.body); got != tt.want {
				t.Errorf("schema accepts = %v, want %v", got, tt.want)
			}

			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, "config.yaml"), []byte(tt.body), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := config.LoadFrom(t.TempDir(), projectDir)
			if runtimeAccepts := err == nil; runtimeAccepts != tt.want {
				t.Errorf("config.LoadFrom accepts = %v, want %v (error: %v)", runtimeAccepts, tt.want, err)
			}
		})
	}
}

// The schema and the use-site rules of pkg/stagepack agree; the pack's own parameters are known only to afm validate.
func TestFlowSchemaMatchesStagePackUse(t *testing.T) {
	sch := compileSchema(t, flowSchemaPath)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "gate"), 0755); err != nil {
		t.Fatal(err)
	}
	manifest := "schema_version: 2\nkind: stage\nname: gate\nversion: 1.0.0\nparams:\n  text: {type: string, default: a}\n" +
		"  parts: {type: list, default: []}\nstage:\n  script: echo ${params.text}\n"
	if err := os.WriteFile(filepath.Join(dir, "gate", "stage.yaml"), []byte(manifest), 0644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name  string
		stage string
		want  bool
	}{
		{"local pack", "{id: a, use: ./gate}", true},
		{"parameters", "{id: a, use: ./gate, with: {text: b, parts: [x]}}", true},
		{"field next to use", "{id: a, use: ./gate, depends_on: []}", true},
		{"with without use", "{id: a, script: echo, with: {text: b}}", false},
		{"no id", "{use: ./gate}", false},
		{"empty path", "{id: a, use: \"\"}", false},
		{"null", "{id: a, use: null}", false},
		{"list", "{id: a, use: [./gate]}", false},
		{"repository as a path", "{id: a, use: \"https://example.com/packs.git\"}", false},
		{"git without ref", "{id: a, use: {git: \"https://example.com/packs.git\"}}", false},
		{"unknown git key", "{id: a, use: {git: \"https://example.com/packs.git\", ref: v1, tag: v1}}", false},
		{"with is a list", "{id: a, use: ./gate, with: [text]}", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := "name: f\nstages:\n  - " + tt.stage + "\n"
			if got := schemaAcceptsYAML(t, sch, body); got != tt.want {
				t.Errorf("schema accepts = %v, want %v", got, tt.want)
			}
			path := filepath.Join(dir, "flow.yaml")
			if err := os.WriteFile(path, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := stagepack.Resolve(t.Context(), path, stagepack.Options{CacheRoot: snapshotCache(t)})
			if accepts := err == nil; accepts != tt.want {
				t.Errorf("stagepack.Resolve accepts = %v, want %v (error: %v)", accepts, tt.want, err)
			}
		})
	}
	if !schemaAcceptsYAML(t, sch, "name: f\nstages:\n  - {id: a, use: {git: \"https://example.com/packs.git\", ref: v1, path: gate}}\n") {
		t.Error("schema refuses a Git pack")
	}
}

// templates_from takes the same sources as use; what is in the folder is known only to the resolver.
func TestFlowSchemaMatchesTemplateLibraries(t *testing.T) {
	sch := compileSchema(t, flowSchemaPath)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "stages", "gate"), 0755); err != nil {
		t.Fatal(err)
	}
	manifest := "schema_version: 2\nkind: stage\nname: gate\nversion: 1.0.0\nstage:\n  script: echo\n"
	if err := os.WriteFile(filepath.Join(dir, "stages", "gate", "stage.yaml"), []byte(manifest), 0644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, value string
		want        bool
	}{
		{"local folder", "[{use: ./stages}]", true},
		{"pick", "[{use: ./stages, pick: [gate]}]", true},
		{"no libraries", "[]", true},
		{"empty pick", "[{use: ./stages, pick: []}]", false},
		{"pick a text", "[{use: ./stages, pick: gate}]", false},
		{"pick with a null", "[{use: ./stages, pick: [gate, ~]}]", false},
		{"pick with a number", "[{use: ./stages, pick: [gate, 7]}]", false},
		{"pick with a blank", "[{use: ./stages, pick: [gate, '']}]", false},
		{"picked twice", "[{use: ./stages, pick: [gate, gate]}]", false},
		{"no use", "[{pick: [gate]}]", false},
		{"parameters", "[{use: ./stages, with: {a: b}}]", false},
		{"unknown key", "[{use: ./stages, only: [gate]}]", false},
		{"path alone", "[./stages]", false},
		{"not a list", "{use: ./stages}", false},
		{"null", "", false},
		{"repository as a path", "[{use: \"https://example.com/stages.git\"}]", false},
		{"git without ref", "[{use: {git: \"https://example.com/stages.git\"}}]", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := "name: f\ntemplates_from: " + tt.value + "\nstages:\n  - {id: a, agents: [auto]}\n"
			if got := schemaAcceptsYAML(t, sch, body); got != tt.want {
				t.Errorf("schema accepts = %v, want %v", got, tt.want)
			}
			path := filepath.Join(dir, "flow.yaml")
			if err := os.WriteFile(path, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := stagepack.Resolve(t.Context(), path, stagepack.Options{CacheRoot: snapshotCache(t)})
			if accepts := err == nil; accepts != tt.want {
				t.Errorf("stagepack.Resolve accepts = %v, want %v (error: %v)", accepts, tt.want, err)
			}
		})
	}
}
