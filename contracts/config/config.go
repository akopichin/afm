package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/contracts/skills"
)

func envFlag(name string) bool {
	v, _ := envBool(name)
	return v
}

// envBool отличает незаданную или пустую переменную (set=false) от значения.
func envBool(name string) (value, set bool) {
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		return false, false
	}
	return v == "1" || v == "true", true
}

// ClientConfig configures the AI client command.
type ClientConfig struct {
	Command    string   `yaml:"command"`
	ExtraArgs  []string `yaml:"extra_args"`
	ClaudeBare *bool    `yaml:"claude_bare"` // nil → --bare OFF (default, нужны skills); true → --bare on
	// Уровень рассуждения дефолтного claude; afm клампит его в --effort. Пусто не передаётся. Host и Docker.
	Reasoning string `yaml:"reasoning"`
}

// IsClaudeBare по умолчанию false: --bare отключает auto-discovery skills; true уменьшает body для stages без skills.
func (c ClientConfig) IsClaudeBare() bool {
	return c.ClaudeBare != nil && *c.ClaudeBare
}

// ExecutorConfig controls agent execution.
type ExecutorConfig struct {
	IdleTimeout time.Duration `yaml:"idle_timeout"`
	MaxParallel int           `yaml:"max_parallel"`
	// Limit of stages working at once in the whole run, 0 is none; whoever starts the run applies flow.yaml's value.
	MaxParallelTotal int `yaml:"max_parallel_total"`
	TruncateOutput   int `yaml:"truncate_output"`
}

const defaultVerifyMaxFailures = 1

const defaultVerifyReviewPatience = 0

// true: коррекция после verify идёт в свежей сессии, без --resume
const defaultVerifyFreshCorrection = true

// VerifyConfig: настройки verify-гейта.
type VerifyConfig struct {
	// Отклонения verify до провала стадии; nil значит 1, 0 это явное значение.
	MaxFailures *int `yaml:"max_failures"`
	// Сколько подряд отклонений без изменения дерева допустить, прежде чем принять стадию.
	ReviewPatience *int `yaml:"review_patience"`
	// Свежая сессия на коррекции: резюмированный автор склонен защищать прежний подход. nil значит true.
	FreshCorrection *bool `yaml:"fresh_correction"`
}

// ResolvedMaxFailures: значение из конфига или 1.
func (c VerifyConfig) ResolvedMaxFailures() int {
	if c.MaxFailures != nil {
		return *c.MaxFailures
	}
	return defaultVerifyMaxFailures
}

// ResolvedReviewPatience: значение из конфига или 0 (выключено).
func (c VerifyConfig) ResolvedReviewPatience() int {
	if c.ReviewPatience != nil {
		return *c.ReviewPatience
	}
	return defaultVerifyReviewPatience
}

// ResolvedFreshCorrection: значение из конфига или true.
func (c VerifyConfig) ResolvedFreshCorrection() bool {
	if c.FreshCorrection != nil {
		return *c.FreshCorrection
	}
	return defaultVerifyFreshCorrection
}

const (
	defaultUsageLimitResumeMargin  = time.Minute
	defaultUsageLimitProbeInterval = 15 * time.Minute
	defaultUsageLimitMaxWait       = 12 * time.Hour
	defaultUsageLimitMaxWaits      = 4
)

// UsageLimitConfig: ожидание сброса лимита (awaiting_quota); неположительное значение это ошибка, не дефолт.
type UsageLimitConfig struct {
	// запас сверх времени сброса
	ResumeMargin *time.Duration `yaml:"resume_margin"`
	// как часто перепроверять, если время сброса неизвестно
	ProbeInterval *time.Duration `yaml:"probe_interval"`
	// дольше не ждать: стадия ставится на паузу
	MaxWait *time.Duration `yaml:"max_wait"`
	// отказов подряд без прогресса до паузы
	MaxWaits *int `yaml:"max_waits"`
}

// ResolvedResumeMargin: из конфига или 60s.
func (c UsageLimitConfig) ResolvedResumeMargin() time.Duration {
	if c.ResumeMargin != nil {
		return *c.ResumeMargin
	}
	return defaultUsageLimitResumeMargin
}

// ResolvedProbeInterval: из конфига или 15m.
func (c UsageLimitConfig) ResolvedProbeInterval() time.Duration {
	if c.ProbeInterval != nil {
		return *c.ProbeInterval
	}
	return defaultUsageLimitProbeInterval
}

// ResolvedMaxWait: из конфига или 12h.
func (c UsageLimitConfig) ResolvedMaxWait() time.Duration {
	if c.MaxWait != nil {
		return *c.MaxWait
	}
	return defaultUsageLimitMaxWait
}

