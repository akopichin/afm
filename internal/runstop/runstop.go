// Package runstop holds how long `afm run` takes to stop: the process bounds its own stop with these periods, and a
// host that interrupts it waits for all of them before it kills.
package runstop

import (
	"time"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
)

// A drain may take minutes while the Assistant works through its queue, but little after Ctrl+C. After a drain the
// server waits ServerStopPeriod for its requests: a stalled client must not keep the process alive.
const (
	DrainPeriod          = 5 * time.Minute
	RequestedDrainPeriod = 30 * time.Second
	ServerStopPeriod     = 15 * time.Second
)

// Interrupted bounds the stop of an interrupted run, phase by phase: the workflow's end, the drain with the
// emergency wait of its last call, the server's stop, and Close (its own drain and hook flush).
const Interrupted = engine.AgentDrainTimeout + lifecyclehooks.FlushTimeout +
	RequestedDrainPeriod + engine.EmergencyDrainTimeout + ServerStopPeriod +
	engine.CloseDrainTimeout + lifecyclehooks.FlushTimeout
