package config_test

import (
	"testing"

	"github.com/akopichin/afm/contracts/config"
)

func TestUsageLimitProvider(t *testing.T) {
	cfg := config.Config{
		Docker: config.DockerConfig{
			Agents: map[string]config.AgentRecipe{
				"team-a-codex":     {Type: config.RecipeTypeCodex},
				"team-b-codex":     {Type: config.RecipeTypeCodex},
				"my-claude":        {Type: config.ClaudeCommand},
				"gpt-chat":         {Type: config.RecipeTypeOpenAI},
				"untyped":          {},
				"codex-as-claude":  {Type: config.RecipeTypeOpenAI},
				"claude-via-proxy": {Type: config.RecipeTypeOpenAIAgent},
			},
		},
	}

	tests := []struct {
		name string
		cmd  string
		want string
	}{
		{"empty is claude", "", "claude"},
		{"bare claude", "claude", "claude"},
		{"bare codex shim is codex", "codex-as-claude", "openai"}, // recipe с тем же именем перекрывает имя команды
		{"codex recipe a", "team-a-codex", "codex"},
		{"codex recipe b shares provider with a", "team-b-codex", "codex"},
		{"claude recipe", "my-claude", "claude"},
		{"openai recipe", "gpt-chat", "openai"},
		{"openai-agent recipe", "claude-via-proxy", "openai-agent"},
		{"recipe without type is claude", "untyped", "claude"},
		{"unknown command keeps its own name", "my-agent", "my-agent"},
		{"another unknown command does not share it", "other-agent", "other-agent"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cfg.UsageLimitProvider(tc.cmd); got != tc.want {
				t.Errorf("UsageLimitProvider(%q) = %q, want %q", tc.cmd, got, tc.want)
			}
		})
	}
}

func TestUsageLimitProvider_BareCodexShimWithoutRecipe(t *testing.T) {
	var cfg config.Config
	if got := cfg.UsageLimitProvider("codex-as-claude"); got != config.RecipeTypeCodex {
		t.Errorf("bare codex-as-claude provider = %q, want %q", got, config.RecipeTypeCodex)
	}
}

func TestUsageLimitProvider_OwnCredentialsAreAnotherAccount(t *testing.T) {
	recipe := func(typ, from string) config.AgentRecipe {
		return config.AgentRecipe{Type: typ, Auth: config.RecipeAuth{From: from}}
	}
	cfg := config.Config{Docker: config.DockerConfig{Agents: map[string]config.AgentRecipe{
		"architect": recipe(config.ClaudeCommand, "env:CLAUDE_CODE_OAUTH_TOKEN"),
		"glm":       recipe(config.ClaudeCommand, "file:~/.afm/secrets/balian-key"),
		"qwen":      recipe(config.ClaudeCommand, "file:~/.afm/secrets/balian-key"),
		"proxy":     recipe(config.ClaudeCommand, "env:PROXY_TOKEN"),
		"untyped":   recipe("", "file:~/.ai-free/claude-glm/token"),
		"deepseek":  recipe("", "file:~/.ai-free/deepseek/token"),
		"codex":     recipe(config.RecipeTypeCodex, ""),
	}}}
	for cmd, want := range map[string]string{
		"claude": "claude", "architect": "claude", "glm": "claude/secrets/balian-key", "qwen": "claude/secrets/balian-key",
		"proxy": "claude/PROXY_TOKEN", "untyped": "claude/claude-glm/token", "deepseek": "claude/deepseek/token", "codex": "codex",
	} {
		if got := cfg.UsageLimitProvider(cmd); got != want {
			t.Errorf("UsageLimitProvider(%q) = %q, want %q", cmd, got, want)
		}
	}
}
