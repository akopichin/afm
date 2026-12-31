package flow

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/contracts/skills"
	"gopkg.in/yaml.v3"
)

// AgentType defines which built-in agents a stage uses.
type AgentType string

const (
	AgentPlanning       AgentType = "planning"
	AgentImplementation AgentType = "implementation"
	AgentReview         AgentType = "review"
	// AgentAuto: стадия идёт автономным агентом без supervisor и фолбэка; должен быть единственным.
	AgentAuto AgentType = "auto"
)

// Artifact describes a file a stage produces for others.
type Artifact struct {
	Name        string `yaml:"name"`
	Path        string `yaml:"path"`
	Description string `yaml:"description,omitempty"`
	Inline      *bool  `yaml:"inline,omitempty"`
}

// IsInline defaults to true when Inline is nil.
func (a Artifact) IsInline() bool {
	return a.Inline == nil || *a.Inline
}

// Input is a consumed artifact, parsed from "stage.artifact" or {ref, optional}.
type Input struct {
	Ref      string `yaml:"ref"`
	Optional bool   `yaml:"optional,omitempty"`
}

// UnmarshalYAML accepts a string or an object.
func (inp *Input) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		inp.Ref = value.Value
		return nil
	}
	type plain Input
	return value.Decode((*plain)(inp))
}

// Reflect: отражение стадии для agent-памяти; Mode r, w или rw (по умолчанию rw).
type Reflect struct {
	File string `yaml:"file"`
	Mode string `yaml:"mode,omitempty"`
}

const (
	ReflectModeR  = "r"
	ReflectModeW  = "w"
	ReflectModeRW = "rw"
)

// CanRead reports whether the mode allows reading.
func (r *Reflect) CanRead() bool {
	return r.Mode == ReflectModeR || r.Mode == ReflectModeRW
}

// CanWrite reports whether the mode allows writing.
func (r *Reflect) CanWrite() bool {
	return r.Mode == ReflectModeW || r.Mode == ReflectModeRW
}

// Button: пункт кебаб-меню; Label это подпись и ключ, Prompt идёт агенту через Revise.
type Button struct {
	Label  string
	Prompt string
}

// Buttons сохраняет порядок из YAML: map тасовала бы меню.
type Buttons []Button

// UnmarshalYAML читает mapping label: prompt с сохранением порядка.
func (b *Buttons) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return errors.New("buttons must be a mapping of label: prompt")
	}
	out := make(Buttons, 0, len(value.Content)/2)
	for i := 0; i+1 < len(value.Content); i += 2 {
		out = append(out, Button{
			Label:  value.Content[i].Value,
			Prompt: value.Content[i+1].Value,
		})
	}
	*b = out
	return nil
}

// Prompt возвращает prompt кнопки или "".
func (b Buttons) Prompt(label string) string {
	for _, btn := range b {
		if btn.Label == label {
			return btn.Prompt
		}
	}
	return ""
}

// Labels: подписи в порядке объявления.
func (b Buttons) Labels() []string {
	out := make([]string, len(b))
	for i, btn := range b {
		out[i] = btn.Label
	}
	return out
}

