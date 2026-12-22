package stagepack

import (
	"errors"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/pkg/pipeline"
)

// gitUse is the mapping form of use: a pack in a Git repository, pinned by an explicit tag, branch or commit.
type gitUse struct {
	Git  string `yaml:"git"`
	Ref  string `yaml:"ref"`
	Path string `yaml:"path,omitempty"`
}

// ParseSource reads a use value: a path to a local pack, relative to the flow file's directory flowDir, or a
// mapping {git, ref, path} naming a pack in a Git repository.
func ParseSource(use *yaml.Node, flowDir string) (pipeline.Source, error) {
	switch use.Kind {
	case yaml.ScalarNode:
		// A bare ~ is YAML null, not the home directory.
		if use.ShortTag() == "!!null" || strings.TrimSpace(use.Value) == "" {
			return pipeline.Source{}, errors.New("use: the pack path is empty")
		}
		if strings.Contains(use.Value, "://") || strings.HasPrefix(use.Value, "git@") {
			return pipeline.Source{}, errors.New("use: a Git pack is written as {git: <repository>, ref: <tag or commit>, path: <directory>}")
		}
		return pipeline.LocalSource(use.Value, flowDir)
	case yaml.MappingNode:
		if err := pipeline.CheckKeys("use", use, reflect.TypeFor[gitUse]()); err != nil {
			return pipeline.Source{}, err
		}
		var g gitUse
		if err := use.Decode(&g); err != nil {
			return pipeline.Source{}, err
		}
		if g.Git == "" {
			return pipeline.Source{}, errors.New("use.git is required: the repository of the pack")
		}
		if g.Ref == "" {
			return pipeline.Source{}, errors.New("use.ref is required: the tag or commit of the pack to run")
		}
		return pipeline.GitSource(g.Git, g.Path, g.Ref)
	default:
		return pipeline.Source{}, errors.New("use: must be a path to a pack or a mapping with git, ref and path")
	}
}