// ResolvedMaxWaits: из конфига или 4.
func (c UsageLimitConfig) ResolvedMaxWaits() int {
	if c.MaxWaits != nil {
		return *c.MaxWaits
	}
	return defaultUsageLimitMaxWaits
}

// ServerConfig configures the web dashboard server.
type ServerConfig struct {
	Port        *int  `yaml:"port"`
	OpenBrowser *bool `yaml:"open_browser"`
}

// AccountingConfig controls the display of cost and usage.
type AccountingConfig struct {
	Enabled *bool `yaml:"enabled"` // nil = отображение включено по умолчанию; env AFM_ACCOUNTING имеет приоритет
	// nil/false: только токены, деньги скрыты.
	ShowMoney *bool `yaml:"show_money"`
}

// IsEnabled прячет только отображение; usage.jsonl собирается всегда.
func (c AccountingConfig) IsEnabled() bool {
	if v, set := envBool("AFM_ACCOUNTING"); set {
		return v
	}
	return c.Enabled == nil || *c.Enabled
}

// ShowMoneyEnabled влияет только на отображение.
func (c AccountingConfig) ShowMoneyEnabled() bool {
	if v, set := envBool("AFM_ACCOUNTING_SHOW_MONEY"); set {
		return v
	}
	return c.ShowMoney != nil && *c.ShowMoney
}

// IsOpenBrowser defaults to false.
func (s ServerConfig) IsOpenBrowser() bool {
	if s.OpenBrowser == nil {
		return false
	}
	return *s.OpenBrowser
}

// GetPort defaults to 9876.
func (s ServerConfig) GetPort() int {
	if s.Port == nil {
		return 9876
	}
	return *s.Port
}

// AgentRecipe describes how to generate a claude-compatible wrapper for a custom agent command inside
// Docker, so the host binary is not mounted.

// каноническое имя CLI-агента по умолчанию
const ClaudeCommand = "claude"

const (
	RecipeTypeOpenAI      = "openai"
	RecipeTypeOpenAIAgent = "openai-agent" // OpenAI function calling с tool-loop
	RecipeTypeCursor      = "cursor"       // локальный cursor-agent CLI
	RecipeTypeCodex       = "codex"        // codex CLI через codex-as-claude (см. scripts/codex-as-claude.sh)
)

// служебный каталог afm, глобальный и проектный
const AfmDir = ".afm"

type AgentRecipe struct {
	Type         string     `yaml:"type"`          // "" или claude (default), openai, openai-agent, cursor (url ignored), codex
	Model        string     `yaml:"model"`         // claude: --model; openai*: OPENAI_MODEL; cursor, codex: CURSOR_MODEL, CODEX_MODEL
	URL          string     `yaml:"url"`           // gateway: required for openai*, optional for claude, ignored by cursor
	SystemPrompt string     `yaml:"system_prompt"` // optional; "file:<path>" → --append-system-prompt-file content
	Auth         RecipeAuth `yaml:"auth"`
	MaxTurns     int        `yaml:"max_turns"` // openai-agent only: tool-call iteration limit; 0 is 40
	// Уровень рассуждения рецепта, клампится в механизм семьи. Только Docker; пусто не передаётся, cursor игнорирует.
	Reasoning string `yaml:"reasoning"`
}

// RecipeAuth: where the secret is read on the host (From) and which env var the wrapper exports (To).
type RecipeAuth struct {
	From string `yaml:"from"` // "env:VAR" | "file:<path>"
	To   string `yaml:"to"`   // "env:<VAR>"; VAR ∈ ClaudeAuthEnvVars
}

// EnvVarName strips "env:" from Auth.To.
func (a RecipeAuth) EnvVarName() string { return strings.TrimPrefix(a.To, "env:") }

// names the account without its secret; with the directory, since files are often all called token.
// "" is the default account, the one a bare claude uses.
func (a RecipeAuth) accountName() string {
	kind, source, _ := strings.Cut(a.From, ":")
	if kind == "file" {
		return filepath.Join(filepath.Base(filepath.Dir(source)), filepath.Base(source))
	}
	if isClaudeAuthEnvVar(source) {
		return ""
	}
	return source
}

// env vars claude accepts tokens from in a Linux container (no macOS Keychain there)
var ClaudeAuthEnvVars = []string{
	"CLAUDE_CODE_OAUTH_TOKEN",
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_AUTH_TOKEN",
}