// Stage is a single stage of a flow.
type Stage struct {
	ID          string      `yaml:"id,omitempty"` // empty only in a template
	Name        string      `yaml:"name"`
	Description string      `yaml:"description,omitempty"`
	Agents      []AgentType `yaml:"agents,omitempty,flow"`
	// Skills the agent must load before work; a name or a list, exact repeats dropped.
	Skills skills.Names `yaml:"skills,omitempty,flow"`
	// SkillsDir wins over the flow's and config's.
	SkillsDir skills.Dir `yaml:"skills_dir,omitempty"`
	DependsOn []string   `yaml:"depends_on,omitempty,flow"`
	// Budget limits the stage's spend, helpers included; nil means none.
	Budget *budget.Spec `yaml:"budget,omitempty" json:",omitempty"`
	// EagerPlanning starts planning without waiting for depends_on.
	EagerPlanning bool `yaml:"eager_planning,omitempty"`
	// Plan is an existing plan file; if set, planning is skipped.
	Plan string `yaml:"plan,omitempty"`
	// Command overrides the client command for this stage.
	Command string `yaml:"command,omitempty"`
	// MaxParallel limits concurrent stages with the same command.
	MaxParallel int        `yaml:"max_parallel,omitempty"`
	Artifacts   []Artifact `yaml:"artifacts,omitempty"`
	Inputs      []Input    `yaml:"inputs,omitempty"`
	Interactive bool       `yaml:"interactive,omitempty"`
	// шаги проверки, выполняемые в проекте после заявленного завершения стадии
	Verify        VerifySpec         `yaml:"verify,omitempty"`
	PreCompletion *PreCompletionSpec `yaml:"pre_completion,omitempty" json:",omitempty"`
	// Prompt is an instruction delivered after the <stage> block.
	Prompt string `yaml:"prompt,omitempty"`
	// Script makes a script-only stage: no agent, no planning or approval.
	Script        string        `yaml:"script,omitempty"`
	ScriptTimeout time.Duration `yaml:"script_timeout,omitempty"`
	// ScriptBefore/ScriptAfter run around the stage's main content, on any stage type.
	ScriptBefore        string        `yaml:"script_before,omitempty"`
	ScriptBeforeTimeout time.Duration `yaml:"script_before_timeout,omitempty"`
	ScriptAfter         string        `yaml:"script_after,omitempty"`
	ScriptAfterTimeout  time.Duration `yaml:"script_after_timeout,omitempty"`
	// AutoApprove approves a ready plan regardless of dashboard or --require-approval.
	AutoApprove bool `yaml:"auto_approve,omitempty"`
	// AutoRun false pauses the stage on first activation (PausedFrom=pending) until Continue.
	AutoRun *bool `yaml:"auto_run,omitempty"`
	// Buttons: label to prompt, delivered to the live agent via Revise.
	Buttons Buttons `yaml:"buttons,omitempty"`
	// nil отключает reflect
	Reflect *Reflect `yaml:"reflect,omitempty"`
	// переопределяет memory.memory_use для стадии; nil наследует
	MemoryUse *bool `yaml:"memory_use,omitempty"`
	// Hooks of this stage; flow events are rejected.
	Hooks []lifecyclehooks.Hook `yaml:"hooks,omitempty"`
	// false opts the stage out of the afm_chrome MCP; nil inherits.
	Browser *bool `yaml:"browser,omitempty"`
	// Assistants are helper profiles auto-attached at the start of the execution phase.
	Assistants StageAssistants `yaml:"assistants,omitempty"`
	// StagesFrom makes an insertion point: "<stage id>/<file>" is the plan of stages added here.
	StagesFrom string `yaml:"stages_from,omitempty" json:",omitempty"`
	// 0 means DefaultMaxStages
	MaxStages int `yaml:"max_stages,omitempty" json:",omitempty"`
	// Task is set by a stage plan; no flow file can set it.
	Task string `yaml:"-" json:",omitempty"`
	// Template is the source template; no flow file can set it.
	Template string `yaml:"-" json:",omitempty"`
}

func isBuiltIn(a AgentType) bool {
	return a == AgentPlanning || a == AgentImplementation || a == AgentReview
}

// HasAgent reports the agent type; custom agents count as implementation.
func (s *Stage) HasAgent(a AgentType) bool {
	if s.IsAuto() {
		return false
	}
	for _, ag := range s.Agents {
		if ag == a {
			return true
		}
	}
	if a == AgentImplementation {
		for _, ag := range s.Agents {
			if !isBuiltIn(ag) {
				return true
			}
		}
	}
	return false
}

// ImplAgent: a custom agent wins over AgentImplementation.
func (s *Stage) ImplAgent() AgentType {
	if s.IsAuto() {
		return AgentImplementation // auto не исполняется как implementation-команда
	}
	for _, ag := range s.Agents {
		if !isBuiltIn(ag) {
			return ag
		}
	}
	return AgentImplementation
}

// NeedsPlanning reports whether planning will run.
func (s *Stage) NeedsPlanning() bool {
	return s.Plan == "" && s.HasAgent(AgentPlanning)
}

// IsAuto: agents: [auto].
func (s *Stage) IsAuto() bool {
	return len(s.Agents) == 1 && s.Agents[0] == AgentAuto
}

// IsScript reports a script-only stage.
func (s *Stage) IsScript() bool {
	return s.Script != ""
}

// RunsNoAgent: a script or an insertion point.
func (s *Stage) RunsNoAgent() bool {
	return s.IsScript() || s.IsInsertionPoint()
}

