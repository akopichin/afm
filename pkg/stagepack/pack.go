package stagepack

import (
	"context"

	"github.com/akopichin/afm/pkg/pipeline"
)

type Pack struct {
	Snapshot pipeline.Snapshot
	// Empty for a local pack.
	Commit   string
	Manifest Manifest
	// Empty when the manifest names no agents file.
	Layer pipeline.Layer
}

// From the content-addressed snapshot; a non-empty offlineCommit restores it from the cache without the network.
func Load(ctx context.Context, src pipeline.Source, cacheRoot, offlineCommit string) (Pack, error) {
	fetched, err := fetch(ctx, src, cacheRoot, offlineCommit)
	if err != nil {
		return Pack{}, err
	}
	p, err := loadSnapshot(fetched.Snapshot.Dir)
	if err != nil {
		return Pack{}, err
	}
	p.Commit = fetched.Commit
	return p, nil
}

func fetch(ctx context.Context, src pipeline.Source, cacheRoot, offlineCommit string) (pipeline.Resolved, error) {
	if src.Kind == pipeline.SourceGit {
		return pipeline.ResolveGitOf(ctx, src, cacheRoot, offlineCommit, contentsOf)
	}
	c, err := contentsOf(src.Location)
	if err != nil {
		return pipeline.Resolved{}, err
	}
	snap, err := pipeline.BuildSnapshotOf(src.Location, c, cacheRoot)
	return pipeline.Resolved{Snapshot: snap}, err
}

func contentsOf(dir string) (pipeline.Contents, error) {
	m, err := LoadManifest(dir)
	if err != nil {
		return pipeline.Contents{}, err
	}
	files := []string{ManifestFile}
	if m.Agents != "" {
		files = append(files, m.Agents)
	}
	return pipeline.Contents{Files: files, Resources: m.Resources}, nil
}

// Verified against its hash.
func loadSnapshot(dir string) (Pack, error) {
	sum, err := pipeline.VerifySnapshot(dir)
	if err != nil {
		return Pack{}, err
	}
	m, err := LoadManifest(dir)
	if err != nil {
		return Pack{}, err
	}
	snap := pipeline.Snapshot{Dir: dir, SHA256: sum}
	layer, err := pipeline.LoadPackageLayer(snap, m.Manifest)
	if err != nil {
		return Pack{}, err
	}
	return Pack{Snapshot: snap, Manifest: m, Layer: layer}, nil
}