func isClaudeAuthEnvVar(name string) bool {
	for _, v := range ClaudeAuthEnvVars {
		if v == name {
			return true
		}
	}
	return false
}

// переменные управления врапперами, которые не могут быть целью auth.to
var reservedRecipeAuthVars = []string{
	"CODEX_VERIFY",
}

// регистронезависимо: auth.to не должен перезаписать AFM-транспорт и управляющие флаги
func isReservedAuthVarName(name string) bool {
	up := strings.ToUpper(name)
	if strings.HasPrefix(up, "AFM_") {
		return true
	}
	for _, v := range reservedRecipeAuthVars {
		if up == v {
			return true
		}
	}
	return false
}

// Identity: sha256 всех полей рецепта; там только ссылки, а не секреты, поэтому можно хранить в журнале.
func (r AgentRecipe) Identity() string {
	data, _ := json.Marshal(r)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Validate returns an error for a malformed recipe.
func (r AgentRecipe) Validate() error {
	// неизвестный type (опечатка) иначе молча считался бы claude
	switch r.Type {
	case "", ClaudeCommand, RecipeTypeOpenAI, RecipeTypeOpenAIAgent, RecipeTypeCursor, RecipeTypeCodex:
	default:
		return fmt.Errorf("recipe: type must be \"\", \"claude\", \"openai\", \"openai-agent\", \"cursor\", or \"codex\"; got %q", r.Type)
	}
	// codex авторизуется через смонтированную ~/.codex, не через AFM_SECRET_<CMD>
	if r.Type == RecipeTypeCodex {
		if r.Auth == (RecipeAuth{}) {
			return nil
		}
		if !strings.HasPrefix(r.Auth.To, "env:") {
			return errors.New("recipe: auth.to must be an env: reference (e.g. env:OPENAI_API_KEY)")
		}
		if isReservedAuthVarName(r.Auth.EnvVarName()) {
			return fmt.Errorf("recipe: auth.to env var %q is reserved for afm control/transport, cannot be used for auth", r.Auth.EnvVarName())
		}
		return nil
	}
	if r.Model == "" {
		return errors.New("recipe: model is required")
	}
	if !strings.HasPrefix(r.Auth.To, "env:") {
		return errors.New("recipe: auth.to must be an env: reference (e.g. env:OPENAI_API_KEY)")
	}
	if isReservedAuthVarName(r.Auth.EnvVarName()) {
		return fmt.Errorf("recipe: auth.to env var %q is reserved for afm control/transport, cannot be used for auth", r.Auth.EnvVarName())
	}
	// локальный CLI без шлюза: url не нужен, auth.to не ограничен
	if r.Type == RecipeTypeCursor {
		return nil
	}
	// внешние шлюзы: url обязателен, auth.to со своими env vars
	if r.Type == RecipeTypeOpenAI || r.Type == RecipeTypeOpenAIAgent {
		if r.URL == "" {
			return fmt.Errorf("recipe: url is required for type: %s", r.Type)
		}
		return nil
	}
	if !isClaudeAuthEnvVar(r.Auth.EnvVarName()) {
		return fmt.Errorf("recipe: auth.to env var %q is not one of %v", r.Auth.EnvVarName(), ClaudeAuthEnvVars)
	}
	return nil
}

// DockerConfig configures Docker-mode self-re-exec.
type DockerConfig struct {
	Enabled *bool  `yaml:"enabled"` // nil = смотрим AFM_USE_DOCKER
	Image   string `yaml:"image"`
	// claude-совместимые обёртки в контейнере вместо монтирования хостового бинарника :ro; nil выключено.
	AutoShim *bool `yaml:"autoShim"`
	// имя команды к рецепту
	Agents map[string]AgentRecipe `yaml:"agents"`
	// по умолчанию global ~/.afm и project .afm
	SecretsFile string `yaml:"secrets_file"`
	// доп. хост-пути, read-only по тому же пути
	ExtraMounts ExtraMounts `yaml:"extra_mounts"`
	// свои флаги docker run в форме --flag или --flag=value
	RunArgs []string `yaml:"run_args"`
	// файловый браузер проекта в dashboard
	FileBrowser DockerFileBrowserConfig `yaml:"file_browser"`
}

// DockerFileBrowserConfig: настройки файлового браузера.
type DockerFileBrowserConfig struct {
	Enabled *bool `yaml:"enabled"` // nil = включено по умолчанию; env AFM_FILE_BROWSER имеет приоритет
}

// SideAgentConfig gates the dashboard side agent; nil is ON, env AFM_SIDEAGENT wins.
type SideAgentConfig struct {
	Enabled *bool `yaml:"enabled,omitempty"`
}

// IsEnabled: env AFM_SIDEAGENT > config > включено.
func (c SideAgentConfig) IsEnabled() bool {
	if v, set := envBool("AFM_SIDEAGENT"); set {
		return v
	}
	return c.Enabled == nil || *c.Enabled
}

// AddStageConfig gates adding stages to a running flow; nil is ON, env AFM_ADD_STAGE wins.
type AddStageConfig struct {
	Enabled *bool `yaml:"enabled,omitempty"`
}

// IsEnabled: env AFM_ADD_STAGE > config (проект > глобальный) > включено.
func (c AddStageConfig) IsEnabled() bool {
	if v, set := envBool("AFM_ADD_STAGE"); set {
		return v
	}
	return c.Enabled == nil || *c.Enabled
}

// WorktreesConfig gates per-flow git worktrees; nil is OFF. env AFM_WORKTREES wins, flow.yaml overrides both.
type WorktreesConfig struct {
	Enabled *bool `yaml:"enabled,omitempty"`
}

// IsEnabled: env AFM_WORKTREES > config > выключено.
func (c WorktreesConfig) IsEnabled() bool {
	if v, set := envBool("AFM_WORKTREES"); set {
		return v
	}
	return c.Enabled != nil && *c.Enabled
}

// IsEnabled: env AFM_FILE_BROWSER > config > включено.
func (c DockerFileBrowserConfig) IsEnabled() bool {
	if v, set := envBool("AFM_FILE_BROWSER"); set {
		return v
	}
	return c.Enabled == nil || *c.Enabled
}

// ExtraMount: один доп. хост-путь; Path может начинаться с ~.
type ExtraMount struct {
	Path   string `yaml:"path"`
	Name   string `yaml:"name,omitempty"`
	Browse bool   `yaml:"browse,omitempty"`
}

// ExtraMounts: элемент списка это строка (legacy, browse:false) или {path, name, browse}.
type ExtraMounts []ExtraMount

// UnmarshalYAML принимает обе формы элементов.
func (m *ExtraMounts) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.SequenceNode {
		return errors.New("extra_mounts must be a list")
	}
	out := make(ExtraMounts, 0, len(value.Content))
	for _, item := range value.Content {
		switch item.Kind {
		case yaml.ScalarNode: // legacy "~/path" → browse:false
			out = append(out, ExtraMount{Path: item.Value})
		case yaml.MappingNode:
			var em ExtraMount
			if err := item.Decode(&em); err != nil {
				return err
			}
			out = append(out, em)
		default:
			return errors.New("extra_mounts item must be a string or a mapping")
		}
	}
	*m = out
	return nil
}

