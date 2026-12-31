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

const runsDirName = "runs"

// Titles are masked as in a live run: with secrets.env, configuration, stage pack recipes and hooks.
func analyticsMetaReader(runDir, fallbackRoot string) func() (accounting.AnalyticsMeta, error) {
	root := projectRoot(runDir)
	if root == "" {
		root = fallbackRoot
	}
	var cfg config.Config
	if root != "" {
		home, _ := os.UserHomeDir() // "" on error: the global layer just isn't found
		// An unreadable configuration leaves the environment and secrets.env to mask with.
		cfg, _ = config.LoadFrom(filepath.Join(home, config.AfmDir), filepath.Join(root, config.AfmDir))
	}
	runFlow, cfg := boundPipeline(root, runDir, cfg)
	cfg = stagepack.MergeConfig(cfg, stagepack.Recorded(runDir))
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

// The recorded expanded flow, else the snapshot's, and base with package and unchanged options layered.
// Without a pipeline: nil and base.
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

// Combines hooks as a live run does; stored stages include added ones. Recorded secret references are the only way
// a plain flow file's hooks reach the report.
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

func projectRoot(runDir string) string {
	runs := filepath.Dir(runDir)
	afmDir := filepath.Dir(runs)
	if filepath.Base(runs) != runsDirName || filepath.Base(afmDir) != config.AfmDir {
		return ""
	}
	return filepath.Dir(afmDir)
}
