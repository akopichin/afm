// Package runstop holds how long `afm run` takes to stop; a host waits for all periods before it kills.
package runstop

import (
	"time"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
)

// A drain may take minutes, but little after Ctrl+C. ServerStopPeriod keeps a stalled client from holding afm.
const (
	DrainPeriod          = 5 * time.Minute
	RequestedDrainPeriod = 30 * time.Second
	ServerStopPeriod     = 15 * time.Second
)

// Interrupted sums the stop phases: workflow end, drain with emergency wait, server stop, Close.
const Interrupted = engine.AgentDrainTimeout + lifecyclehooks.FlushTimeout +
	RequestedDrainPeriod + engine.EmergencyDrainTimeout + ServerStopPeriod +
	engine.CloseDrainTimeout + lifecyclehooks.FlushTimeout
