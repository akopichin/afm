package server

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/internal/testenv"
)

func TestMain(m *testing.M) {
	if host.Bootstrap(os.Args) {
		return
	}
	cleanup := testenv.Isolate()
	defer cleanup()
	m.Run()
}

// anchorProbeEnv stops a test binary without the anchor guard from starting this test again, recursively.
const anchorProbeEnv = "SERVER_ANCHOR_PROBE"

// The engine starts Paths.Executable — this test binary in engine_parity_test — as the process group anchor of
// every agent and script turn. The binary must serve the anchor instead of running the package's tests again.
func TestMain_ServesProcessGroupAnchor(t *testing.T) {
	if os.Getenv(anchorProbeEnv) != "" {
		t.Skip("running as the anchor probe")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "__afm-process-group-anchor") //nolint:gosec // G702: exe is this test binary
	cmd.Env = []string{anchorProbeEnv + "=1"}                          // the engine starts the anchor with an empty environment
	out, err := cmd.CombinedOutput()
	if err != nil || len(out) != 0 {
		t.Fatalf("anchor: err = %v, output %q; want a silent exit once stdin closes", err, out)
	}
}
