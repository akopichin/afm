package docker

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/akopichin/afm/contracts/config"
)

// WrapperSpec describes one wrapper script; Type "" with Model "" is the claude proxy-shim (BASE_URL only).
type WrapperSpec struct {
	Type         string // "" or claude, openai, openai-agent, cursor, codex
	Command      string
	AuthTo       string // auth env var name ("" for claude proxy-shim)
	BaseURL      string // baked gateway URL; "" → omit
	Model        string // model string; "" → claude proxy-shim for claude type
	HasSysPrompt bool   // emit sysprompt block (claude type only)
	Bare         bool   // prepend --bare to claude exec (skip CLAUDE.md/hooks/skills auto-context)
	MaxTurns     int    // openai-agent only: OPENAI_AGENT_MAX_TURNS; 0 → omit (script default)
	Reasoning    string // raw level, clamped per family; "" omits it
}

// CreateWrappers writes one script per spec into a temp dir; the caller removes it.
func CreateWrappers(specs []WrapperSpec) (string, error) {
	return CreateWrappersWith(specs, exec.LookPath)
}

// CreateWrappersWith takes lookPath, for agents started with another PATH than this process's.
func CreateWrappersWith(specs []WrapperSpec, lookPath func(file string) (string, error)) (string, error) {
	if len(specs) == 0 {
		return "", nil
	}
	// claude нужен только для claude-типов
	var realClaude string
	for _, s := range specs {
		if s.Type != config.RecipeTypeOpenAI && s.Type != config.RecipeTypeOpenAIAgent && s.Type != config.RecipeTypeCursor && s.Type != config.RecipeTypeCodex {
			p, err := lookPath(config.ClaudeCommand)
			if err != nil {
				return "", fmt.Errorf("claude not found in PATH (required for wrapper generation): %w", err)
			}
			realClaude = p
			break
		}
	}
	var realCodexBin string
	for _, s := range specs {
		if s.Type == config.RecipeTypeCodex {
			p, err := lookPath("codex")
			if err != nil {
				return "", fmt.Errorf("codex not found in PATH (required for wrapper generation): %w", err)
			}
			realCodexBin = p
			break
		}
	}
	dir, err := os.MkdirTemp("", "fm-wrappers-*")
	if err != nil {
		return "", fmt.Errorf("create wrapper dir: %w", err)
	}
	for _, s := range specs {
		script, gErr := generateWrapper(s, realClaude, realCodexBin)
		if gErr != nil {
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("generate wrapper %q: %w", s.Command, gErr)
		}
		if wErr := os.WriteFile(filepath.Join(dir, s.Command), []byte(script), 0755); wErr != nil {
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("write wrapper %q: %w", s.Command, wErr)
		}
	}
	return dir, nil
}

// codexDefaultModel: модель решает сам codex.
const codexDefaultModel = "default"