// IsExecutionStage is false for planning-only stages, which never declare completion (verify, assistants).
func (s *Stage) IsExecutionStage() bool {
	return s.HasAgent(AgentImplementation) || s.HasAgent(AgentReview) || s.IsAuto()
}

// AutoRunDisabled: auto_run explicitly false.
func (s Stage) AutoRunDisabled() bool {
	return s.AutoRun != nil && !*s.AutoRun
}

// BrowserDisabled: browser: false; nil inherits.
func (s Stage) BrowserDisabled() bool {
	return s.Browser != nil && !*s.Browser
}

// MemoryConfig: agent-память флоу; непустой Path включает фичу.
type MemoryConfig struct {
	// директория памяти относительно root_dir
	Path string `yaml:"path,omitempty"`
	// режим глобального memory.md: r, w, rw; "" даёт rw
	Mode string `yaml:"mode,omitempty"`
	// только чтение памяти стадиями; запись управляется Reflect и Mode
	MemoryUse bool `yaml:"memory_use,omitempty"`
	// максимум паттернов на файл; 0 даёт 25
	MaxRules int `yaml:"max_rules,omitempty"`
	// коммитить изменения памяти в git
	Commit bool `yaml:"commit,omitempty"`
}

// CanReadProject: memory.md may be injected (Mode r or rw).
func (c MemoryConfig) CanReadProject() bool {
	return c.Mode == ReflectModeR || c.Mode == ReflectModeRW
}

// CanWriteProject: the end-of-run pass may write memory.md (Mode w or rw).
func (c MemoryConfig) CanWriteProject() bool {
	return c.Mode == ReflectModeW || c.Mode == ReflectModeRW
}

// UseFor: the stage override if set, else the global MemoryUse.
func (c MemoryConfig) UseFor(stageMemoryUse *bool) bool {
	if stageMemoryUse != nil {
		return *stageMemoryUse
	}
	return c.MemoryUse
}

// Flow is a parsed flow YAML file.
type Flow struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	// Prompt is added to the system prompt of every stage and phase.
	Prompt      string `yaml:"prompt,omitempty"`
	MaxParallel int    `yaml:"max_parallel,omitempty"`
	// limit of stages working at once in the run; 0 means none
	MaxParallelTotal int `yaml:"max_parallel_total,omitempty" json:",omitempty"`
	// tells a written 0, which lifts the config limit, from an absent key
	writesTotalLimit bool
	// RootDir is where agents run; without it they inherit afm's CWD and resolve project paths in the wrong root.
	RootDir string       `yaml:"root_dir,omitempty"`
	Memory  MemoryConfig `yaml:"memory,omitempty"`
	// extra skill library of stages and members without their own
	SkillsDir skills.Dir `yaml:"skills_dir,omitempty"`
	// flow-layer hooks, receiving events of all stages
	Hooks []lifecyclehooks.Hook `yaml:"hooks,omitempty"`
	// Overrides config/env for the side agent, highest precedence; nil defers.
	SideAgent *bool `yaml:"side_agent,omitempty"`
	// Overrides env/config for git worktrees, highest precedence; nil defers.
	Worktrees *bool `yaml:"worktrees,omitempty"`
	// Collaboration overrides delegation depth and mode only: enabling is deployment-wide, not per flow.
	Collaboration *FlowCollaboration `yaml:"collaboration,omitempty"`
	// Team declares run agents created before stages start; needs collaboration.
	Team Team `yaml:"team,omitempty"`
	// Repeat restarts the flow in a new run after each successful pass.
	Repeat RepeatConfig `yaml:"repeat,omitempty"`
	// nil means no limit
	Budget *budget.Spec `yaml:"budget,omitempty" json:",omitempty"`
	// Templates are stages by name for insertion point plans.
	Templates map[string]Stage `yaml:"templates,omitempty" json:",omitempty"`
	Stages    []Stage          `yaml:"stages"`
}

const defaultRepeatKeepRuns = 2

// RepeatConfig is "repeat"; a missing key or false leaves it disabled, true or a mapping enables it.
type RepeatConfig struct {
	Enabled bool
	// 0 means no limit
	MaxCycles int
	// successful runs of this process kept on disk; 0 keeps all
	KeepRuns int
}

