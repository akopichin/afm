package main

import (
	"testing"

	"github.com/akopichin/afm/internal/runstop"
)

// docker stop must outlast afm's own stop inside the container, or Docker kills it mid-drain.
func TestContainerStopTimeout_OutlastsTheInterruptedStop(t *testing.T) {
	if containerStopTimeout <= runstop.Interrupted {
		t.Fatalf("containerStopTimeout = %s, want more than runstop.Interrupted (%s)", containerStopTimeout, runstop.Interrupted)
	}
}
