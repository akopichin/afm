package main

import (
	"context"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/pipeline"
	"github.com/akopichin/afm/pkg/stagepack"
)

// loadFlow is how afm reads a flow file: its stage packs expanded at their current versions, then flow.ParseFile.
// within is the pipeline snapshot a pipeline's flow takes its local packs from, "" for any other flow.
func loadFlow(ctx context.Context, path, within string) (*flow.Flow, stagepack.Resolved, error) {
	// Only a flow that uses a pack needs the cache; without a home directory it is refused there.
	cacheRoot, _ := pipelinesCacheRoot()
	r, err := stagepack.Resolve(ctx, path, stagepack.Options{CacheRoot: cacheRoot, Within: within})
	if err != nil {
		return nil, r, err
	}
	f, err := stagepack.Parse(r)
	return f, r, err
}

// reloadFlow reads the flow file again on the packs of start: no ref is resolved again, so one afm process keeps the
// pack versions it started with on every cycle and every check.
func reloadFlow(path string, start stagepack.Resolved) (*flow.Flow, stagepack.Resolved, error) {
	r, err := stagepack.ResolvePinned(path, start.Packs)
	if err != nil {
		return nil, r, err
	}
	f, err := stagepack.Parse(r)
	return f, r, err
}

// loadedPipeline is a pipeline snapshot with the stage packs its flow uses.
type loadedPipeline struct {
	pipeline.Loaded
	packs stagepack.Resolved
}

// loadPipelineSnapshot reads the pipeline snapshot at dir; its flow is read by loadFlow like any flow file.
func loadPipelineSnapshot(ctx context.Context, dir string) (loadedPipeline, error) {
	var packs stagepack.Resolved
	loaded, err := pipeline.LoadSnapshot(dir, func(path string) (*flow.Flow, error) {
		f, r, err := loadFlow(ctx, path, dir)
		packs = r
		return f, err
	})
	return loadedPipeline{Loaded: loaded, packs: packs}, err
}

// reloadPipelineFlow reads the pipeline's flow again from its snapshot, on the packs it was loaded with.
func reloadPipelineFlow(p loadedPipeline) (*flow.Flow, stagepack.Resolved, error) {
	var packs stagepack.Resolved
	f, err := pipeline.LoadFlow(p.Snapshot, p.Manifest, func(path string) (*flow.Flow, error) {
		f, r, err := reloadFlow(path, p.packs)
		packs = r
		return f, err
	})
	return f, packs, err
}
