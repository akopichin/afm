package flow

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/agentcomm"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/skills"
)

const (
	keyLoop       = "loop"
	keyBudget     = "budget"
	keyLoopEvery  = "every"
	keyLoopPrompt = "prompt"
)

// StageAssistant is a helper auto-attached at execution start; empty Mode/Trigger get Attach's defaults.
type StageAssistant struct {
	Profile     string             `yaml:"profile"`
	Title       string             `yaml:"title,omitempty"`
	Instruction string             `yaml:"instruction,omitempty"`
	Mode        assistants.Mode    `yaml:"mode,omitempty"`
	Trigger     assistants.Trigger `yaml:"trigger,omitempty"`
	// Skills are loaded by the helper; SkillsDir overrides the flow's library. The stage's skills are not inherited.
	Skills    skills.Names `yaml:"skills,omitempty"`
	SkillsDir skills.Dir   `yaml:"skills_dir,omitempty"`
	// nil means no loop; needs trigger on_message
	Loop *StageAssistantLoop `yaml:"loop,omitempty"`
	// nil means no own limit
	Budget *budget.Spec `yaml:"budget,omitempty" json:",omitempty"`
	// First malformed field, reported by validate: decoding may not know the profile yet.
	decodeErr error
}

// Every stays a string so the file round-trips with the author's spelling.
type StageAssistantLoop struct {
	Every  string `yaml:"every"`
	Prompt string `yaml:"prompt"`
}

// Interval is the one parser shared by validation and engine.
func (l StageAssistantLoop) Interval() (time.Duration, error) {
	return time.ParseDuration(l.Every)
}

// StageAssistants is parsed from a profile name, an object, or a mixed list.
type StageAssistants []StageAssistant

// UnmarshalYAML accepts a name, an object, or a list of either.
func (a *StageAssistants) UnmarshalYAML(value *yaml.Node) error {
	parsed, err := parseStageAssistantsNode(value)
	if err != nil {
		return err
	}
	*a = parsed
	return nil
}

func parseStageAssistantsNode(value *yaml.Node) (StageAssistants, error) {
	value = resolveAlias(value)
	switch value.Kind {
	case yaml.ScalarNode:
		name, err := decodeProfileName(value)
		if err != nil {
			return nil, err
		}
		return StageAssistants{{Profile: name}}, nil
	case yaml.MappingNode:
		var one StageAssistant
		one.unmarshalMapping(value)
		return StageAssistants{one}, nil
	case yaml.SequenceNode:
		out := make(StageAssistants, 0, len(value.Content))
		for _, item := range value.Content {
			item = resolveAlias(item)
			switch item.Kind {
			case yaml.ScalarNode:
				name, err := decodeProfileName(item)
				if err != nil {
					return nil, err
				}
				out = append(out, StageAssistant{Profile: name})
			case yaml.MappingNode:
				var one StageAssistant
				one.unmarshalMapping(item)
				out = append(out, one)
			default:
				return nil, errors.New("assistants: list items must be a profile name or an object")
			}
		}
		return out, nil
	default:
		return nil, errors.New("assistants must be a profile name, an object, or a list of them")
	}
}

// so aliased values pass the same checks; one step is enough
func resolveAlias(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}

// explicit string tag only, so `42` or `true` is rejected, not stringified
func decodeProfileName(value *yaml.Node) (string, error) {
	if value.Tag != yamlStringTag {
		return "", errors.New("assistants: profile name must be a string")
	}
	return value.Value, nil
}

// Explicit key switch so a typo fails loudly; decoding continues so a later profile can name the helper.
func (a *StageAssistant) unmarshalMapping(value *yaml.Node) {
	seen := make(map[string]bool, len(value.Content)/2)
	for i := 0; i+1 < len(value.Content); i += 2 {
		var key string // as yaml.v3 decodes it: an alias key is its target, not its anchor name
		if err := value.Content[i].Decode(&key); err != nil {
			a.keepDecodeErr(fmt.Errorf("field name: %w", err))
			continue
		}
		if seen[key] {
			a.keepDecodeErr(fmt.Errorf("duplicate field %q", key))
			continue
		}
		seen[key] = true
		a.keepDecodeErr(a.decodeField(key, resolveAlias(value.Content[i+1])))
	}
}

func (a *StageAssistant) keepDecodeErr(err error) {
	if a.decodeErr == nil {
		a.decodeErr = err
	}
}