// UnmarshalYAML takes a bool or {max_cycles, keep_runs}; keys are explicit since yaml.v3 ignores unknown ones.
// keep_runs defaults only when enabled, so explicit 0 needs no pointer. Null never gets here (rejectNullKey).
func (c *RepeatConfig) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		// yaml.v3 also reads "yes", "on", "Y" as bool; the schema allows only true/false
		var enabled bool
		if value.ShortTag() != "!!bool" || value.Decode(&enabled) != nil {
			return errRepeatInvalid
		}
		if enabled {
			*c = RepeatConfig{Enabled: true, KeepRuns: defaultRepeatKeepRuns}
		}
		return nil
	case yaml.MappingNode:
		*c = RepeatConfig{Enabled: true, KeepRuns: defaultRepeatKeepRuns}
		return c.unmarshalMapping(value)
	default:
		return errRepeatInvalid
	}
}

func (c *RepeatConfig) unmarshalMapping(value *yaml.Node) error {
	for i := 0; i+1 < len(value.Content); i += 2 {
		key := value.Content[i].Value
		var dst *int
		switch key {
		case "max_cycles":
			dst = &c.MaxCycles
		case "keep_runs":
			dst = &c.KeepRuns
		default:
			return fmt.Errorf("repeat: unknown field %q", key)
		}
		n, err := decodeInteger(value.Content[i+1])
		if err != nil {
			return fmt.Errorf("repeat.%s: %w", key, err)
		}
		*dst = n
	}
	return nil
}

// all smaller integers are exact in float64
const maxExactFloatInt = 1 << 53

// Accepts 3, 3.0, 3e0 like JSON Schema integer; yaml.v3 would truncate 1.5 to 1.
func decodeInteger(node *yaml.Node) (int, error) {
	switch node.ShortTag() {
	case yamlIntTag:
		var n int
		if err := node.Decode(&n); err != nil {
			return 0, err
		}
		return n, nil
	case "!!float":
		var f float64
		if err := node.Decode(&f); err == nil && f == math.Trunc(f) && math.Abs(f) <= maxExactFloatInt {
			return int(f), nil
		}
	default:
	}
	return 0, fmt.Errorf("expected an integer, got %q", node.Value)
}

func (c RepeatConfig) validate() error {
	if c.MaxCycles < 0 {
		return fmt.Errorf("repeat.max_cycles: must not be negative, got %d", c.MaxCycles)
	}
	if c.KeepRuns < 0 {
		return fmt.Errorf("repeat.keep_runs: must not be negative, got %d", c.KeepRuns)
	}
	return nil
}

var errRepeatInvalid = errors.New("repeat must be true, false, or an object with max_cycles and keep_runs")

// FlowCollaboration overrides max_depth and mode per flow; mode also decides Board availability.
type FlowCollaboration struct {
	MaxDepth *int
	// nil defers to config
	Mode *assistants.CollaborationMode
}

// Only max_depth and mode are accepted; "enabled" is rejected, not silently ignored.
func (c *FlowCollaboration) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return errors.New("collaboration: expected an object")
	}
	for i := 0; i+1 < len(value.Content); i += 2 {
		key := value.Content[i].Value
		val := value.Content[i+1]
		switch key {
		case "max_depth":
			var v int
			if err := val.Decode(&v); err != nil {
				return fmt.Errorf("collaboration.max_depth: %w", err)
			}
			if v < 0 {
				return fmt.Errorf("collaboration.max_depth: must not be negative, got %d", v)
			}
			c.MaxDepth = &v
		case keyMode:
			mode, err := assistants.ParseCollaborationModeNode(val)
			if err != nil {
				return err
			}
			c.Mode = &mode
		case "enabled":
			return errors.New(`collaboration: unknown field "enabled" — there is no per-flow enable; turn the feature on/off via config.yaml's collaboration.enabled or AFM_COLLABORATION`)
		default:
			return fmt.Errorf("collaboration: unknown field %q", key)
		}
	}
	return nil
}

// MemoryEnabled: agent-память включена.
func (f *Flow) MemoryEnabled() bool { return f.Memory.Path != "" }

// ParseFile reads and validates a flow file.
func ParseFile(path string) (*Flow, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read flow file: %w", err)
	}
	return Parse(data, path)
}

