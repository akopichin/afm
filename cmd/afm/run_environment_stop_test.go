package main

import (
	"testing"

	"github.com/akopichin/afm/internal/runstop"
)

// Otherwise Docker kills afm mid-drain.
func TestContainerStopTimeout_OutlastsTheInterruptedStop(t *testing.T) {
	if containerStopTimeout <= runstop.Interrupted {
		t.Fatalf("containerStopTimeout = %s, want more than runstop.Interrupted (%s)", containerStopTimeout, runstop.Interrupted)
	}
}
