package assistants

import (
	"testing"
)

func TestMode_Valid(t *testing.T) {
	cases := []struct {
		m    Mode
		want bool
	}{
		{"", true},
		{ModeAdvisory, true},
		{ModeRequired, true},
		{"bogus", false},
	}
	for _, tc := range cases {
		if got := tc.m.Valid(); got != tc.want {
			t.Errorf("Mode(%q).Valid() = %v, want %v", tc.m, got, tc.want)
		}
	}
}

func TestTrigger_Valid(t *testing.T) {
	cases := []struct {
		tr   Trigger
		want bool
	}{
		{"", true},
		{TriggerOneShot, true},
		{TriggerCheckpoints, true},
		{TriggerOnCompletion, true},
		{TriggerOnMessage, true},
		{"bogus", false},
	}
	for _, tc := range cases {
		if got := tc.tr.Valid(); got != tc.want {
			t.Errorf("Trigger(%q).Valid() = %v, want %v", tc.tr, got, tc.want)
		}
	}
}

func TestScope_Valid(t *testing.T) {
	cases := []struct {
		s    Scope
		want bool
	}{
		{"", true}, // empty means ScopeStage, for older journals
		{ScopeStage, true},
		{ScopeRun, true},
		{"bogus", false},
	}
	for _, tc := range cases {
		if got := tc.s.Valid(); got != tc.want {
			t.Errorf("Scope(%q).Valid() = %v, want %v", tc.s, got, tc.want)
		}
	}
}
