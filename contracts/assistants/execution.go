package assistants

import (
	"errors"
	"slices"
)

// CommandSource says where a task's command came from.
type CommandSource string

const (
	CommandSourceProfile CommandSource = "profile"
	CommandSourceStage   CommandSource = "stage"
	CommandSourceClient  CommandSource = "client"
	CommandSourceParent  CommandSource = "parent"
)

// ExecutionBinding is fixed in task_created, so retry, pause and restart reuse it; no secrets or generated paths.
type ExecutionBinding struct {
	Source CommandSource `json:"source"`
	// allowlisted client.extra_args, only for the client source and children inheriting them
	ExtraArgs      []string       `json:"extra_args,omitempty"`
	Reasoning      string         `json:"reasoning,omitempty"`
	RuntimeContext RuntimeContext `json:"runtime_context,omitempty"`
	// Digest of the command's recipe in an autoShim container; a change means the alias names another model or account.
	RecipeIdentity string `json:"recipe_identity,omitempty"`
}

// Clone returns a copy; nil stays nil.
func (b *ExecutionBinding) Clone() *ExecutionBinding {
	if b == nil {
		return nil
	}
	c := *b
	c.ExtraArgs = slices.Clone(b.ExtraArgs)
	return &c
}

// Execution is a task's resolved command and how it runs.
type Execution struct {
	Command string
	Binding ExecutionBinding
}

// ExecutionInputs are the executors a new task can inherit.
type ExecutionInputs struct {
	// "" for a stage without one and for a run agent
	StageCommand string
	// client.command and the allowlisted model arguments of client.extra_args
	ClientCommand   string
	ClientModelArgs []string
	ClientReasoning string
	// nil for a top-level task
	Parent *Execution
	// nil means isolated
	RuntimeContext *RuntimeContext
	// nil means "" for every command
	RecipeIdentity func(command string) string
}

// ErrNoExecutor rejects the task rather than fall back to a command nobody chose.
var ErrNoExecutor = errors.New("no executor command: the profile, its stage and client.command name none")

// ResolveExecution prefers profile, parent, stage, then client command. Only an inherited executor keeps
// reasoning, only the client's its model args; a child copies the parent's recipe identity.
func ResolveExecution(profile Profile, in ExecutionInputs) (Execution, error) {
	exec := Execution{Binding: ExecutionBinding{RuntimeContext: ResolveRuntimeContext(profile.RuntimeContext, in.RuntimeContext)}}
	switch {
	case profile.Command != "":
		exec.Command = profile.Command
		exec.Binding.Source = CommandSourceProfile
	case in.Parent != nil:
		exec.Command = in.Parent.Command
		exec.Binding.Source = CommandSourceParent
		exec.Binding.ExtraArgs = slices.Clone(in.Parent.Binding.ExtraArgs)
		exec.Binding.Reasoning = in.Parent.Binding.Reasoning
		exec.Binding.RecipeIdentity = in.Parent.Binding.RecipeIdentity
	case in.StageCommand != "":
		exec.Command = in.StageCommand
		exec.Binding.Source = CommandSourceStage
		exec.Binding.Reasoning = in.ClientReasoning
	default:
		exec.Command = in.ClientCommand
		exec.Binding.Source = CommandSourceClient
		exec.Binding.ExtraArgs = slices.Clone(in.ClientModelArgs)
		exec.Binding.Reasoning = in.ClientReasoning
	}
	if exec.Command == "" {
		return Execution{}, ErrNoExecutor
	}
	if exec.Binding.Source != CommandSourceParent && in.RecipeIdentity != nil {
		exec.Binding.RecipeIdentity = in.RecipeIdentity(exec.Command)
	}
	return exec, nil
}
