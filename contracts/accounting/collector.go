package accounting

import (
	"encoding/json"
	"fmt"
)

// Reason codes for an unmetered Observation (Metered=false).
const (
	// Clean exit, but no terminal result line carried usage.
	ReasonMissingTerminal = "missing_terminal_usage"
	// Killed or errored before a terminal result line.
	ReasonInterrupted = "interrupted_before_usage"
	// Unknown usage_contract_version or usage_schema.
	ReasonUnsupported = "unsupported_provider"
	// The usage envelope did not parse.
	ReasonParse = "parse_error"
)

// Older records have neither model source.
const (
	ModelSourceObserved = "observed"
	// Only the configured model was known.
	ModelSourceHint = "hint"
)

// The only adapter envelope version this build understands.
const usageContractVersion = 1

// Observation is the normalized usage a finished agent process reports.
type Observation struct {
	Metered         bool
	Schema          Schema
	Channel         string
	Model           string
	Tokens          Tokens
	ReportedCostUSD *float64
	Reason          string
	Warnings        []string
	// "" when no model is known.
	ModelSource string
	// Set by the executor, never by the collector.
	JobID string
}

// Collector reduces one process's stream-json lines to an Observation. Not safe for concurrent use.
type Collector struct {
	hint UsageHint

	// Assistant usage is never summed: the same message.id repeats while a turn streams.
	discoveredModel string

	// Only the first terminal result counts.
	terminal     bool
	schema       Schema
	channel      string
	model        string
	tokens       Tokens
	reportedCost *float64
	warnings     []string

	failReason string
}

// NewCollector takes a hint; a model or channel found in the stream wins over it.
func NewCollector(hint UsageHint) *Collector {
	return &Collector{hint: hint}
}

// Usage is left out on purpose: it must never be summed.
type envelopeMessage struct {
	Model string `json:"model"`
}

// Union of fields: native claude lines and an adapter's synthetic result.
type envelope struct {
	Type string `json:"type"`

	Message *envelopeMessage `json:"message"`

	// Native claude result.
	Usage        json.RawMessage `json:"usage"`
	TotalCostUSD *float64        `json:"total_cost_usd"`

	// Adapter's synthetic result.
	UsageContractVersion *int              `json:"usage_contract_version"`
	UsageSchema          string            `json:"usage_schema"`
	Channel              string            `json:"channel"`
	Model                string            `json:"model"`
	UpstreamUsages       []json.RawMessage `json:"upstream_usages"`
}

type anthropicCacheCreation struct {
	Ephemeral5mInputTokens *uint64 `json:"ephemeral_5m_input_tokens"`
	Ephemeral1hInputTokens *uint64 `json:"ephemeral_1h_input_tokens"`
}

// Claude nests cache_creation; normalize reads the flat rawUsage fields.
type anthropicUsageWire struct {
	InputTokens              uint64                  `json:"input_tokens"`
	CacheReadInputTokens     uint64                  `json:"cache_read_input_tokens"`
	CacheCreationInputTokens uint64                  `json:"cache_creation_input_tokens"`
	OutputTokens             uint64                  `json:"output_tokens"`
	CacheCreation            *anthropicCacheCreation `json:"cache_creation"`
}

func (w anthropicUsageWire) toRawUsage() rawUsage {
	r := rawUsage{
		InputTokens:              w.InputTokens,
		CacheReadInputTokens:     w.CacheReadInputTokens,
		CacheCreationInputTokens: w.CacheCreationInputTokens,
		OutputTokens:             w.OutputTokens,
	}
	if w.CacheCreation != nil {
		r.Ephemeral5mInputTokens = w.CacheCreation.Ephemeral5mInputTokens
		r.Ephemeral1hInputTokens = w.CacheCreation.Ephemeral1hInputTokens
	}
	return r
}