func (a *StageAssistant) decodeField(key string, val *yaml.Node) error {
	switch key {
	case keyProfile:
		if err := val.Decode(&a.Profile); err != nil {
			return fmt.Errorf("profile: %w", err)
		}
	case keyTitle:
		if err := val.Decode(&a.Title); err != nil {
			return fmt.Errorf("title: %w", err)
		}
	case keyInstruction:
		if err := val.Decode(&a.Instruction); err != nil {
			return fmt.Errorf("instruction: %w", err)
		}
	case keyMode:
		var v string
		if err := val.Decode(&v); err != nil {
			return fmt.Errorf("mode: %w", err)
		}
		a.Mode = assistants.Mode(v)
	case "trigger":
		var v string
		if err := val.Decode(&v); err != nil {
			return fmt.Errorf("trigger: %w", err)
		}
		a.Trigger = assistants.Trigger(v)
	case keySkills:
		names, err := skills.ParseNames(val)
		if err != nil {
			return err
		}
		a.Skills = names
	case keySkillsDir:
		dir, err := skills.ParseDir(val)
		if err != nil {
			return err
		}
		a.SkillsDir = dir
	case keyLoop:
		loop, err := parseStageAssistantLoop(val)
		if err != nil {
			return err
		}
		a.Loop = &loop
	case keyBudget:
		spec, err := parseBudget(val)
		if err != nil {
			return fmt.Errorf("budget: %w", err)
		}
		a.Budget = spec
	default:
		return fmt.Errorf("unknown field %q; use profile, title, instruction, mode, trigger, skills, skills_dir, loop, budget", key)
	}
	return nil
}

// only an object with string every/prompt; missing values are left to validateLoop
func parseStageAssistantLoop(value *yaml.Node) (StageAssistantLoop, error) {
	var loop StageAssistantLoop
	if value.Kind != yaml.MappingNode {
		return loop, errors.New("loop must be an object with every and prompt")
	}
	seen := make(map[string]bool, len(value.Content)/2)
	for i := 0; i+1 < len(value.Content); i += 2 {
		key := value.Content[i].Value
		val := resolveAlias(value.Content[i+1])
		if seen[key] {
			return loop, fmt.Errorf("loop: duplicate field %q", key)
		}
		seen[key] = true
		var target *string
		switch key {
		case keyLoopEvery:
			target = &loop.Every
		case keyLoopPrompt:
			target = &loop.Prompt
		default:
			return loop, fmt.Errorf("loop: unknown field %q; use every, prompt", key)
		}
		if val.Kind != yaml.ScalarNode || val.Tag != yamlStringTag {
			return loop, fmt.Errorf("loop.%s must be a string", key)
		}
		*target = val.Value
	}
	return loop, nil
}

// the one error format of helper configuration: stage, index, profile
func stageAssistantError(stageID string, index int, profile string, err error) error {
	if profile == "" {
		return fmt.Errorf("stage %q: assistants[%d]: %w", stageID, index, err)
	}
	return fmt.Errorf("stage %q: assistants[%d] (profile %q): %w", stageID, index, profile, err)
}

func (a StageAssistant) validate() error {
	if a.decodeErr != nil {
		return a.decodeErr
	}
	if a.Profile == "" {
		return errors.New("profile is required")
	}
	if !a.Mode.Valid() {
		return fmt.Errorf("mode must be %q or %q%s", assistants.ModeAdvisory, assistants.ModeRequired, a.rejected(string(a.Mode)))
	}
	if !a.Trigger.Valid() {
		return fmt.Errorf("trigger must be %q, %q, %q, %q, or %q%s", assistants.TriggerOneShot, assistants.TriggerCheckpoints, assistants.TriggerPreCompletion, assistants.TriggerOnCompletion, assistants.TriggerOnMessage, a.rejected(string(a.Trigger)))
	}
	return a.validateLoop()
}

// A looping helper hides the value: a YAML alias can make any of them the loop prompt.
func (a StageAssistant) rejected(value string) string {
	if a.Loop != nil {
		return ""
	}
	return fmt.Sprintf(", got %q", value)
}

// echoes no value: the prompt may hold user text, and an alias can make every the prompt
func (a StageAssistant) validateLoop() error {
	if a.Loop == nil {
		return nil
	}
	if a.Trigger != assistants.TriggerOnMessage {
		return fmt.Errorf("loop requires trigger %q", assistants.TriggerOnMessage)
	}
	if a.Loop.Every == "" {
		return errors.New("loop.every is required")
	}
	every, err := a.Loop.Interval()
	if err != nil {
		return errors.New("loop.every is not a valid duration such as 5m or 1h30m")
	}
	if every < agentcomm.MinLoopInterval {
		return fmt.Errorf("loop.every must be at least %s", agentcomm.MinLoopInterval)
	}
	prompt := strings.TrimSpace(a.Loop.Prompt)
	if prompt == "" {
		return errors.New("loop.prompt is required")
	}
	if len(prompt) > agentcomm.MaxLoopPromptBytes {
		return fmt.Errorf("loop.prompt is %d bytes, the limit is %d", len(prompt), agentcomm.MaxLoopPromptBytes)
	}
	return nil
}
