package accounting

// RateCard: nil means unset, an explicit zero disables the category's cost.
type RateCard struct {
	Input        *Rate `yaml:"input"`
	CacheRead    *Rate `yaml:"cache_read"`
	CacheWrite   *Rate `yaml:"cache_write"`
	CacheWrite5m *Rate `yaml:"cache_write_5m"`
	CacheWrite1h *Rate `yaml:"cache_write_1h"`
	Output       *Rate `yaml:"output"`
}

// PricingConfig is the config overlay; empty means builtins only.
type PricingConfig struct {
	Models   map[string]RateCard            `yaml:"models"`
	Channels map[string]map[string]RateCard `yaml:"channels"`
}

type ResolvedRate struct {
	key    string
	source string // "builtin" | "config"
	asOf   string
	card   RateCard // fully merged; every category needed by observed tokens must be set
	// explicit: the config card sets input, output, cache_read and cache_write; missing lists the ones it lacks.
	explicit bool
	missing  []string
}

var builtins = map[string]RateCard{
	"claude-opus-4-8":   card(5.00, 0.50, 6.25, 10.00, 25.00),
	"glm-5.3":           card(1.40, 0.26, 0, 0, 4.40),
	"codex/gpt-5.6-sol": card(4.00, 0.40, 0, 0, 20.00),
}
var builtinAsOf = map[string]string{"claude-opus-4-8": "2026-09-14", "glm-5.3": "2026-09-14", "codex/gpt-5.6-sol": "2026-09-14"}

func card(input, cacheRead, write5m, write1h, output Rate) RateCard {
	cacheWrite := write1h
	return RateCard{Input: &input, CacheRead: &cacheRead, CacheWrite: &cacheWrite, CacheWrite5m: &write5m, CacheWrite1h: &write1h, Output: &output}
}

type Resolver struct{ cfg PricingConfig }

func NewResolver(cfg PricingConfig) *Resolver { return &Resolver{cfg: cfg} }

// Resolve precedence: config channel/model, config model, builtin channel/model, builtin model.
func (r *Resolver) Resolve(channel, model string) (ResolvedRate, bool) {
	chKey := channel + "/" + model
	if channel != "" {
		if c, ok := r.cfg.Channels[channel][model]; ok {
			return mergeWithBuiltin(chKey, c), true
		}
	}
	if c, ok := r.cfg.Models[model]; ok {
		return mergeWithBuiltin(model, c), true
	}
	if channel != "" {
		if c, ok := builtins[chKey]; ok {
			return ResolvedRate{key: chKey, source: "builtin", asOf: builtinAsOf[chKey], card: c, missing: explicitCategories}, true
		}
	}
	if c, ok := builtins[model]; ok {
		return ResolvedRate{key: model, source: "builtin", asOf: builtinAsOf[model], card: c, missing: explicitCategories}, true
	}
	return ResolvedRate{}, false
}

// Per category the config rate wins over the builtin.
func mergeWithBuiltin(key string, cfgCard RateCard) ResolvedRate {
	missing := missingExplicitCategories(cfgCard)
	b, ok := builtins[key]
	if !ok {
		return ResolvedRate{key: key, source: "config", card: cfgCard, explicit: len(missing) == 0, missing: missing}
	}
	merged := RateCard{
		Input:        firstNonNil(cfgCard.Input, b.Input),
		CacheRead:    firstNonNil(cfgCard.CacheRead, b.CacheRead),
		CacheWrite:   firstNonNil(cfgCard.CacheWrite, b.CacheWrite),
		CacheWrite5m: firstNonNil(cfgCard.CacheWrite5m, b.CacheWrite5m),
		CacheWrite1h: firstNonNil(cfgCard.CacheWrite1h, b.CacheWrite1h),
		Output:       firstNonNil(cfgCard.Output, b.Output),
	}
	return ResolvedRate{key: key, source: "config", asOf: builtinAsOf[key], card: merged, explicit: len(missing) == 0, missing: missing}
}

// A money budget needs these set in config; builtins may only add TTL-specific cache-write rates.
var explicitCategories = []string{"input", "output", "cache_read", "cache_write"}

func missingExplicitCategories(c RateCard) []string {
	var missing []string
	for i, set := range []bool{c.Input != nil, c.Output != nil, c.CacheRead != nil, c.CacheWrite != nil} {
		if !set {
			missing = append(missing, explicitCategories[i])
		}
	}
	return missing
}

func firstNonNil(a, b *Rate) *Rate {
	if a != nil {
		return a
	}
	return b
}

func rate(p *Rate) Rate {
	if p == nil {
		return 0
	}
	return *p
}

func (rr ResolvedRate) cacheWriteRate(specific *Rate) Rate {
	if specific != nil {
		return *specific
	}
	return rate(rr.card.CacheWrite)
}

// CacheWriteOther needs the generic cache-write rate.
func (rr ResolvedRate) missingCategory(t Tokens) bool {
	if t.UncachedInput > 0 && rr.card.Input == nil {
		return true
	}
	if t.CacheRead > 0 && rr.card.CacheRead == nil {
		return true
	}
	if t.CacheWrite5m > 0 && rr.card.CacheWrite5m == nil && rr.card.CacheWrite == nil {
		return true
	}
	if t.CacheWrite1h > 0 && rr.card.CacheWrite1h == nil && rr.card.CacheWrite == nil {
		return true
	}
	if t.CacheWriteOther > 0 && rr.card.CacheWrite == nil {
		return true
	}
	if t.Output > 0 && rr.card.Output == nil {
		return true
	}
	return false
}

func (rr ResolvedRate) cost(t Tokens) float64 {
	return costUSD(t.UncachedInput, rate(rr.card.Input)) +
		costUSD(t.CacheRead, rate(rr.card.CacheRead)) +
		costUSD(t.CacheWrite5m, rr.cacheWriteRate(rr.card.CacheWrite5m)) +
		costUSD(t.CacheWrite1h, rr.cacheWriteRate(rr.card.CacheWrite1h)) +
		costUSD(t.CacheWriteOther, rate(rr.card.CacheWrite)) +
		costUSD(t.Output, rate(rr.card.Output))
}

// RateCheckStatus is the outcome of CheckExplicitRates.
type RateCheckStatus string

const (
	RateCheckComplete     RateCheckStatus = "complete"
	RateCheckMissing      RateCheckStatus = "missing"
	RateCheckModelUnknown RateCheckStatus = "model_unknown"
)

// RateCheck says whether money budgets can apply; Missing lists categories not set in config.
type RateCheck struct {
	Status  RateCheckStatus
	Key     string
	Missing []string
}

// CheckExplicitRates uses the same Resolve as BuildRecord, so preflight and records agree.
func CheckExplicitRates(cfg PricingConfig, hint UsageHint) RateCheck {
	if hint.Model == "" {
		return RateCheck{Status: RateCheckModelUnknown}
	}
	rr, ok := NewResolver(cfg).Resolve(hint.Channel, hint.Model)
	if !ok {
		return RateCheck{Status: RateCheckMissing, Key: hint.Model, Missing: append([]string(nil), explicitCategories...)}
	}
	if rr.explicit {
		return RateCheck{Status: RateCheckComplete, Key: rr.key}
	}
	return RateCheck{Status: RateCheckMissing, Key: rr.key, Missing: append([]string(nil), rr.missing...)}
}
