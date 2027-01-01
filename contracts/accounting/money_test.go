package accounting

import "testing"

func TestFormatUSD(t *testing.T) {
	cases := []struct {
		v      float64
		priced bool
		want   string
	}{
		{0.08536836, true, "$0.0854"},
		{0.00004, true, "<$0.0001"},
		{0, true, "$0.0000"},
		{0.5, false, "—"},
	}
	for _, c := range cases {
		if got := FormatUSD(c.v, c.priced); got != c.want {
			t.Errorf("FormatUSD(%v,%v) = %q want %q", c.v, c.priced, got, c.want)
		}
	}
}
