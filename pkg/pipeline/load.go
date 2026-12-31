package pipeline

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/skills"
)

const parentDir = ".."

const maxAgentsFileBytes = 1 << 20

// A verified snapshot the host and the container both assemble a run from.
type Loaded struct {
	Snapshot Snapshot
	Manifest Manifest
	Flow     *flow.Flow
	Layer    Layer // empty when the manifest names no agents file
}

// parse reads the entrypoint: afm passes the loader that expands stage packs.
func LoadSnapshot(dir string, parse func(path string) (*flow.Flow, error)) (Loaded, error) {
	loaded, err := LoadPackage(dir)
	if err != nil {
		return Loaded{}, err
	}
	if loaded.Flow, err = LoadFlow(loaded.Snapshot, loaded.Manifest, parse); err != nil {
		return Loaded{}, err
	}
	return loaded, nil
}

func LoadPackage(dir string) (Loaded, error) {
	sum, err := VerifySnapshot(dir)
	if err != nil {
		return Loaded{}, err
	}
	snap := Snapshot{Dir: dir, SHA256: sum}
	m, err := LoadManifest(dir)
	if err != nil {
		return Loaded{}, err
	}
	layer, err := LoadPackageLayer(snap, m)
	if err != nil {
		return Loaded{}, err
	}
	return Loaded{Snapshot: snap, Manifest: m, Layer: layer}, nil
}

func LoadPackageLayer(snap Snapshot, m Manifest) (Layer, error) {
	if m.Agents == "" {
		layer, _ := ParseLayer(nil, OriginPackage, snap.Dir)
		return layer, layer.ValidatePackage(m)
	}
	f, err := os.Open(filepath.Join(snap.Dir, filepath.FromSlash(m.Agents)))
	if err != nil {
		return Layer{}, fmt.Errorf("package agents file: %w", err)
	}
	defer f.Close()
	data, err := ReadLimited(f, maxAgentsFileBytes)
	if err != nil {
		return Layer{}, fmt.Errorf("package agents file %s: %w", m.Agents, err)
	}
	layer, err := ParseLayer(data, OriginPackage, snap.Dir)
	if err != nil {
		return Layer{}, fmt.Errorf("package agents file %s: %w", m.Agents, err)
	}
	if err := layer.ValidatePackage(m); err != nil {
		return Layer{}, fmt.Errorf("package agents file %s: %w", m.Agents, err)
	}
	return layer, nil
}

// Relative skills_dirs are anchored at the snapshot, so they resolve alike at start, on repeat and in a container.
func LoadFlow(snap Snapshot, m Manifest, parse func(path string) (*flow.Flow, error)) (*flow.Flow, error) {
	f, err := parse(filepath.Join(snap.Dir, filepath.FromSlash(m.Entrypoint)))
	if err != nil {
		return nil, fmt.Errorf("parse flow: %w", err)
	}
	pin := func(at string, dir *skills.Dir) error {
		if *dir == "" {
			return nil
		}
		abs, err := PinSkillsDir(snap.Dir, string(*dir))
		if err != nil {
			return fmt.Errorf("%s skills_dir: %w", at, err)
		}
		*dir = skills.Dir(abs)
		return nil
	}
	if err := pin("flow", &f.SkillsDir); err != nil {
		return nil, err
	}
	pinStage := func(id string, stage *flow.Stage) error {
		if err := pin("stage "+id, &stage.SkillsDir); err != nil {
			return err
		}
		for i := range stage.Assistants {
			if err := pin(fmt.Sprintf("stage %s assistant %s", id, stage.Assistants[i].Profile), &stage.Assistants[i].SkillsDir); err != nil {
				return err
			}
		}
		return nil
	}
	for i := range f.Stages {
		if err := pinStage(f.Stages[i].ID, &f.Stages[i]); err != nil {
			return nil, err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Templates)) {
		template := f.Templates[name]
		if err := pinStage(flow.TemplateID(name), &template); err != nil {
			return nil, err
		}
		f.Templates[name] = template
	}
	for i := range f.Team {
		if err := pin("team "+f.Team[i].ID, &f.Team[i].SkillsDir); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// An absolute path is the author's choice of a host library and is left alone.
func PinSkillsDir(root, dir string) (string, error) {
	if filepath.IsAbs(dir) {
		return dir, nil
	}
	clean := filepath.Clean(dir)
	if clean == parentDir || strings.HasPrefix(clean, parentDir+string(filepath.Separator)) {
		return "", fmt.Errorf("%q leaves the package", dir)
	}
	abs := filepath.Join(root, clean)
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory in the package; add it to resources", dir)
	}
	return abs, nil
}
