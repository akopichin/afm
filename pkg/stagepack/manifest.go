// Package stagepack loads stage packs: a stage described once (stage.yaml) and pinned to an immutable snapshot.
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
	ManifestFile = "stage.yaml"

	manifestLabel = "stage pack manifest"
	kindStage     = "stage"
	strTag        = "!!str"
)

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

// Only a flow knows these: a pack cannot name the stages of the flow that uses it.
var useSiteKeys = []string{"id", "depends_on", "inputs"}

// The pipeline.yaml fields except entrypoint and roles, plus parameters and the stage.
type Manifest struct {
	pipeline.Manifest `yaml:",inline"`
	Kind              string `yaml:"kind"`
	Params            Params `yaml:"params,omitempty"`
	// Parameters are unsubstituted, so only the stage completed by the flow is validated.
	Stage yaml.Node `yaml:"stage"`
}

type Params map[string]Param

// Without a default the flow must set it.
type Param struct {
	Type    ParamType
	Default yaml.Node
}

// So an empty type is not taken for a missing one.
type paramDecl struct {
	Type    yaml.Node `yaml:"type"`
	Default yaml.Node `yaml:"default"`
}

// Never follows a symlinked manifest.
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
		// The folder and stage id may differ from the declared name; the error carries it too.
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

// Checked as written: an empty entrypoint or roles decodes like a missing one.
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

// Read from nodes: decoding into Param would take a null or empty type for a required string.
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

// The default type is string.
func parseParam(at string, n *yaml.Node) (Param, error) {
	n = resolveAlias(n)
	if n.Kind != yaml.MappingNode {
		return Param{}, fmt.Errorf("%s: declare a parameter as a mapping {type, default}", at)
	}
	// Node.Decode does not reject unknown keys.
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

// A YAML anchor cannot sit on an alias, so one step is enough.
func resolveAlias(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		return n.Alias
	}
	return n
}

// A value no parameter takes keeps its YAML tag name.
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

// Values are not checked: parameters may only get the right type from the flow.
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
