// Package stagepack loads stage packs: a stage described once in its own package (stage.yaml with parameters,
// scripts, skills and agent recipes) and pinned to an immutable snapshot, the way pkg/pipeline loads pipelines.
package stagepack

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/pipeline"
)

const (
	// ManifestFile is the manifest at a stage pack's root.
	ManifestFile = "stage.yaml"

	manifestLabel = "stage pack manifest"
	kindStage     = "stage"
)

// ParamType is the type of a pack parameter's value.
type ParamType string

const (
	ParamString ParamType = "string"
	ParamInt    ParamType = "int"
	ParamBool   ParamType = "bool"
	ParamList   ParamType = "list" // a list of strings
)

var paramNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// useSiteKeys are the stage fields only a flow knows: a pack cannot name the stages of the flow that uses it.
var useSiteKeys = []string{"id", "depends_on", "inputs"}

// Manifest is stage.yaml: the fields pipeline.yaml has except entrypoint and roles, the pack's parameters and its
// stage.
type Manifest struct {
	pipeline.Manifest `yaml:",inline"`
	Kind              string           `yaml:"kind"`
	Params            map[string]Param `yaml:"params,omitempty"`
	// Stage is any subset of a flow stage's fields as written; parameters are still unsubstituted, so only the
	// stage completed by the flow is validated as a stage.
	Stage yaml.Node `yaml:"stage"`
}

// Param is a declared pack parameter. An empty Type means string; a parameter without a default must be set by the
// flow that uses the pack.
type Param struct {
	Type    ParamType `yaml:"type,omitempty"`
	Default yaml.Node `yaml:"default,omitempty"`
}

// LoadManifest reads and validates root/stage.yaml. It never follows a symlinked manifest.
func LoadManifest(root string) (Manifest, error) {
	var m Manifest
	if err := pipeline.LoadManifestFile(root, ManifestFile, manifestLabel, &m); err != nil {
		return Manifest{}, err
	}
	if err := m.validate(); err != nil {
		return Manifest{}, fmt.Errorf("%s %s: %w", manifestLabel, ManifestFile, err)
	}
	return m, nil
}

func (m Manifest) validate() error {
	if m.Kind != kindStage {
		if m.Kind == "" {
			return fmt.Errorf("kind: %s is required", kindStage)
		}
		return fmt.Errorf("kind %q: a stage pack declares kind: %s", m.Kind, kindStage)
	}
	if err := m.ValidateShared(); err != nil {
		return err
	}
	if m.Entrypoint != "" {
		return errors.New("entrypoint: a stage pack has no entrypoint flow; its stage is under stage")
	}
	if len(m.Roles) > 0 {
		return errors.New("roles: a stage pack has no roles")
	}
	for _, name := range slices.Sorted(maps.Keys(m.Params)) {
		at := "params." + name
		if !paramNamePattern.MatchString(name) {
			return fmt.Errorf("%s: a parameter name must match %s", at, paramNamePattern)
		}
		if err := m.Params[name].validate(at); err != nil {
			return err
		}
	}
	return checkStage(&m.Stage)
}

func (p Param) validate(at string) error {
	switch p.Type {
	case "", ParamString, ParamInt, ParamBool, ParamList:
	default:
		return fmt.Errorf("%s.type: unknown type %q (supported: string, int, bool, list)", at, p.Type)
	}
	if p.Default.Kind == 0 {
		return nil
	}
	return p.Type.check(at+".default", &p.Default)
}

// check reports whether v, found at key path at, is a value of type t.
func (t ParamType) check(at string, v *yaml.Node) error {
	if v.Kind == yaml.AliasNode && v.Alias != nil {
		v = v.Alias // a YAML anchor cannot sit on an alias, so one step reaches the value
	}
	want := cmp.Or(t, ParamString)
	if got := valueType(v); got != want {
		return fmt.Errorf("%s: want %s, got %s", at, want, got)
	}
	if t != ParamList {
		return nil
	}
	for i, item := range v.Content {
		if got := valueType(item); got != ParamString {
			return fmt.Errorf("%s[%d]: want string, got %s", at, i, got)
		}
	}
	return nil
}

// valueType names the type of a YAML value in the words of parameter types; a value no parameter takes keeps its
// YAML tag name (mapping, float, null, ...).
func valueType(v *yaml.Node) ParamType {
	switch tag := v.ShortTag(); tag {
	case "!!str":
		return ParamString
	case "!!int":
		return ParamInt
	case "!!bool":
		return ParamBool
	case "!!seq":
		return ParamList
	case "!!map":
		return "mapping"
	default:
		return ParamType(strings.TrimPrefix(tag, "!!"))
	}
}

// checkStage accepts a mapping of stage fields without the use-site ones. Values are not checked here: they may hold
// parameters that only the flow's values turn into the right type.
func checkStage(n *yaml.Node) error {
	switch n.Kind {
	case 0:
		return errors.New("stage is required: a mapping with the fields of the pack's stage")
	case yaml.MappingNode:
	default:
		return errors.New("stage: must be a mapping of stage fields")
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i].Value
		if slices.Contains(useSiteKeys, key) {
			return fmt.Errorf("stage.%s: id, depends_on and inputs are set where a flow uses the pack", key)
		}
		if seen[key] {
			return fmt.Errorf("stage.%s: duplicate key", key)
		}
		seen[key] = true
	}
	return pipeline.CheckKeys(kindStage, n, reflect.TypeFor[flow.Stage]())
}