// Validate rejects empty paths and duplicate normalized paths.
func (m ExtraMounts) Validate() error {
	seen := map[string]bool{}
	for i, em := range m {
		if strings.TrimSpace(em.Path) == "" {
			return fmt.Errorf("extra_mounts[%d]: path is empty", i)
		}
		key := filepath.Clean(em.Path)
		if seen[key] {
			return fmt.Errorf("extra_mounts[%d]: duplicate path %q", i, em.Path)
		}
		seen[key] = true
	}
	return nil
}

// IsAutoShim reports whether wrappers are generated.
func (d DockerConfig) IsAutoShim() bool { return d.AutoShim != nil && *d.AutoShim }

// ValidateAgents is called only with autoShim.
func (d DockerConfig) ValidateAgents() error {
	for name, r := range d.Agents {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("docker.agents.%s: %w", name, err)
		}
	}
	return nil
}

// reports a /.dockerenv or /run/.containerenv marker
var containerMarkerPresent = defaultContainerMarkerPresent

var containerMarkerPaths = []string{"/.dockerenv", "/run/.containerenv"}

func defaultContainerMarkerPresent() bool {
	// any existing path counts, file or directory: an accepted limit of marker detection
	for _, p := range containerMarkerPaths {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// SwapContainerMarkerPresent replaces the detector and returns a restore function.
func SwapContainerMarkerPresent(fn func() bool) (restore func()) {
	prev := containerMarkerPresent
	containerMarkerPresent = fn
	return func() { containerMarkerPresent = prev }
}

// InContainer detects managed or foreign containers; gate afm transport on ReExecedIntoContainer.
func InContainer() bool {
	if ReExecedIntoContainer() {
		return true
	}
	return containerMarkerPresent()
}

// ReExecedIntoContainer reports that this process is afm's own Docker re-exec, with its transport env.
func ReExecedIntoContainer() bool {
	return os.Getenv("AFM_IN_DOCKER") == "1"
}

// IsDockerEnabled reports whether Docker mode is used.
func (d DockerConfig) IsDockerEnabled() bool {
	if InContainer() {
		return false
	}
	if d.Enabled != nil {
		return *d.Enabled
	}
	return envFlag("AFM_USE_DOCKER")
}

// GetImage prefers AFM_DOCKER_IMAGE.
func (d DockerConfig) GetImage() string {
	if img := os.Getenv("AFM_DOCKER_IMAGE"); img != "" {
		return img
	}
	if d.Image != "" {
		return d.Image
	}
	return "akopichin/afm:4"
}

// Config is the merged configuration.
type Config struct {
	Client     ClientConfig   `yaml:"client"`
	Executor   ExecutorConfig `yaml:"executor"`
	Server     ServerConfig   `yaml:"server"`
	Docker     DockerConfig   `yaml:"docker"`
	PromptsDir string         `yaml:"prompts_dir"`
	Theme      string         `yaml:"theme"`
	SkinDir    string         `yaml:"skin_dir"`
	// Default extra skill library; flow, stage or member wins. Relative to the project root, not the config dir.
	SkillsDir skills.Dir `yaml:"skills_dir,omitempty"`
	// Display names by exact command, presentation only; project keys override global ones.
	CommandNames map[string]string `yaml:"command_names,omitempty"`
	// Read it through EffectiveUnknownCommandName.
	UnknownCommandName string `yaml:"unknown_command_name,omitempty"`
	// nil/true resets failed stages to pending on start or resume.
	AutoRecover *bool `yaml:"auto_recover"`
	// List-price USD per 1M tokens over the builtins, an estimate, not a bank charge.
	Pricing accounting.PricingConfig `yaml:"pricing"`
	// Display only; usage.jsonl collection is unaffected.
	Accounting AccountingConfig `yaml:"accounting"`
	// Global and project hooks merge by id: a project hook replaces the same-id global one.
	Hooks []lifecyclehooks.Hook `yaml:"hooks,omitempty"`
	// per-stage override: flow.VerifySpec.MaxFailures
	Verify VerifyConfig `yaml:"verify"`
	// ожидание сброса лимита до паузы стадии
	UsageLimit UsageLimitConfig `yaml:"usage_limit"`
	// nil/auto offers the browser on a supported host; flow.Stage.Browser opts out per stage.
	Browser BrowserConfig `yaml:"browser"`
	// nil is ON; flow.yaml side_agent overrides.
	SideAgent SideAgentConfig `yaml:"side_agent,omitempty"`
	// nil is OFF; flow.yaml worktrees overrides.
	Worktrees WorktreesConfig `yaml:"worktrees,omitempty"`
	// nil is ON; AFM_COLLABORATION=0 disables.
	Collaboration CollaborationConfig `yaml:"collaboration,omitempty"`
	// nil is ON; AFM_ADD_STAGE=0 disables. No flow.yaml override.
	AddStage AddStageConfig `yaml:"add_stage,omitempty"`
}

// Default returns the built-in configuration.
func Default() Config {
	openBrowser := false
	port := 9876
	autoRecover := true
	return Config{
		Client:      ClientConfig{Command: ClaudeCommand},
		Executor:    ExecutorConfig{IdleTimeout: 30 * time.Minute, MaxParallel: 0},
		Server:      ServerConfig{Port: &port, OpenBrowser: &openBrowser},
		AutoRecover: &autoRecover,
	}
}

// IsAutoRecover defaults to true.
func (c Config) IsAutoRecover() bool {
	return c.AutoRecover == nil || *c.AutoRecover
}

const (
	ThemeGoga      = "goga"
	ThemeNovacorps = "novacorps"
	ThemeGraphite  = "graphite"
	// устаревший алиас, нормализуется в graphite
	ThemeCoffee = "coffee"
)

// EffectiveTheme returns the theme; empty or unknown gives "graphite".
func (c Config) EffectiveTheme() string {
	switch strings.ToLower(strings.TrimSpace(c.Theme)) {
	case ThemeGoga:
		return ThemeGoga
	case ThemeNovacorps:
		return ThemeNovacorps
	case ThemeCoffee:
		fmt.Fprintf(os.Stderr, "warning: theme %q is deprecated, using %s\n", ThemeCoffee, ThemeGraphite)
		return ThemeGraphite
	case ThemeGraphite, "":
		return ThemeGraphite
	default:
		fmt.Fprintf(os.Stderr, "warning: unknown theme %q, using %s\n", c.Theme, ThemeGraphite)
		return ThemeGraphite
	}
}

// LoadFrom merges global and project config; missing files are ignored.
func LoadFrom(globalDir, projectDir string) (Config, error) {
	cfg := Default()
	if err := mergeFile(&cfg, filepath.Join(globalDir, "config.yaml"), "global"); err != nil {
		return cfg, err
	}
	if err := mergeFile(&cfg, filepath.Join(projectDir, "config.yaml"), "project"); err != nil {
		return cfg, err
	}
	if err := cfg.Docker.ExtraMounts.Validate(); err != nil {
		return cfg, fmt.Errorf("docker.extra_mounts: %w", err)
	}
	if err := validateRunArgs(cfg.Docker.RunArgs); err != nil {
		return cfg, fmt.Errorf("docker.run_args: %w", err)
	}
	if err := validatePricing(cfg.Pricing); err != nil {
		return cfg, err
	}
	if err := lifecyclehooks.ValidateLayer(cfg.Hooks, false); err != nil {
		return cfg, fmt.Errorf("hooks: %w", err)
	}
	if err := validateVerify(cfg.Verify); err != nil {
		return cfg, err
	}
	if err := validateUsageLimit(cfg.UsageLimit); err != nil {
		return cfg, err
	}
	if err := cfg.ValidateBrowser(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// ноль или минус не должны молча превращаться в дефолт
func validateUsageLimit(u UsageLimitConfig) error {
	durations := []struct {
		name string
		v    *time.Duration
	}{
		{"resume_margin", u.ResumeMargin},
		{"probe_interval", u.ProbeInterval},
		{"max_wait", u.MaxWait},
	}
	for _, d := range durations {
		if d.v != nil && *d.v <= 0 {
			return fmt.Errorf("usage_limit.%s: must be positive, got %s", d.name, *d.v)
		}
	}
	if u.MaxWaits != nil && *u.MaxWaits <= 0 {
		return fmt.Errorf("usage_limit.max_waits: must be positive, got %d", *u.MaxWaits)
	}
	return nil
}

// без клампа: ошибка конфигурации должна быть явной
func validateVerify(v VerifyConfig) error {
	if v.MaxFailures != nil && *v.MaxFailures < 0 {
		return fmt.Errorf("verify.max_failures: must not be negative, got %d", *v.MaxFailures)
	}
	if v.ReviewPatience != nil && *v.ReviewPatience < 0 {
		return fmt.Errorf("verify.review_patience: must not be negative, got %d", *v.ReviewPatience)
	}
	return nil
}

// explicit 0 is valid and disables the category
func validatePricing(p accounting.PricingConfig) error {
	for model, rc := range p.Models {
		if err := validateRateCard(fmt.Sprintf("pricing.models.%s", model), rc); err != nil {
			return err
		}
	}
	for channel, models := range p.Channels {
		for model, rc := range models {
			if err := validateRateCard(fmt.Sprintf("pricing.channels.%s.%s", channel, model), rc); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateRateCard(label string, rc accounting.RateCard) error {
	fields := []struct {
		name string
		v    *accounting.Rate
	}{
		{"input", rc.Input},
		{"cache_read", rc.CacheRead},
		{"cache_write", rc.CacheWrite},
		{"cache_write_5m", rc.CacheWrite5m},
		{"cache_write_1h", rc.CacheWrite1h},
		{"output", rc.Output},
	}
	for _, f := range fields {
		if f.v != nil && *f.v < 0 {
			return fmt.Errorf("%s.%s: rate must not be negative, got %v", label, f.name, *f.v)
		}
	}
	return nil
}

// a written 0 lifts the limit of the layer below
func mergeMaxParallelTotal(dst *Config, root *yaml.Node) error {
	executor := findMapValue(root, "executor")
	if executor == nil {
		return nil
	}
	written := findMapValue(executor, "max_parallel_total")
	if written == nil {
		return nil
	}
	limit, err := flow.ReadLimit("executor.max_parallel_total", written)
	if err != nil {
		return err
	}
	dst.Executor.MaxParallelTotal = limit
	return nil
}

func mergeFile(dst *Config, path string, layer string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read config %s: %w", path, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse %s config %s: %w", layer, path, err)
	}
	var overlay Config
	if len(doc.Content) > 0 {
		if err := skills.RejectNullKeys(doc.Content[0], "skills_dir"); err != nil {
			return fmt.Errorf("parse %s config %s: %w", layer, path, err)
		}
		if err := validateCommandNaming(doc.Content[0], layer); err != nil {
			return fmt.Errorf("parse %s config %s: %w", layer, path, err)
		}
		if err := doc.Decode(&overlay); err != nil {
			return fmt.Errorf("parse %s config %s: %w", layer, path, err)
		}
		if err := mergeMaxParallelTotal(dst, doc.Content[0]); err != nil {
			return fmt.Errorf("parse %s config %s: %w", layer, path, err)
		}
	}
	if overlay.Client.Command != "" {
		dst.Client.Command = overlay.Client.Command
	}
	if overlay.Client.ExtraArgs != nil {
		dst.Client.ExtraArgs = overlay.Client.ExtraArgs
	}
	if overlay.Client.ClaudeBare != nil {
		dst.Client.ClaudeBare = overlay.Client.ClaudeBare
	}
	if overlay.Client.Reasoning != "" {
		dst.Client.Reasoning = overlay.Client.Reasoning
	}
	if overlay.Executor.IdleTimeout != 0 {
		dst.Executor.IdleTimeout = overlay.Executor.IdleTimeout
	}
	if overlay.Executor.MaxParallel != 0 {
		dst.Executor.MaxParallel = overlay.Executor.MaxParallel
	}
	if overlay.Executor.TruncateOutput != 0 {
		dst.Executor.TruncateOutput = overlay.Executor.TruncateOutput
	}
	if overlay.PromptsDir != "" {
		dst.PromptsDir = overlay.PromptsDir
	}
	if overlay.Theme != "" {
		dst.Theme = overlay.Theme
	}
	if overlay.SkinDir != "" {
		dst.SkinDir = overlay.SkinDir
	}
	if overlay.SkillsDir != "" {
		dst.SkillsDir = overlay.SkillsDir
	}
	if overlay.UnknownCommandName != "" {
		dst.UnknownCommandName = strings.TrimSpace(overlay.UnknownCommandName)
	}
	if overlay.CommandNames != nil {
		if dst.CommandNames == nil {
			dst.CommandNames = map[string]string{}
		}
		for command, name := range overlay.CommandNames {
			dst.CommandNames[command] = strings.TrimSpace(name)
		}
	}
	if overlay.Server.Port != nil {
		dst.Server.Port = overlay.Server.Port
	}
	if overlay.Server.OpenBrowser != nil {
		dst.Server.OpenBrowser = overlay.Server.OpenBrowser
	}
	if overlay.Docker.Enabled != nil {
		dst.Docker.Enabled = overlay.Docker.Enabled
	}
	if overlay.Docker.Image != "" {
		dst.Docker.Image = overlay.Docker.Image
	}
	if overlay.Docker.ExtraMounts != nil {
		dst.Docker.ExtraMounts = overlay.Docker.ExtraMounts
	}
	if overlay.Docker.RunArgs != nil {
		dst.Docker.RunArgs = overlay.Docker.RunArgs
	}
	if overlay.Docker.FileBrowser.Enabled != nil {
		dst.Docker.FileBrowser.Enabled = overlay.Docker.FileBrowser.Enabled
	}
	if overlay.SideAgent.Enabled != nil {
		dst.SideAgent.Enabled = overlay.SideAgent.Enabled
	}
	if overlay.AddStage.Enabled != nil {
		dst.AddStage.Enabled = overlay.AddStage.Enabled
	}
	if overlay.Worktrees.Enabled != nil {
		dst.Worktrees.Enabled = overlay.Worktrees.Enabled
	}
	if overlay.Collaboration.Enabled != nil {
		dst.Collaboration.Enabled = overlay.Collaboration.Enabled
	}
	if overlay.Collaboration.Mode != nil {
		dst.Collaboration.Mode = overlay.Collaboration.Mode
	}
	if overlay.Collaboration.HideAttachHelpers != nil {
		dst.Collaboration.HideAttachHelpers = overlay.Collaboration.HideAttachHelpers
	}
	if overlay.Collaboration.RuntimeContext != nil {
		dst.Collaboration.RuntimeContext = overlay.Collaboration.RuntimeContext
	}
	if overlay.Collaboration.MaxDepth != nil {
		if err := validateCollaborationMaxDepth(layer, overlay.Collaboration.MaxDepth); err != nil {
			return err
		}
		dst.Collaboration.MaxDepth = overlay.Collaboration.MaxDepth
		switch layer {
		case "global":
			dst.Collaboration.maxDepthGlobal = overlay.Collaboration.MaxDepth
		case "project":
			dst.Collaboration.maxDepthProject = overlay.Collaboration.MaxDepth
		default:
		}
	}
	if overlay.Collaboration.Profiles != nil {
		if dst.Collaboration.Profiles == nil {
			dst.Collaboration.Profiles = map[string]ProfileConfig{}
		}
		for id, p := range overlay.Collaboration.Profiles {
			dst.Collaboration.Profiles[id] = p // a later layer replaces the whole profile
		}
	}
	if overlay.Collaboration.Limits.MaxTasks != nil {
		if err := validateCollaborationMaxTasks(layer, overlay.Collaboration.Limits.MaxTasks); err != nil {
			return err
		}
		dst.Collaboration.Limits.MaxTasks = overlay.Collaboration.Limits.MaxTasks
	}
	if overlay.Docker.AutoShim != nil {
		dst.Docker.AutoShim = overlay.Docker.AutoShim
	}
	if overlay.Docker.SecretsFile != "" {
		dst.Docker.SecretsFile = overlay.Docker.SecretsFile
	}
	if overlay.Docker.Agents != nil {
		if dst.Docker.Agents == nil {
			dst.Docker.Agents = map[string]AgentRecipe{}
		}
		for k, v := range overlay.Docker.Agents {
			dst.Docker.Agents[k] = v
		}
	}
	if overlay.AutoRecover != nil {
		dst.AutoRecover = overlay.AutoRecover
	}
	if overlay.Accounting.Enabled != nil {
		dst.Accounting.Enabled = overlay.Accounting.Enabled
	}
	if overlay.Accounting.ShowMoney != nil {
		dst.Accounting.ShowMoney = overlay.Accounting.ShowMoney
	}
	if overlay.Pricing.Models != nil {
		if dst.Pricing.Models == nil {
			dst.Pricing.Models = map[string]accounting.RateCard{}
		}
		for model, rc := range overlay.Pricing.Models {
			dst.Pricing.Models[model] = rc
		}
	}
	if overlay.Pricing.Channels != nil {
		if dst.Pricing.Channels == nil {
			dst.Pricing.Channels = map[string]map[string]accounting.RateCard{}
		}
		for channel, models := range overlay.Pricing.Channels {
			if dst.Pricing.Channels[channel] == nil {
				dst.Pricing.Channels[channel] = map[string]accounting.RateCard{}
			}
			for model, rc := range models {
				dst.Pricing.Channels[channel][model] = rc
			}
		}
	}
	if overlay.Verify.MaxFailures != nil {
		dst.Verify.MaxFailures = overlay.Verify.MaxFailures
	}
	if overlay.Verify.ReviewPatience != nil {
		dst.Verify.ReviewPatience = overlay.Verify.ReviewPatience
	}
	if overlay.Verify.FreshCorrection != nil {
		dst.Verify.FreshCorrection = overlay.Verify.FreshCorrection
	}
	if overlay.UsageLimit.ResumeMargin != nil {
		dst.UsageLimit.ResumeMargin = overlay.UsageLimit.ResumeMargin
	}
	if overlay.UsageLimit.ProbeInterval != nil {
		dst.UsageLimit.ProbeInterval = overlay.UsageLimit.ProbeInterval
	}
	if overlay.UsageLimit.MaxWait != nil {
		dst.UsageLimit.MaxWait = overlay.UsageLimit.MaxWait
	}
	if overlay.UsageLimit.MaxWaits != nil {
		dst.UsageLimit.MaxWaits = overlay.UsageLimit.MaxWaits
	}
	if overlay.Browser.Enabled != nil {
		dst.Browser.Enabled = overlay.Browser.Enabled
	}
	if overlay.Browser.Headless != nil {
		dst.Browser.Headless = overlay.Browser.Headless
	}
	if overlay.Browser.AppPort != 0 {
		dst.Browser.AppPort = overlay.Browser.AppPort
	}
	if overlay.Browser.ExecutablePath != "" {
		dst.Browser.ExecutablePath = overlay.Browser.ExecutablePath
	}
	if overlay.Hooks != nil {
		// слой проверяется до merge: иначе дубль id в одном файле молча схлопнется
		if err := lifecyclehooks.ValidateLayer(overlay.Hooks, false); err != nil {
			return fmt.Errorf("hooks: %w", err)
		}
		if dst.Hooks == nil {
			dst.Hooks = make([]lifecyclehooks.Hook, 0, len(overlay.Hooks))
		}
		for _, h := range overlay.Hooks {
			replaced := false
			for i := range dst.Hooks {
				if dst.Hooks[i].ID == h.ID {
					dst.Hooks[i] = h
					replaced = true
					break
				}
			}
			if !replaced {
				dst.Hooks = append(dst.Hooks, h)
			}
		}
	}
	return nil
}
