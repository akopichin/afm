package config

import (
	"encoding/json"
	"fmt"

	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/budget"
	"gopkg.in/yaml.v3"
)

// CollaborationConfig gates helper agents: tri-state switch, profiles and delegation limits.
type CollaborationConfig struct {
	// nil is on; env AFM_COLLABORATION=0 turns it off.
	Enabled *bool `yaml:"enabled,omitempty"`
	// Pointer keeps an explicit 0 (no helpers) apart from unset; the default lives in assistants.ResolveDepth.
	MaxDepth *int `yaml:"max_depth,omitempty"`
	// nil is unset; the "team" default is applied only at mode resolution.
	Mode *assistants.CollaborationMode `yaml:"mode,omitempty"`
	// nil is unset, so a project false can override a global true.
	HideAttachHelpers *bool `yaml:"hide_attach_helpers,omitempty"`
	// nil is unset; only assistants.ResolveRuntimeContext applies the isolated default.
	RuntimeContext *assistants.RuntimeContext `yaml:"runtime_context,omitempty"`
	// Profiles are local roles keyed by id; builtin plus these are the only sources.
	Profiles map[string]ProfileConfig `yaml:"profiles,omitempty"`
	// Limits carries delegation limits.
	Limits CollaborationLimits `yaml:"limits,omitempty"`

	// Raw per-layer max_depth, kept by mergeFile so the depth policy can name its source.
	maxDepthGlobal  *int
	maxDepthProject *int
}

// Raw nodes are checked first: a pointer cannot tell `mode: null` from absent and would stringify a number.
func (c *CollaborationConfig) UnmarshalYAML(node *yaml.Node) error {
	if modeNode := findMapValue(node, "mode"); modeNode != nil {
		if _, err := assistants.ParseCollaborationModeNode(modeNode); err != nil {
			return err
		}
	}
	if err := validateRuntimeContextNode("collaboration.runtime_context", node); err != nil {
		return err
	}
	type plain CollaborationConfig // no methods, so decoding does not recurse
	return node.Decode((*plain)(c))
}

// checks the node yaml.v3 will actually decode, before null turns into "not set"
func validateRuntimeContextNode(field string, node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return nil // the struct decode reports it
	}
	var values map[string]yaml.Node
	if err := node.Decode(&values); err != nil {
		return err
	}
	n, set := values["runtime_context"]
	if !set {
		return nil
	}
	if _, err := assistants.ParseRuntimeContextNode(field, &n); err != nil {
		return fmt.Errorf("%w (line %d)", err, n.Line)
	}
	return nil
}

// Same precedence as yaml.v3, including `<<`: otherwise an anchored value would skip validation.
// Seen mappings are skipped so a self-referential anchor cannot overflow the stack.
func findMapValue(node *yaml.Node, key string) *yaml.Node {
	return findMapValueSeen(node, key, map[*yaml.Node]bool{})
}

const (
	yamlMergeTag = "!!merge"
	yamlNullTag  = "!!null"
)

func findMapValueSeen(node *yaml.Node, key string, seen map[*yaml.Node]bool) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	if node.Kind != yaml.MappingNode || seen[node] {
		return nil
	}
	seen[node] = true
	for i := 0; i+1 < len(node.Content); i += 2 {
		k := node.Content[i]
		if k.Kind == yaml.AliasNode {
			k = k.Alias
		}
		if k.Kind == yaml.ScalarNode && k.Value == key && k.Tag != yamlMergeTag {
			return node.Content[i+1]
		}
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Tag != yamlMergeTag {
			continue
		}
		merged := node.Content[i+1]
		if merged.Kind == yaml.AliasNode {
			merged = merged.Alias
		}
		sources := []*yaml.Node{merged}
		if merged.Kind == yaml.SequenceNode {
			sources = merged.Content
		}
		for _, src := range sources {
			if v := findMapValueSeen(src, key, seen); v != nil {
				return v
			}
		}
	}
	return nil
}