// Observe feeds one stream-json line; non-JSON, unknown and post-terminal lines are ignored.
func (c *Collector) Observe(line []byte) {
	if c.terminal {
		return
	}
	var env envelope
	if err := json.Unmarshal(line, &env); err != nil {
		return
	}
	switch env.Type {
	case "assistant":
		if env.Message != nil && env.Message.Model != "" {
			c.discoveredModel = env.Message.Model
		}
	case "result":
		c.observeResult(env)
	default:
	}
}

func (c *Collector) observeResult(env envelope) {
	if env.UsageContractVersion != nil {
		c.observeSyntheticResult(env)
		return
	}
	c.observeNativeResult(env)
}

func (c *Collector) observeNativeResult(env envelope) {
	if len(env.Usage) == 0 {
		c.failReason = ReasonParse
		return
	}
	var wire anthropicUsageWire
	if err := json.Unmarshal(env.Usage, &wire); err != nil {
		c.failReason = ReasonParse
		return
	}
	tokens, warn := normalize(SchemaAnthropic, wire.toRawUsage())
	c.commit(SchemaAnthropic, tokens, warn, env.TotalCostUSD)
}

// Shell adapters must pass raw upstream usage through.
func (c *Collector) observeSyntheticResult(env envelope) {
	if *env.UsageContractVersion != usageContractVersion {
		c.failReason = ReasonUnsupported
		c.warnings = append(c.warnings, fmt.Sprintf("unsupported usage_contract_version: %d", *env.UsageContractVersion))
		return
	}
	schema := Schema(env.UsageSchema)
	if schema != SchemaOpenAI && schema != SchemaOpenAIChat && schema != SchemaAnthropic {
		c.failReason = ReasonUnsupported
		c.warnings = append(c.warnings, "unsupported usage_schema: "+env.UsageSchema)
		return
	}

	blobs := env.UpstreamUsages
	if len(blobs) == 0 && len(env.Usage) > 0 {
		blobs = []json.RawMessage{env.Usage}
	}
	if len(blobs) == 0 {
		c.failReason = ReasonParse
		return
	}

	var tokens Tokens
	var warn []string
	for _, blob := range blobs {
		var raw rawUsage
		if err := json.Unmarshal(blob, &raw); err != nil {
			c.failReason = ReasonParse
			return
		}
		tk, w := normalize(schema, raw)
		tokens = tokens.Add(tk)
		warn = append(warn, w...)
	}
	c.channel = env.Channel
	c.model = env.Model
	c.commit(schema, tokens, warn, nil)
}

// reportedCost is the vendor's figure, diagnostic only, never our cost.
func (c *Collector) commit(schema Schema, tokens Tokens, warn []string, reportedCost *float64) {
	c.terminal = true
	c.schema = schema
	c.tokens = tokens
	c.reportedCost = reportedCost
	c.warnings = append(c.warnings, warn...)
}

func (c *Collector) Finish(exitErr error) Observation {
	model, modelSource := c.model, ModelSourceObserved
	if model == "" {
		model = c.discoveredModel
	}
	if model == "" {
		model, modelSource = c.hint.Model, ModelSourceHint
	}
	if model == "" {
		modelSource = ""
	}
	channel := c.channel
	if channel == "" {
		channel = c.hint.Channel
	}

	if c.terminal {
		return Observation{
			Metered:         true,
			Schema:          c.schema,
			Channel:         channel,
			Model:           model,
			Tokens:          c.tokens,
			ReportedCostUSD: c.reportedCost,
			Warnings:        c.warnings,
			ModelSource:     modelSource,
		}
	}

	reason := c.failReason
	if reason == "" {
		if exitErr != nil {
			reason = ReasonInterrupted
		} else {
			reason = ReasonMissingTerminal
		}
	}
	return Observation{
		Metered:     false,
		Channel:     channel,
		Model:       model,
		Reason:      reason,
		Warnings:    c.warnings,
		ModelSource: modelSource,
	}
}
