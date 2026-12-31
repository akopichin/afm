package config

import (
	"cmp"
	"fmt"
	"path"

	"github.com/akopichin/afm/contracts/flow"
)

// read-only адаптер, названный без recipe
const codexAdapterCommand = "codex-as-claude"

// адаптер openai-agent, названный без recipe
const openAIAgentAdapterCommand = "openai-agent-as-claude"

// ResolveAgentCommand resolves recipes or host binaries; empty means ClaudeCommand, not Client.Command.
func ResolveAgentCommand(cmd string, cfg Config) (resolved string, supported bool) {
	if cmd == "" {
		return ClaudeCommand, true
	}
	if _, ok := cfg.Docker.Agents[cmd]; ok {
		return cmd, true
	}
	if cmd == ClaudeCommand {
		return cmd, true
	}
	return cmd, false
}

// VerifyCommandRejection rejects commands whose JSON verdict is unverified, before an expensive pass; "" is ok.
func VerifyCommandRejection(cmd string, cfg Config) string {
	resolved, _ := ResolveAgentCommand(cmd, cfg)
	recipe, ok := cfg.Docker.Agents[resolved]
	if !ok {
		return ""
	}
	switch recipe.Type {
	case RecipeTypeOpenAI:
		return fmt.Sprintf("recipe type %q is text-only (no tool loop, no guaranteed JSON output)", recipe.Type)
	case RecipeTypeCursor:
		return fmt.Sprintf("recipe type %q: structured verdict unverified (its JSON output has not been checked against the verify contract)", recipe.Type)
	default:
		return ""
	}
}

// IsClaudeFamilyCommand: bare claude or empty, or a recipe of type ""/claude, whatever its provider.
func (c Config) IsClaudeFamilyCommand(cmd string) bool {
	resolved, _ := ResolveAgentCommand(cmd, c)
	if recipe, ok := c.Docker.Agents[resolved]; ok {
		return recipe.Type == "" || recipe.Type == ClaudeCommand
	}
	return resolved == ClaudeCommand
}

// IsOpenAIAgentCommand reports the openai-agent adapter, by recipe or bare name.
func (c Config) IsOpenAIAgentCommand(cmd string) bool {
	resolved, _ := ResolveAgentCommand(cmd, c)
	if recipe, ok := c.Docker.Agents[resolved]; ok {
		return recipe.Type == RecipeTypeOpenAIAgent
	}
	return resolved == openAIAgentAdapterCommand
}

// IsCodexCommand reports the codex read-only adapter, by recipe or bare name.
func (c Config) IsCodexCommand(cmd string) bool {
	resolved, _ := ResolveAgentCommand(cmd, c)
	if recipe, ok := c.Docker.Agents[resolved]; ok {
		return recipe.Type == RecipeTypeCodex
	}
	return resolved == codexAdapterCommand
}

// UsageLimitProvider: ключ аккаунта, чей лимит тратит cmd. Все codex делят "codex"; recipe с auth.from это
// отдельный аккаунт (имя источника, не секрет); прочие команды ключ не делят.
func (c Config) UsageLimitProvider(cmd string) string {
	resolved, _ := ResolveAgentCommand(cmd, c)
	if recipe, ok := c.Docker.Agents[resolved]; ok {
		return path.Join(cmp.Or(recipe.Type, ClaudeCommand), recipe.Auth.accountName())
	}
	if resolved == codexAdapterCommand {
		return RecipeTypeCodex
	}
	return resolved
}

// HelperCommandRejection: почему cmd нельзя доверить read-only помощника, "" если можно. В любом контейнере
// (InContainer) граница это контейнер; на хосте гарантию даёт только codex. Молчаливого fallback нет.
// Значения те же, что у assistants.ReadonlyEnforcement, без импорта pkg/assistants.
const (
	readonlyEnforcementOS   = "os"
	readonlyEnforcementNone = "none"
)

func HelperCommandRejection(cmd string, cfg Config) string {
	if InContainer() {
		return ""
	}
	if cfg.IsCodexCommand(cmd) {
		return ""
	}
	return fmt.Sprintf("no verifiable read-only policy for command %q on the host (only the codex read-only adapter has an OS-enforced sandbox here; this command would run unrestricted)", cmd)
}

// HelperReadonlyEnforcement: "os" или "none"; ветки должны совпадать с HelperCommandRejection.
func HelperReadonlyEnforcement(cmd string, cfg Config) string {
	if HelperCommandRejection(cmd, cfg) != "" {
		return readonlyEnforcementNone
	}
	if InContainer() {
		return readonlyEnforcementNone
	}
	return readonlyEnforcementOS
}

// ValidateVerifySpecs проверяет агентские verify-шаги до старта рана; shell не резолвится.
func ValidateVerifySpecs(f *flow.Flow, cfg Config) error {
	for _, s := range f.Definitions() {
		for i, step := range s.Verify.Steps {
			if step.Kind != flow.VerifyAgent {
				continue
			}
			if reason := VerifyCommandRejection(step.Command, cfg); reason != "" {
				return fmt.Errorf("stage %q: verify[%d]: command %q cannot act as a verify adapter: %s", s.ID, i+1, step.Command, reason)
			}
		}
	}
	return nil
}