// Parse is ParseFile for data; path names it in warnings.
func Parse(data []byte, path string) (*Flow, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse yaml: %w", err)
	}
	var f Flow
	if len(root.Content) > 0 {
		if err := root.Decode(&f); err != nil {
			return nil, fmt.Errorf("parse yaml: %w", err)
		}
		if err := rejectNullKey(root.Content[0], "team", errTeamNotList); err != nil {
			return nil, err
		}
		if err := rejectNullKey(root.Content[0], "repeat", errRepeatInvalid); err != nil {
			return nil, err
		}
		if err := rejectNullKey(root.Content[0], keyTemplates, errTemplatesNotObject); err != nil {
			return nil, err
		}
		if err := rejectNullSkillKeys(root.Content[0]); err != nil {
			return nil, err
		}
		if err := rejectNullBudgetKeys(root.Content[0]); err != nil {
			return nil, err
		}
		if err := f.checkWrittenKeys(root.Content[0]); err != nil {
			return nil, err
		}
	}
	if err := f.validate(); err != nil {
		return nil, err
	}
	if f.MemoryEnabled() {
		if f.Memory.MaxRules == 0 {
			f.Memory.MaxRules = 25
		}
		if f.Memory.Mode == "" {
			f.Memory.Mode = ReflectModeRW
		}
	}
	for i := range f.Stages {
		f.Stages[i].applyDefaults()
	}
	for name, t := range f.Templates {
		t.applyDefaults()
		f.Templates[name] = t
	}
	warnDeprecatedSupervisorFields(data, path)
	warnMemorySettingsWithoutPath(data, path)
	warnUnusedTemplates(&f, path)
	return &f, nil
}

// yaml.v3 would treat a bare "skills:" / "skills_dir:" as absent.
func rejectNullSkillKeys(doc *yaml.Node) error {
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	if err := skills.RejectNullKeys(doc, keySkillsDir); err != nil {
		return err
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value != keyStages || doc.Content[i+1].Kind != yaml.SequenceNode {
			continue
		}
		for _, stage := range doc.Content[i+1].Content {
			if err := skills.RejectNullKeys(stage, keySkills, keySkillsDir); err != nil {
				return fmt.Errorf("stage: %w", err)
			}
		}
	}
	return nil
}

const (
	yamlNullTag = "!!null"
	keyStages   = "stages"
)

// yaml.v3 would treat a bare "budget:" as absent.
func rejectNullBudgetKeys(doc *yaml.Node) error {
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	if err := rejectNullBudget(doc); err != nil {
		return err
	}
	stages, set, err := budget.EffectiveYAMLValue(doc, keyStages)
	if err != nil {
		return err
	}
	list := resolveAlias(&stages)
	if !set || list.Kind != yaml.SequenceNode {
		return nil
	}
	for _, stage := range list.Content {
		if err := rejectNullBudget(stage); err != nil {
			return fmt.Errorf("stage: %w", err)
		}
	}
	return nil
}

// Checks the decoded value, so a null behind an alias, tag or << counts and a direct key still overrides.
func rejectNullBudget(mapping *yaml.Node) error {
	value, set, err := budget.EffectiveYAMLValue(mapping, keyBudget)
	if err != nil {
		return err
	}
	if set && value.ShortTag() == yamlNullTag {
		return errBudgetNull
	}
	return nil
}

// parseBudget errors on null, which cannot be told from absent.
func parseBudget(value *yaml.Node) (*budget.Spec, error) {
	if resolveAlias(value).ShortTag() == yamlNullTag {
		return nil, errBudgetNull
	}
	var spec budget.Spec
	if err := value.Decode(&spec); err != nil {
		return nil, err
	}
	return &spec, nil
}

// pointers tell "key present" from a zero value
type memorySettingsProbe struct {
	Path      *string `yaml:"path"`
	Mode      *string `yaml:"mode"`
	MemoryUse *bool   `yaml:"memory_use"`
	MaxRules  *int    `yaml:"max_rules"`
	Commit    *bool   `yaml:"commit"`
}

// warns about memory.* settings without memory.path
func warnMemorySettingsWithoutPath(data []byte, path string) {
	var probe struct {
		Memory *memorySettingsProbe `yaml:"memory"`
	}
	if err := yaml.Unmarshal(data, &probe); err != nil {
		return
	}
	m := probe.Memory
	if m == nil || (m.Path != nil && *m.Path != "") {
		return
	}
	var set []string
	if m.Mode != nil {
		set = append(set, "mode")
	}
	if m.MemoryUse != nil {
		set = append(set, "memory_use")
	}
	if m.MaxRules != nil {
		set = append(set, "max_rules")
	}
	if m.Commit != nil {
		set = append(set, "commit")
	}
	if len(set) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "WARN: %s: memory.%s set without memory.path — agent memory is disabled and these settings are ignored (set memory.path to enable)\n", path, strings.Join(set, ", memory."))
}

