package budget

import "math"

const nanoPerUSD = 1e9

// Spend is a scope's usage in integer nano-USD (order-independent); counters keep "unknown" from reading as zero.
type Spend struct {
	Tokens       uint64 `json:"tokens"`
	MoneyNanoUSD int64  `json:"money_nano_usd"`
	Records      int    `json:"records"`
	Unmetered    int    `json:"unmetered,omitempty"`
	Unpriced     int    `json:"unpriced,omitempty"`
	NotExplicit  int    `json:"not_explicit,omitempty"`
}

// Add saturates money, so overflow still reads as limit reached.
func (s Spend) Add(o Spend) Spend {
	return Spend{
		Tokens:       addSaturatedUint(s.Tokens, o.Tokens),
		MoneyNanoUSD: addSaturated(s.MoneyNanoUSD, o.MoneyNanoUSD),
		Records:      s.Records + o.Records,
		Unmetered:    s.Unmetered + o.Unmetered,
		Unpriced:     s.Unpriced + o.Unpriced,
		NotExplicit:  s.NotExplicit + o.NotExplicit,
	}
}

// MoneyUSD is for display.
func (s Spend) MoneyUSD() float64 { return float64(s.MoneyNanoUSD) / nanoPerUSD }

// TokensExact: no record lacked token counts.
func (s Spend) TokensExact() bool { return s.Unmetered == 0 }

// MoneyExact: all records metered and priced from explicit rates.
func (s Spend) MoneyExact() bool { return s.Unmetered == 0 && s.Unpriced == 0 && s.NotExplicit == 0 }

// MoneyNanoUSD treats negative and non-finite input as zero.
func MoneyNanoUSD(usd float64) int64 {
	if math.IsNaN(usd) || usd <= 0 {
		return 0
	}
	n := math.Round(usd * nanoPerUSD)
	if n >= math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n)
}

// Level is how close a metric is to its limit.
type Level string

const (
	LevelNone    Level = ""
	LevelOK      Level = "ok"
	LevelWarning Level = "warning"
	LevelReached Level = "reached"
)

// Metric names a limited quantity.
type Metric string

const (
	MetricTokens Metric = "tokens"
	MetricMoney  Metric = "money"
)

// Evaluation: a metric without a limit has LevelNone.
type Evaluation struct {
	Tokens Level `json:"tokens,omitempty"`
	Money  Level `json:"money,omitempty"`
}

// Worst is the highest level.
func (e Evaluation) Worst() Level {
	if e.Tokens == LevelReached || e.Money == LevelReached {
		return LevelReached
	}
	if e.Tokens == LevelWarning || e.Money == LevelWarning {
		return LevelWarning
	}
	if e.Tokens == LevelOK || e.Money == LevelOK {
		return LevelOK
	}
	return LevelNone
}

// Evaluate: reached at spent >= limit, warning from 80%.
func Evaluate(limit Spec, spent Spend) Evaluation {
	var e Evaluation
	if limit.Tokens > 0 {
		e.Tokens = level(limit.Tokens, spent.Tokens)
	}
	if limit.MoneyUSD > 0 {
		e.Money = level(max(MoneyNanoUSD(limit.MoneyUSD), 1), max(spent.MoneyNanoUSD, 0))
	}
	return e
}

func level[T uint64 | int64](limit, spent T) Level {
	switch {
	case spent >= limit:
		return LevelReached
	case spent >= limit-limit/5:
		return LevelWarning
	}
	return LevelOK
}

func addSaturated(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}

func addSaturatedUint(a, b uint64) uint64 {
	if a > math.MaxUint64-b {
		return math.MaxUint64
	}
	return a + b
}
