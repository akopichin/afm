package assistants_test

import (
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/assistants"
)

// "delegate" without "kind" is rejected, never guessed from fields.
func TestDelegate_RequiresDiscriminator(t *testing.T) {
	raw := `{"schema_version":1,"children":[{"profile_id":"p","title":"t","instruction":"i","mode":"advisory","trigger":"one_shot"}]}`
	_, err := assistants.DecodeResult([]byte(raw))
	if err == nil {
		t.Fatal("DecodeResult with no kind: want rejection, got nil error")
	}
}

// A delegate has no verdict and must never close a required gate.
func TestDelegate_NotTreatedAsCompletedCheck(t *testing.T) {
	raw := `{"schema_version":1,"kind":"delegate","children":[` +
		`{"profile_id":"p","title":"t","instruction":"i","mode":"advisory","trigger":"one_shot"}]}`
	env, err := assistants.DecodeResult([]byte(raw))
	if err != nil {
		t.Fatalf("DecodeResult: %v", err)
	}
	if env.Kind != assistants.KindDelegate || env.Delegate == nil {
		t.Fatalf("env = %+v, want a decoded delegate", env)
	}
	if env.ClosesRequiredGate() {
		t.Fatal("a kind:delegate envelope must never close a required-mode gate")
	}
}

func TestDelegate_ChildCountCapped(t *testing.T) {
	var children []string
	for i := 0; i <= assistants.MaxDelegateChildren; i++ {
		children = append(children, `{"profile_id":"p","title":"t","instruction":"i","mode":"advisory","trigger":"one_shot"}`)
	}
	raw := `{"schema_version":1,"kind":"delegate","children":[` + strings.Join(children, ",") + `]}`
	_, err := assistants.DecodeResult([]byte(raw))
	if err == nil {
		t.Fatalf("DecodeResult with %d children (cap is %d): want rejection, got nil error", len(children), assistants.MaxDelegateChildren)
	}
}

// The strict decoder has no fields for wider capabilities, depth, root or budget.
func TestDelegate_RejectsSelfElevation(t *testing.T) {
	attempts := []string{
		`"capabilities":{"delegate":true,"browser":true}`,
		`"max_depth":99`,
		`"root_stage_id":"some-other-stage"`,
		`"budget":1000000`,
	}
	for _, field := range attempts {
		raw := `{"schema_version":1,"kind":"delegate","children":[` +
			`{"profile_id":"p","title":"t","instruction":"i","mode":"advisory","trigger":"one_shot",` + field + `}]}`
		if _, err := assistants.DecodeResult([]byte(raw)); err == nil {
			t.Fatalf("DecodeResult with a child smuggling %s: want rejection, got nil error", field)
		}
	}
}

// The gate needs the task projection, so the orchestrator enforces it:
// see TestContinuation_ParentPassRejectedWithOpenRequiredChild.
func TestResult_ConsistencyWithRequiredChildren(t *testing.T) {
	t.Skip("enforced at the orchestrator level — see pkg/orchestrator/assistants_continuation_test.go's " +
		"TestContinuation_ParentPassRejectedWithOpenRequiredChild (T4a.3), not decodable from the envelope alone")
}