// removed per-stage LLM-supervisor keys
type deprecatedSupervisorStageProbe struct {
	ID               string  `yaml:"id"`
	Supervisor       *bool   `yaml:"supervisor"`
	SupervisorPrompt *string `yaml:"supervisor_prompt"`
}

// non-fatal warning about removed supervisor keys
func warnDeprecatedSupervisorFields(data []byte, path string) {
	var probe struct {
		SupervisorCommand *string                          `yaml:"supervisor_command"`
		Stages            []deprecatedSupervisorStageProbe `yaml:"stages"`
	}
	if err := yaml.Unmarshal(data, &probe); err != nil {
		return
	}
	if probe.SupervisorCommand != nil {
		fmt.Fprintf(os.Stderr, "WARN: %s: flow-level \"supervisor_command\" is no longer supported and is ignored (the LLM supervisor was removed; use \"agents: [auto]\" for autonomous stages)\n", path)
	}
	for _, s := range probe.Stages {
		if s.Supervisor != nil {
			fmt.Fprintf(os.Stderr, "WARN: %s: stage %q: \"supervisor\" is no longer supported and is ignored (use \"agents: [auto]\" for autonomous stages)\n", path, s.ID)
		}
		if s.SupervisorPrompt != nil {
			fmt.Fprintf(os.Stderr, "WARN: %s: stage %q: \"supervisor_prompt\" is no longer supported and is ignored\n", path, s.ID)
		}
	}
}

const defaultScriptTimeout = 5 * time.Minute

// fills script timeouts and the reflect mode
func (s *Stage) applyDefaults() {
	if s.Script != "" && s.ScriptTimeout == 0 {
		s.ScriptTimeout = defaultScriptTimeout
	}
	if s.ScriptBefore != "" && s.ScriptBeforeTimeout == 0 {
		s.ScriptBeforeTimeout = defaultScriptTimeout
	}
	if s.ScriptAfter != "" && s.ScriptAfterTimeout == 0 {
		s.ScriptAfterTimeout = defaultScriptTimeout
	}
	if s.Reflect != nil && s.Reflect.Mode == "" {
		s.Reflect.Mode = ReflectModeRW
	}
}

