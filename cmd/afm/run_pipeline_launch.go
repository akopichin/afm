package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/fsutil"
	"github.com/akopichin/afm/pkg/pipeline"
	"github.com/akopichin/afm/pkg/stagepack"
)

// pipelineLaunchFlowVersion marks a record with Flow: an image's afm that predates the hand-over refuses it instead of
// running the flow without its stage packs.
const (
	pipelineLaunchVersion     = 1
	pipelineLaunchFlowVersion = 2
)

// pipelineLaunch is the host's hand-over to the container side of a Docker run. The container rebuilds the same flow
// and configuration from it, without fetching, copying or re-resolving anything and without the options file. It
// holds references to secrets (auth.from), never their values.
type pipelineLaunch struct {
	Version       int                  `json:"version"`
	Source        pipeline.Source      `json:"source"`
	Commit        string               `json:"commit,omitempty"`
	SnapshotDir   string               `json:"snapshot_dir"`
	ContentSHA256 string               `json:"content_sha256"`
	Options       *pipeline.OptionsRef `json:"options,omitempty"`
	OptionsLayer  string               `json:"options_layer,omitempty"` // pipeline.EncodeLayer output
	RunName       string               `json:"run_name"`
	Worktree      string               `json:"worktree"`
	ForceNew      bool                 `json:"force_new"`
	Resume        *pipeline.Binding    `json:"resume,omitempty"`
	Notices       []string             `json:"notices,omitempty"`
	// Flow is the package's flow as the host expanded its stage packs (stagepack.HandOver), empty when it uses none.
	Flow json.RawMessage `json:"flow,omitempty"`
}

// launchRecordDir holds the launch records of Docker runs, a pipeline's and a flow file's alike.
func launchRecordDir() string {
	return filepath.Join(absRootDir(), config.AfmDir, "pipelines", "launch")
}

// writePipelineLaunch stores the plan where the container can read it through the project mount and returns its path;
// handed is the package's flow as the host expanded it.
func writePipelineLaunch(plan *pipelinePlan, handed []byte) (string, error) {
	rec := pipelineLaunch{
		Version:       pipelineLaunchVersion,
		Source:        plan.setup.source,
		Commit:        plan.setup.commit,
		SnapshotDir:   plan.setup.loaded.Snapshot.Dir,
		ContentSHA256: plan.setup.loaded.Snapshot.SHA256,
		RunName:       plan.runName,
		Worktree:      plan.worktree,
		ForceNew:      plan.forceNew,
		Resume:        plan.resume,
		Notices:       plan.notices,
		Flow:          handed,
	}
	if handed != nil {
		rec.Version = pipelineLaunchFlowVersion
	}
	if opts := plan.setup.options; opts != nil {
		ref := opts.ref
		rec.Options = &ref
		layer, err := pipeline.EncodeLayer(opts.layer)
		if err != nil {
			return "", fmt.Errorf("encode pipeline options for the container: %w", err)
		}
		rec.OptionsLayer = string(layer)
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", err
	}
	return writeLaunchRecord(data)
}

// writeLaunchRecord stores data where the container can read it through the project mount and returns its path.
func writeLaunchRecord(data []byte) (string, error) {
	nonce := make([]byte, 8)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	path := filepath.Join(launchRecordDir(), hex.EncodeToString(nonce)+".json")
	if err := fsutil.AtomicWriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("write launch record: %w", err)
	}
	return path, nil
}

// readLaunchRecord reads a launch record, accepting only files from this project's launch directory.
func readLaunchRecord(path string) ([]byte, error) {
	if filepath.Clean(filepath.Dir(path)) != launchRecordDir() || filepath.Ext(path) != ".json" {
		return nil, fmt.Errorf("launch record %q is not in %s", path, launchRecordDir())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read launch record: %w", err)
	}
	return data, nil
}

// readPipelineLaunch reads a pipeline's launch record.
func readPipelineLaunch(path string) (pipelineLaunch, error) {
	data, err := readLaunchRecord(path)
	if err != nil {
		return pipelineLaunch{}, err
	}
	var rec pipelineLaunch
	if err := json.Unmarshal(data, &rec); err != nil {
		return pipelineLaunch{}, fmt.Errorf("parse pipeline launch record: %w", err)
	}
	if rec.Version != pipelineLaunchVersion && rec.Version != pipelineLaunchFlowVersion {
		return pipelineLaunch{}, fmt.Errorf("pipeline launch record version %d is not supported (expected %d or %d): the image's afm differs from the host's", rec.Version, pipelineLaunchVersion, pipelineLaunchFlowVersion)
	}
	return rec, nil
}

// planFromLaunch is the container's whole preflight: verify the mounted snapshot and rebuild the configuration the
// host planned. Neither the pipeline nor the stage packs of its flow are fetched or resolved here.
func planFromLaunch(ctx context.Context, path string, base config.Config) (*pipelinePlan, error) {
	rec, err := readPipelineLaunch(path)
	if err != nil {
		return nil, err
	}
	loaded, err := loadPipelineSnapshot(ctx, rec.SnapshotDir, stagepack.Options{Handed: rec.Flow})
	if err != nil {
		return nil, fmt.Errorf("load the pipeline snapshot in the container: %w", err)
	}
	if loaded.Snapshot.SHA256 != rec.ContentSHA256 {
		return nil, fmt.Errorf("snapshot %s has content %s in the container, the host recorded %s", rec.SnapshotDir, loaded.Snapshot.SHA256, rec.ContentSHA256)
	}
	var opts *pipelineOptions
	if rec.Options != nil {
		layer, err := pipeline.ParseLayer([]byte(rec.OptionsLayer), pipeline.OriginOptions, string(filepath.Separator))
		if err != nil {
			return nil, fmt.Errorf("pipeline options in the launch record: %w", err)
		}
		opts = &pipelineOptions{ref: *rec.Options, layer: layer}
	}
	setup, err := assemblePipeline(base, loaded, rec.Source, rec.Commit, opts)
	if err != nil {
		return nil, err
	}
	if rec.Resume != nil {
		if err := ensureRunUnlocked(filepath.Join(runsDir(), rec.Resume.RunID)); err != nil {
			return nil, err
		}
	}
	if rec.RunName == "" {
		return nil, errors.New("pipeline launch record has no run name")
	}
	return &pipelinePlan{setup: setup, resume: rec.Resume, runName: rec.RunName, worktree: rec.Worktree, forceNew: rec.ForceNew, notices: rec.Notices}, nil
}
