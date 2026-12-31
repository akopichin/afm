package config

import (
	"fmt"
	"slices"
	"strings"
)

// Mechanism is the effort-control family of an adapter.
const (
	MechanismCodex  = "codex"
	MechanismClaude = "claude"
	MechanismOpenAI = "openai"
)

// CanonicalReasoningLevels, ascending. Other values are forwarded verbatim with a warning.
var CanonicalReasoningLevels = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// Single source of truth for clamping a canonical level per mechanism.
var reasoningClamp = map[string]map[string]string{
	MechanismCodex: {
		"minimal": "minimal", "low": "low", "medium": "medium",
		"high": "high", "xhigh": "xhigh", "max": "xhigh",
	},
	MechanismClaude: {
		"minimal": "low", "low": "low", "medium": "medium",
		"high": "high", "xhigh": "xhigh", "max": "max",
	},
	MechanismOpenAI: {
		"minimal": "minimal", "low": "low", "medium": "medium",
		"high": "high", "xhigh": "high", "max": "high",
	},
}

// ResolveReasoning clamps canonical values; others pass through with warn=true. Empty raw gives ("", false).
func ResolveReasoning(mechanism, raw string) (value string, warn bool) {
	if raw == "" {
		return "", false
	}
	table, ok := reasoningClamp[mechanism]
	if !ok {
		return raw, true
	}
	if clamped, ok := table[raw]; ok {
		return clamped, false
	}
	return raw, true
}

// ReasoningWarnings lists non-canonical values and ignored cursor reasoning; never an error.
func (c Config) ReasoningWarnings() []string {
	var out []string
	known := strings.Join(CanonicalReasoningLevels, ", ")
	if _, warn := ResolveReasoning(MechanismClaude, c.Client.Reasoning); warn {
		out = append(out, fmt.Sprintf(
			"client: reasoning %q is not a recognized level (known: %s); forwarding as-is, the backend may reject it",
			c.Client.Reasoning, known))
	}
	ids := make([]string, 0, len(c.Docker.Agents))
	for id := range c.Docker.Agents {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		recipe := c.Docker.Agents[id]
		if recipe.Reasoning == "" {
			continue
		}
		mechanism, ok := MechanismForRecipeType(recipe.Type)
		if !ok {
			out = append(out, fmt.Sprintf("docker.agents.%s: %s does not support reasoning; ignoring", id, recipe.Type))
			continue
		}
		if _, warn := ResolveReasoning(mechanism, recipe.Reasoning); warn {
			out = append(out, fmt.Sprintf(
				"docker.agents.%s: reasoning %q is not a recognized level (known: %s); forwarding as-is, the backend may reject it",
				id, recipe.Reasoning, known))
		}
	}
	return out
}

// MechanismForRecipeType: ok=false means no reasoning mechanism; warn and skip.
func MechanismForRecipeType(recipeType string) (mechanism string, ok bool) {
	switch recipeType {
	case "", ClaudeCommand:
		return MechanismClaude, true
	case RecipeTypeCodex:
		return MechanismCodex, true
	case RecipeTypeOpenAI, RecipeTypeOpenAIAgent:
		return MechanismOpenAI, true
	default:
		return "", false
	}
}