// StageIDSafe is the single charset check of stage ids, also for added stages: the id goes into paths,
// the browser session URL and the Chrome profile name.
func StageIDSafe(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func (f *Flow) validate() error {
	ids := make(map[string]bool, len(f.Stages))
	// case-insensitive filesystems would share Chrome profiles; dependencies stay case-sensitive
	folded := make(map[string]string, len(f.Stages))
	for _, s := range f.Stages {
		if ids[s.ID] {
			return fmt.Errorf("duplicate stage id: %q", s.ID)
		}
		ids[s.ID] = true
		fold := strings.ToLower(s.ID)
		if prev, ok := folded[fold]; ok {
			return fmt.Errorf("stage ids %q and %q collide case-insensitively (they map to the same session/profile on a case-insensitive filesystem)", prev, s.ID)
		}
		folded[fold] = s.ID
	}

	if err := f.Team.validate(); err != nil {
		return err
	}

	if err := f.Repeat.validate(); err != nil {
		return err
	}

	for _, s := range f.Stages {
		if !StageIDSafe(s.ID) {
			return fmt.Errorf("stage %q: id must match [A-Za-z0-9._-] (non-empty, not \".\"/\"..\")", s.ID)
		}
	}

	for _, s := range f.Stages {
		for _, dep := range s.DependsOn {
			if !ids[dep] {
				return fmt.Errorf("stage %q depends_on unknown stage %q", s.ID, dep)
			}
		}
	}

	if err := f.validateInsertionPoints(); err != nil {
		return err
	}

	// templates are checked by the rules of their stages
	defs := f.Definitions()
	for _, s := range defs {
		if s.Plan == "" && !s.HasAgent(AgentPlanning) && !s.Interactive && !s.IsAuto() && !s.IsScript() && !s.IsInsertionPoint() {
			return fmt.Errorf("stage %q: must have planning agent, a plan path, or script", s.ID)
		}
	}

	for _, s := range defs {
		hasAuto := false
		for _, a := range s.Agents {
			if a == AgentAuto {
				hasAuto = true
				break
			}
		}
		if !hasAuto {
			continue
		}
		if len(s.Agents) != 1 {
			return fmt.Errorf("stage %q: \"auto\" must be the only agent", s.ID)
		}
	}

	for _, s := range defs {
		if !s.IsScript() {
			continue
		}
		if len(s.Agents) > 0 {
			return fmt.Errorf("stage %q: \"script\" cannot be combined with agents", s.ID)
		}
		if s.Command != "" {
			return fmt.Errorf("stage %q: \"script\" cannot be combined with command", s.ID)
		}
		if s.Interactive {
			return fmt.Errorf("stage %q: \"script\" cannot be combined with interactive", s.ID)
		}
		if s.Plan != "" {
			return fmt.Errorf("stage %q: \"script\" cannot be combined with plan", s.ID)
		}
		if !s.Verify.IsEmpty() {
			return fmt.Errorf("stage %q: \"script\" cannot be combined with verify", s.ID)
		}
	}

	// planning-only стадия не заявляет о завершении, проверять нечего
	for _, s := range defs {
		if s.PreCompletion != nil {
			if !s.IsExecutionStage() {
				return fmt.Errorf("stage %q: pre_completion requires an execution stage", s.ID)
			}
			if s.PreCompletion.CorrectionLimit() < 0 {
				return fmt.Errorf("stage %q: pre_completion.max_failures must be non-negative", s.ID)
			}
		}
		if s.Verify.IsEmpty() {
			continue
		}
		if err := s.Verify.validate(s.ID); err != nil {
			return err
		}
		if !s.IsExecutionStage() {
			return fmt.Errorf("stage %q: verify requires an execution stage (planning-only stage cannot have verify)", s.ID)
		}
	}

	for _, s := range defs {
		if len(s.Buttons) == 0 {
			continue
		}
		if s.IsScript() {
			return fmt.Errorf("stage %q: \"buttons\" cannot be combined with script", s.ID)
		}
		seen := make(map[string]bool, len(s.Buttons))
		for _, btn := range s.Buttons {
			if btn.Label == "" {
				return fmt.Errorf("stage %q: button label cannot be empty", s.ID)
			}
			if btn.Prompt == "" {
				return fmt.Errorf("stage %q: button %q has empty prompt", s.ID, btn.Label)
			}
			if seen[btn.Label] {
				return fmt.Errorf("stage %q: duplicate button label %q", s.ID, btn.Label)
			}
			seen[btn.Label] = true
		}
	}

	for _, s := range defs {
		if len(s.Assistants) == 0 {
			continue
		}
		if s.IsScript() {
			return fmt.Errorf("stage %q: \"assistants\" cannot be combined with script", s.ID)
		}
		// a planning-only stage would pass but never attach its assistants
		if !s.IsExecutionStage() {
			return fmt.Errorf("stage %q: assistants requires an execution stage (planning-only stage would never attach them)", s.ID)
		}
		seen := make(map[string]bool, len(s.Assistants))
		for i, a := range s.Assistants {
			if err := a.validate(); err != nil {
				return stageAssistantError(s.ID, i, a.Profile, err)
			}
			if seen[a.Profile] {
				return fmt.Errorf("stage %q: duplicate assistant profile %q", s.ID, a.Profile)
			}
			seen[a.Profile] = true
		}
	}

	if err := detectCycles(f.Stages); err != nil {
		return err
	}

	artifactIndex := make(map[string]map[string]bool, len(f.Stages))
	for _, s := range defs {
		names := make(map[string]bool, len(s.Artifacts))
		for _, a := range s.Artifacts {
			if names[a.Name] {
				return fmt.Errorf("stage %q: duplicate artifact name %q", s.ID, a.Name)
			}
			names[a.Name] = true
		}
		artifactIndex[s.ID] = names
	}

	for _, s := range f.Stages {
		depsSet := make(map[string]bool, len(s.DependsOn))
		for _, d := range s.DependsOn {
			depsSet[d] = true
		}

		for _, inp := range s.Inputs {
			parts := strings.SplitN(inp.Ref, ".", 2)
			if len(parts) != 2 {
				return fmt.Errorf("stage %q: invalid input ref %q (expected stage.artifact)", s.ID, inp.Ref)
			}
			stageID, artName := parts[0], parts[1]

			if !ids[stageID] {
				return fmt.Errorf("stage %q: input ref %q references unknown stage %q", s.ID, inp.Ref, stageID)
			}
			if !depsSet[stageID] {
				return fmt.Errorf("stage %q: input ref %q references stage %q which is not in depends_on", s.ID, inp.Ref, stageID)
			}
			if f.isInsertionPoint(stageID) {
				return fmt.Errorf("stage %q: input ref %q references insertion point %q, which has no artifacts", s.ID, inp.Ref, stageID)
			}
			arts, ok := artifactIndex[stageID]
			if !ok || !arts[artName] {
				return fmt.Errorf("stage %q: input ref %q references unknown artifact %q in stage %q", s.ID, inp.Ref, artName, stageID)
			}
		}
	}

	if f.Memory.Mode != "" && f.Memory.Mode != ReflectModeR && f.Memory.Mode != ReflectModeW && f.Memory.Mode != ReflectModeRW {
		return errors.New("memory.mode must be r, w, or rw")
	}

	if f.Memory.MaxRules < 0 {
		return errors.New("memory.max_rules must be >= 0")
	}

	for _, s := range defs {
		if s.Reflect == nil {
			continue
		}
		if !f.MemoryEnabled() {
			return fmt.Errorf("stage %q: reflect requires memory.path", s.ID)
		}
		if s.Reflect.File == "" {
			return fmt.Errorf("stage %q: reflect.file is required", s.ID)
		}
		// no ".." or absolute path: it is joined onto memory.path
		if !filepath.IsLocal(s.Reflect.File) {
			return fmt.Errorf("stage %q: reflect.file %q must be a local relative path (no .. or absolute)", s.ID, s.Reflect.File)
		}
		// Clean catches the "./" alias of the project memory file
		if filepath.Clean(s.Reflect.File) == "memory.md" {
			return fmt.Errorf("stage %q: reflect.file must not be memory.md (collides with the project memory file)", s.ID)
		}
		if s.Reflect.Mode != "" && s.Reflect.Mode != ReflectModeR && s.Reflect.Mode != ReflectModeW && s.Reflect.Mode != ReflectModeRW {
			return fmt.Errorf("stage %q: reflect.mode must be r, w, or rw", s.ID)
		}
	}

	if err := lifecyclehooks.ValidateLayer(f.Hooks, false); err != nil {
		return fmt.Errorf("hooks: %w", err)
	}
	stageHookIDs := map[string]string{} // hook id к первому объявившему stage id
	for _, s := range defs {
		if err := lifecyclehooks.ValidateLayer(s.Hooks, true); err != nil {
			return fmt.Errorf("stage %q: %w", s.ID, err)
		}
		for _, h := range s.Hooks {
			if other, dup := stageHookIDs[h.ID]; dup {
				return fmt.Errorf("stage %q: hooks: duplicate hook id %q across stages (already used by stage %q)", s.ID, h.ID, other)
			}
			stageHookIDs[h.ID] = s.ID
		}
	}

	return nil
}

func detectCycles(stages []Stage) error {
	ids := make([]string, len(stages))
	deps := make(map[string][]string, len(stages))
	for i, s := range stages {
		ids[i] = s.ID
		deps[s.ID] = s.DependsOn
	}
	if found := cycles(ids, deps); len(found) > 0 {
		return fmt.Errorf("cycle detected involving stage %q", found[0])
	}
	return nil
}

// returns the ids where the walk came back to itself, at least one per cycle
func cycles(ids []string, deps map[string][]string) []string {
	const (
		white   = 0
		gray    = 1
		inCycle = 2
		black   = 3
	)
	color := make(map[string]int, len(ids))
	var found []string
	var visit func(id string)
	visit = func(id string) {
		if color[id] == gray {
			color[id] = inCycle
			found = append(found, id)
		}
		if color[id] != white {
			return
		}
		color[id] = gray
		for _, dep := range deps[id] {
			visit(dep)
		}
		color[id] = black
	}
	for _, id := range ids {
		visit(id)
	}
	return found
}
