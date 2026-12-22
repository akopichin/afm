package runreport

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/akopichin/afm-engine/engine"
	implgraph "github.com/akopichin/afm-engine/engine/inspection/graph"
	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/pkg/pipeline"
	"github.com/akopichin/afm/pkg/stagepack"
)

// runsDirName is where a project keeps its runs, under .afm.
const runsDirName = "runs"

// analyticsMetaReader reads the engine's offline meta of the run the way a live run of its project would read it:
// the titles are masked with the project's secrets.env, its configuration, the recipes of the stage packs the run
// recorded and the hooks it was started with.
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
	runFlow, cfg := boundPipeline(root, runDir, cfg)
	cfg = stagepack.MergeRecipes(cfg, stagepack.Recorded(runDir))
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

// boundPipeline is a pipeline run's flow (the expanded one it recorded, else the snapshot's) and base with the package
// and unchanged options layered as at start; the configuration does not depend on the flow, nil and base without one.
func boundPipeline(root, runDir string, base config.Config) (*flow.Flow, config.Config) {
	if root == "" {
		return nil, base
	}
	binding, found, err := pipeline.ReadBinding(pipeline.BindingsDir(root), filepath.Base(runDir))
	if err != nil || !found {
		return nil, base
	}
	loaded, err := pipeline.LoadPackage(binding.SnapshotDir)
	if err != nil {
		return nil, base
	}
	runFlow, err := pipeline.LoadFlow(loaded.Snapshot, loaded.Manifest, func(path string) (*flow.Flow, error) {
		f, err := stagepack.ParseWithoutPacks(filepath.Join(runDir, stagepack.ResolvedFile))
		if errors.Is(err, fs.ErrNotExist) {
			return stagepack.ParseWithoutPacks(path)
		}
		return f, err
	})
	if err != nil {
		runFlow = nil
	}
	var options *pipeline.Layer
	if binding.Options != nil {
		if ref, layer, err := pipeline.LoadOptions(binding.Options.Path); err == nil && ref.SHA256 == binding.Options.SHA256 {
			options = &layer
		}
	}
	cfg, _, _, err := pipeline.Assemble(base, loaded.Layer, options, loaded.Snapshot.Dir)
	if err != nil {
		return runFlow, base
	}
	return runFlow, cfg
}

// runHooks are the hooks the run was started with, as a live run combines them: the configuration's, the flow's
// and each stage's. The stages are those the run stored, which include any added while it ran; the flow's own
// stages stand in for a run that stored none. The secret references the run recorded at its start join them, which is
// how the hooks of a plain flow file, kept nowhere else, reach the report; a run from before the record has none.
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
	hooks := lifecyclehooks.Combine(layers...)
	for _, ref := range readHookRefs(runDir) {
		hooks = append(hooks, lifecyclehooks.RegisteredHook{Hook: lifecyclehooks.Hook{Env: map[string]lifecyclehooks.SecretRef{"": ref}}})
	}
	return hooks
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
