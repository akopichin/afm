package assistants_test

import (
	"testing"

	"github.com/akopichin/afm/contracts/assistants"
)

// Only "os" over "none" is stronger: delegation is rejected only on a real downgrade.
func TestReadonlyEnforcement_WeakerThan(t *testing.T) {
	cases := []struct {
		name        string
		child, want assistants.ReadonlyEnforcement
		weaker      bool
	}{
		{"none weaker than os", assistants.ReadonlyEnforcementNone, assistants.ReadonlyEnforcementOS, true},
		{"os not weaker than none", assistants.ReadonlyEnforcementOS, assistants.ReadonlyEnforcementNone, false},
		{"os not weaker than os", assistants.ReadonlyEnforcementOS, assistants.ReadonlyEnforcementOS, false},
		{"none not weaker than none", assistants.ReadonlyEnforcementNone, assistants.ReadonlyEnforcementNone, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.child.WeakerThan(c.want); got != c.weaker {
				t.Fatalf("%q.WeakerThan(%q) = %v, want %v", c.child, c.want, got, c.weaker)
			}
		})
	}
}
