package runstop

import (
	"testing"
	"time"
)

// docs/stage-lifecycle.md gives the bound in seconds: a longer engine period must change the docs too.
func TestInterrupted_IsTheSumOfTheStopPhasesTheEngineAndAfmGive(t *testing.T) {
	if want := 110 * time.Second; Interrupted != want {
		t.Fatalf("Interrupted = %s, want %s", Interrupted, want)
	}
}