// POSIX single quotes, so a non-canonical value reaches the wrapper verbatim, without expansion.
func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func generateWrapper(s WrapperSpec, realClaude, realCodexBin string) (string, error) {
	if s.Command == "" {
		return "", errors.New("empty command")
	}
	secretVar := config.SecretEnvVar(s.Command)
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")

	if s.Type == config.RecipeTypeOpenAI {
		if s.AuthTo != "" {
			fmt.Fprintf(&b, "export %s=\"$%s\"\n", s.AuthTo, secretVar)
			fmt.Fprintf(&b, "unset %s\n", secretVar)
		}
		if s.BaseURL != "" {
			fmt.Fprintf(&b, "export OPENAI_BASE_URL=%q\n", s.BaseURL)
		}
		if s.Model != "" {
			fmt.Fprintf(&b, "export OPENAI_MODEL=%q\n", s.Model)
		}
		if v, _ := config.ResolveReasoning(config.MechanismOpenAI, s.Reasoning); v != "" {
			fmt.Fprintf(&b, "export OPENAI_REASONING_EFFORT=%s\n", shellSingleQuote(v))
		}
		b.WriteString("exec /usr/local/bin/openai-as-claude \"$@\"\n")
		return b.String(), nil
	}

	if s.Type == config.RecipeTypeOpenAIAgent {
		if s.AuthTo != "" {
			fmt.Fprintf(&b, "export %s=\"$%s\"\n", s.AuthTo, secretVar)
			fmt.Fprintf(&b, "unset %s\n", secretVar)
		}
		if s.BaseURL != "" {
			fmt.Fprintf(&b, "export OPENAI_BASE_URL=%q\n", s.BaseURL)
		}
		if s.Model != "" {
			fmt.Fprintf(&b, "export OPENAI_MODEL=%q\n", s.Model)
		}
		if s.MaxTurns != 0 {
			fmt.Fprintf(&b, "export OPENAI_AGENT_MAX_TURNS=%q\n", strconv.Itoa(s.MaxTurns))
		}
		if v, _ := config.ResolveReasoning(config.MechanismOpenAI, s.Reasoning); v != "" {
			fmt.Fprintf(&b, "export OPENAI_REASONING_EFFORT=%s\n", shellSingleQuote(v))
		}
		b.WriteString("exec /usr/local/bin/openai-agent-as-claude \"$@\"\n")
		return b.String(), nil
	}

	if s.Type == config.RecipeTypeCursor {
		// ключ из auth.to; url игнорируется
		if s.AuthTo != "" {
			fmt.Fprintf(&b, "export %s=\"$%s\"\n", s.AuthTo, secretVar)
			fmt.Fprintf(&b, "unset %s\n", secretVar)
		}
		if s.Model != "" {
			fmt.Fprintf(&b, "export CURSOR_MODEL=%q\n", s.Model)
		}
		b.WriteString("exec /usr/local/bin/cursor-agent-as-claude \"$@\"\n")
		return b.String(), nil
	}

	if s.Type == config.RecipeTypeCodex {
		// авторизация через смонтированный ~/.codex
		if s.AuthTo != "" {
			fmt.Fprintf(&b, "export %s=\"$%s\"\n", s.AuthTo, secretVar)
			fmt.Fprintf(&b, "unset %s\n", secretVar)
		}
		hasModel := s.Model != "" && s.Model != codexDefaultModel
		// abs-путь резолвлен до PATH с wrapper-dir, иначе враппер поймал бы сам себя
		fmt.Fprintf(&b, "export CODEX_BIN=%q\n", realCodexBin)
		if hasModel {
			fmt.Fprintf(&b, "export CODEX_MODEL=%q\n", s.Model)
		}
		if v, _ := config.ResolveReasoning(config.MechanismCodex, s.Reasoning); v != "" {
			fmt.Fprintf(&b, "export CODEX_REASONING=%s\n", shellSingleQuote(v))
		}
		b.WriteString("exec /usr/local/bin/codex-as-claude \"$@\"\n")
		return b.String(), nil
	}

	if s.Model == "" {
		if s.BaseURL != "" {
			fmt.Fprintf(&b, "export ANTHROPIC_BASE_URL=%q\n", s.BaseURL)
		}
		if v, _ := config.ResolveReasoning(config.MechanismClaude, s.Reasoning); v != "" {
			fmt.Fprintf(&b, "set -- \"$@\" --effort %s\n", shellSingleQuote(v))
		}
		fmt.Fprintf(&b, "exec %s \"$@\"\n", realClaude)
		return b.String(), nil
	}
	if s.AuthTo != "" {
		fmt.Fprintf(&b, "export %s=\"$%s\"\n", s.AuthTo, secretVar)
		fmt.Fprintf(&b, "unset %s\n", secretVar)
	}
	if s.BaseURL != "" {
		fmt.Fprintf(&b, "export ANTHROPIC_BASE_URL=%q\n", s.BaseURL)
	}
	fmt.Fprintf(&b, "export ANTHROPIC_DEFAULT_HAIKU_MODEL=%q\n", s.Model)
	fmt.Fprintf(&b, "export ANTHROPIC_DEFAULT_SONNET_MODEL=%q\n", s.Model)
	fmt.Fprintf(&b, "export ANTHROPIC_DEFAULT_OPUS_MODEL=%q\n", s.Model)
	// DEFAULT_* only remap aliases; pin the model after caller args so nothing else can select another.
	fmt.Fprintf(&b, "set -- \"$@\" --model %s\n", shellSingleQuote(s.Model))
	if s.HasSysPrompt {
		sysVar := config.SyspromptEnvVar(s.Command)
		fmt.Fprintf(&b, "if [ -n \"$%s\" ]; then\n", sysVar)
		fmt.Fprintf(&b, "  _sp=$(mktemp); printf '%%s' \"$%s\" > \"$_sp\"; chmod 600 \"$_sp\"; unset %s\n", sysVar, sysVar)
		b.WriteString("  set -- \"$@\" --append-system-prompt-file \"$_sp\"\n")
		b.WriteString("fi\n")
	}
	// --bare skips CLAUDE.md, SessionStart hooks, skills listing and auto-memory; config client.claude_bare.
	if s.Bare {
		b.WriteString("set -- \"$@\" --bare\n")
	}
	if v, _ := config.ResolveReasoning(config.MechanismClaude, s.Reasoning); v != "" {
		fmt.Fprintf(&b, "set -- \"$@\" --effort %s\n", shellSingleQuote(v))
	}
	// Добавляем, только если флага ещё нет: interactive получает его через executor ExtraArgs.
	b.WriteString("case \" $* \" in *\"--output-format\"*) : ;; *) set -- \"$@\" --output-format stream-json ;; esac\n")
	b.WriteString("case \" $* \" in *\"--output-format stream-json\"*|*\"--output-format=stream-json\"*) set -- \"$@\" --include-partial-messages ;; esac\n")
	fmt.Fprintf(&b, "exec %s \"$@\"\n", realClaude)
	return b.String(), nil
}
