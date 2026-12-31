package accounting

import "fmt"

// Unknown value, never "$0.00".
const dashUnknown = "—"

// Rate is a list price in USD per 1,000,000 tokens.
type Rate float64

func costUSD(tok uint64, r Rate) float64 {
	return float64(tok) / 1_000_000 * float64(r)
}

// FormatUSD renders a cost; !priced is an em dash, never $0.00.
func FormatUSD(v float64, priced bool) string {
	if !priced {
		return dashUnknown
	}
	if v > 0 && v < 0.0001 {
		return "<$0.0001"
	}
	return fmt.Sprintf("$%.4f", v)
}
