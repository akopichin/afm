package runreport

import (
	"os"
	"path/filepath"

	"github.com/akopichin/afm-engine/engine"
	implgraph "github.com/akopichin/afm-engine/engine/inspection/graph"
	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/pkg/pipeline"
)

// runsDirName is where a project keeps its runs, under .afm.
const runsDirName = "runs"

// analyticsMetaReader reads the engine's offline meta of the run the way a live run of its project would read it:
// the titles are masked with the project's secrets.env, its configuration and the hooks the run was started with.
func analyticsMetaReader(runDir, fallbackRoot string) func() (accounting.AnalyticsMeta, error) {
	root := projectRoot(runDir)
	if root == "" {
		root = fallbackRoot
	}
	var cfg config.Config
	if root != "" {
		home, _ := os.UserHomeDir() // "" on error: the global layer just isn't found
		// A configuration that cannot be read leaves the environment and secrets.env to mask with.
		cfg, _ = config.LoadFrom(filepath.Join(home, config.AfmDir), filepath.Join(root, config.AfmDir))
	}
	runFlow := pipelineFlow(root, filepath.Base(runDir))
	spec := engine.Spec{
		Flow:   runFlow,
		Config: cfg.Execution(),
		Hooks:  runHooks(cfg, runFlow, runDir),
	}
	paths := engine.Paths{AfmRoot: root, RunsDir: filepath.Dir(runDir)}
	return func() (accounting.AnalyticsMeta, error) {
		return engine.AnalyticsMetaOffline(paths, spec, filepath.Base(runDir))
	}
}

// pipelineFlow is the flow of a pipeline run, read from the snapshot its binding names: the one declaration of a
// run's flow that outlives the process. A run of a plain flow file has none (nil), and so has a snapshot that no
// longer verifies.
func pipelineFlow(root, runID string) *flow.Flow {
	if root == "" {
		return nil
	}
	binding, found, err := pipeline.ReadBinding(pipeline.BindingsDir(root), runID)
	if err != nil || !found {
		return nil
	}
	loaded, err := pipeline.LoadSnapshot(binding.SnapshotDir)
	if err != nil {
		return nil
	}
	return loaded.Flow
}

// runHooks are the hooks the run was started with, as a live run combines them: the configuration's, the flow's
// and each stage's. The stages are those the run stored, which include any added while it ran; the flow's own
// stages stand in for a run that stored none. A hook that is not in any of these is not known to the report.
func runHooks(cfg config.Config, runFlow *flow.Flow, runDir string) []lifecyclehooks.RegisteredHook {
	layers := []lifecyclehooks.Layer{{Hooks: cfg.Hooks}}
	var stages []flow.Stage
	if runFlow != nil {
		layers = append(layers, lifecyclehooks.Layer{Hooks: runFlow.Hooks})
		stages = runFlow.Stages
	}
	if stored, found, err := implgraph.LoadRegistry(runDir); err == nil && found {
		stages = stored
	}
	for _, st := range stages {
		if len(st.Hooks) > 0 {
			layers = append(layers, lifecyclehooks.Layer{StageID: st.ID, Hooks: st.Hooks})
		}
	}
	return lifecyclehooks.Combine(layers...)
}

// projectRoot is the project of a run kept at <root>/.afm/runs/<id>; empty for any other place.
func projectRoot(runDir string) string {
	runs := filepath.Dir(runDir)
	afmDir := filepath.Dir(runs)
	if filepath.Base(runs) != runsDirName || filepath.Base(afmDir) != config.AfmDir {
		return ""
	}
	return filepath.Dir(afmDir)
}
