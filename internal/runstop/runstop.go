// Package runstop holds how long `afm run` takes to stop: the process bounds its own stop with these periods, and a
// host that interrupts it waits for all of them before it kills.
package runstop

import (
	"time"

	"github.com/akopichin/afm/contracts/lifecyclehooks"
)

// A drain may take minutes while the Assistant works through its queue, but little after Ctrl+C. After a drain the
// server waits ServerStopPeriod for its requests: a stalled client must not keep the process alive.
const (
	DrainPeriod          = 5 * time.Minute
	RequestedDrainPeriod = 30 * time.Second
	ServerStopPeriod     = 15 * time.Second
)

// engineCloseDrain mirrors closeDrain of afm-engine internal/engine/run.go, which the engine does not export: Close
// drains that much longer after a drain that did not finish.
const engineCloseDrain = 30 * time.Second

// Interrupted bounds the stop of an interrupted run: the hook flush at the workflow's end and on Close, the drain,
// then the server's stop or, after a drain that did not finish, Close's own drain.
const Interrupted = 2*lifecyclehooks.FlushTimeout + RequestedDrainPeriod + ServerStopPeriod + engineCloseDrain
