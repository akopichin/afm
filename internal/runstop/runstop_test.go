package runstop

import (
	"testing"
	"time"
)

// The bound is documented in seconds (docs/stage-lifecycle.md): an engine period that grows must change the docs too.
func TestInterrupted_IsTheSumOfTheStopPhasesTheEngineAndAfmGive(t *testing.T) {
	if want := 110 * time.Second; Interrupted != want {
		t.Fatalf("Interrupted = %s, want %s", Interrupted, want)
	}
}