// MaxDepthLayers returns per-layer max_depth; nil means unset in that layer.
func (c CollaborationConfig) MaxDepthLayers() (global, project *int) {
	return c.maxDepthGlobal, c.maxDepthProject
}

// IsEnabled: env AFM_COLLABORATION > config > on.
func (c CollaborationConfig) IsEnabled() bool {
	if v, set := envBool("AFM_COLLABORATION"); set {
		return v
	}
	return c.Enabled == nil || *c.Enabled
}

// ShouldHideAttachHelpers: env AFM_HIDE_ATTACH_HELPERS > config > false; only visibility.
func (c CollaborationConfig) ShouldHideAttachHelpers() bool {
	if v, set := envBool("AFM_HIDE_ATTACH_HELPERS"); set {
		return v
	}
	return c.HideAttachHelpers != nil && *c.HideAttachHelpers
}

// ProfileConfig is one configured assistant role.
type ProfileConfig struct {
	Title        string `yaml:"title,omitempty"`
	Command      string `yaml:"command,omitempty"`
	Instructions string `yaml:"instructions,omitempty"`
	// Delegate lets the profile create child tasks; opt-in since it spawns subprocesses.
	Delegate bool `yaml:"delegate,omitempty"`
	// nil наследует collaboration.runtime_context.
	RuntimeContext *assistants.RuntimeContext `yaml:"runtime_context,omitempty"`
	// лимит расхода помощников профиля; nil не задан
	Budget *budget.Spec `yaml:"budget,omitempty"`
	// StageContext selects helper inputs; nil keeps the full context.
	StageContext *assistants.StageContext `yaml:"stage_context,omitempty" json:"stage_context,omitempty"`
}

// UnmarshalYAML checks settings before null becomes an absent pointer.
func (p *ProfileConfig) UnmarshalYAML(node *yaml.Node) error {
	const field = "collaboration.profiles.*.runtime_context"
	if err := validateRuntimeContextNode(field, node); err != nil {
		return err
	}
	n, set, err := budget.EffectiveYAMLValue(node, "budget")
	if err != nil {
		return err
	}
	if set && n.ShortTag() == yamlNullTag {
		return fmt.Errorf("collaboration.profiles.*.budget must not be null (line %d): give tokens and/or money, or remove the key", n.Line)
	}
	contextNode, contextSet, err := budget.EffectiveYAMLValue(node, "stage_context")
	if err != nil {
		return err
	}
	if contextSet && contextNode.ShortTag() == yamlNullTag {
		return fmt.Errorf("collaboration.profiles.*.stage_context must not be null (line %d)", contextNode.Line)
	}
	type plain ProfileConfig // no methods, so decoding does not recurse
	return node.Decode((*plain)(p))
}

// CollaborationLimits carries delegation limits.
type CollaborationLimits struct {
	// MaxTasks caps helper tasks over a whole run, descendants included; nil is unlimited.
	MaxTasks *int `yaml:"max_tasks,omitempty"`
}

// Checked per layer so the error names the file.
func validateCollaborationMaxDepth(layer string, v *int) error {
	if v != nil && *v < 0 {
		return fmt.Errorf("%s config: collaboration.max_depth: must not be negative, got %d", layer, *v)
	}
	return nil
}

// 0 is legal: no helpers.
func validateCollaborationMaxTasks(layer string, v *int) error {
	if v != nil && *v < 0 {
		return fmt.Errorf("%s config: collaboration.limits.max_tasks: must not be negative, got %d", layer, *v)
	}
	return nil
}

// UnmarshalJSON rejects null before it becomes an absent stage_context.
func (p *ProfileConfig) UnmarshalJSON(data []byte) error {
	if err := assistants.RejectNullStageContext(data, "stage_context"); err != nil {
		return err
	}
	type plain ProfileConfig
	return json.Unmarshal(data, (*plain)(p))
}
