// Package stagepack loads stage packs: a stage described once in its own package (stage.yaml with parameters,
// scripts, skills and agent recipes) and pinned to an immutable snapshot, the way pkg/pipeline loads pipelines.
package stagepack

import (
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
	strTag        = "!!str"
)

// ParamType is the type of a pack parameter's value.
type ParamType string

const (
	ParamString ParamType = "string"
	ParamInt    ParamType = "int"
	ParamBool   ParamType = "bool"
	ParamList   ParamType = "list"
)

var (
	paramTypes       = []ParamType{ParamString, ParamInt, ParamBool, ParamList}
	paramNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// useSiteKeys are the stage fields only a flow knows: a pack cannot name the stages of the flow that uses it.
var useSiteKeys = []string{"id", "depends_on", "inputs"}

// Manifest is stage.yaml: the fields pipeline.yaml has except entrypoint and roles, the pack's parameters and its
// stage.
type Manifest struct {
	pipeline.Manifest `yaml:",inline"`
	Kind              string `yaml:"kind"`
	Params            Params `yaml:"params,omitempty"`
	// Stage is any subset of a flow stage's fields as written; parameters are still unsubstituted, so only the
	// stage completed by the flow is validated as a stage.
	Stage yaml.Node `yaml:"stage"`
}

// Params are a pack's parameters by name.
type Params map[string]Param

// Param is a declared pack parameter; a parameter without a default must be set by the flow that uses the pack.
type Param struct {
	Type    ParamType
	Default yaml.Node
}

// paramDecl is a parameter declaration as written, so an empty type is not taken for a missing one.
type paramDecl struct {
	Type    yaml.Node `yaml:"type"`
	Default yaml.Node `yaml:"default"`
}

// LoadManifest reads and validates root/stage.yaml. It never follows a symlinked manifest.
func LoadManifest(root string) (Manifest, error) {
	data, err := pipeline.ReadManifestFile(root, ManifestFile, manifestLabel)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := pipeline.DecodeManifest(data, ManifestFile, manifestLabel, &m); err != nil {
		return Manifest{}, err
	}
	err = m.validate()
	if err == nil {
		err = rejectPipelineKeys(data)
	}
	if err != nil {
		// The folder and the stage id may differ from the name the pack declares; the error carries that name too.
		if m.Name != "" {
			return Manifest{}, fmt.Errorf("%s %s of pack %s: %w", manifestLabel, ManifestFile, m.Name, err)
		}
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
	return checkStage(&m.Stage)
}

// rejectPipelineKeys looks at the keys as written: the shared fields decode an empty entrypoint or roles to the
// same zero value as a missing one.
func rejectPipelineKeys(data []byte) error {
	var keys map[string]yaml.Node
	if err := yaml.Unmarshal(data, &keys); err != nil {
		return err
	}
	if _, ok := keys["entrypoint"]; ok {
		return errors.New("entrypoint: a stage pack has no entrypoint flow; its stage is under stage")
	}
	if _, ok := keys["roles"]; ok {
		return errors.New("roles: a stage pack has no roles")
	}
	return nil
}

// UnmarshalYAML reads every declaration from its node: decoding straight into Param would take a null declaration
// or an empty type for a required string parameter.
func (ps *Params) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return errors.New("params: must be a mapping of parameter names to {type, default}")
	}
	var decls map[string]yaml.Node
	if err := n.Decode(&decls); err != nil {
		return fmt.Errorf("params: %w", err)
	}
	*ps = make(Params, len(decls))
	for _, name := range slices.Sorted(maps.Keys(decls)) {
		at := "params." + name
		if !paramNamePattern.MatchString(name) {
			return fmt.Errorf("%s: a parameter name must match %s", at, paramNamePattern)
		}
		decl := decls[name]
		p, err := parseParam(at, &decl)
		if err != nil {
			return err
		}
		(*ps)[name] = p
	}
	return nil
}

// parseParam reads the declaration n of the parameter at key path at. Without a type the parameter is a string.
func parseParam(at string, n *yaml.Node) (Param, error) {
	n = resolveAlias(n)
	if n.Kind != yaml.MappingNode {
		return Param{}, fmt.Errorf("%s: declare a parameter as a mapping {type, default}", at)
	}
	// Node.Decode does not reject unknown keys the way the manifest's strict decoder does.
	if err := pipeline.CheckKeys(at, n, reflect.TypeFor[paramDecl]()); err != nil {
		return Param{}, err
	}
	var d paramDecl
	if err := n.Decode(&d); err != nil {
		return Param{}, fmt.Errorf("%s: %w", at, err)
	}
	p := Param{Type: ParamString, Default: d.Default}
	if d.Type.Kind != 0 {
		p.Type = ParamType(d.Type.Value)
		if valueType(&d.Type) != ParamString || !slices.Contains(paramTypes, p.Type) {
			return Param{}, fmt.Errorf("%s.type: unknown type %q (supported: string, int, bool, list)", at, d.Type.Value)
		}
	}
	if p.Default.Kind == 0 {
		return p, nil
	}
	if got := valueType(resolveAlias(&p.Default)); got != p.Type {
		return Param{}, fmt.Errorf("%s.default: want %s, got %s", at, p.Type, got)
	}
	return p, nil
}

// resolveAlias returns the value an alias names; a YAML anchor cannot sit on an alias, so one step is enough.
func resolveAlias(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		return n.Alias
	}
	return n
}

// valueType names the type of a YAML value in the words of parameter types; a value no parameter takes keeps its
// YAML tag name (mapping, float, null, ...).
func valueType(v *yaml.Node) ParamType {
	switch tag := v.ShortTag(); tag {
	case strTag:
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
