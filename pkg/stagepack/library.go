package stagepack

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/pipeline"
)

const (
	keyTemplates     = "templates"
	keyTemplatesFrom = "templates_from"
	keyPick          = "pick"
	keyPath          = "path"
)

type LibraryRecord struct {
	// As written, in YAML.
	Use    string          `json:"use"`
	Source pipeline.Source `json:"source"`
	Commit string          `json:"commit,omitempty"`
	// All packs of the folder, those not picked included.
	Packs []string `json:"packs"`
	// Folders among Packs that could not be read; loading such a pack fails instead of leaving it out.
	unread []string
}

type libraryUse struct {
	Use  yaml.Node `yaml:"use"`
	Pick yaml.Node `yaml:"pick,omitempty"`
}

// Unlike a library that is there and is wrong.
var errUnreachable = errors.New("cannot be reached")

// Takes templates_from out of the flow; origins map flow.TemplateID to its entry. After an error the flow is unchanged.
func expandLibraries(doc *yaml.Node, flowDir string, read libraryReader) ([]LibraryRecord, map[string]string, error) {
	f, _ := decodeFlow(doc)
	entries := f.libraries()
	if entries == nil {
		return nil, nil, nil
	}
	root := rootMapping(doc)
	if valueOf(root, keyTemplatesFrom) == nil {
		return nil, nil, errors.New("templates_from: a flow writes templates_from directly, not through a merge key")
	}
	if entries.Kind != yaml.SequenceNode {
		return nil, nil, errors.New("templates_from must be a list of {use: <folder or Git source>, pick: [<pack>, ...]}")
	}
	from, owners := map[string]string{}, map[string]string{}
	for name := range f.Templates {
		owners[name] = keyTemplates
	}
	var libraries []LibraryRecord
	var templates []pair
	for i, item := range entries.Content {
		at := fmt.Sprintf("%s[%d]", keyTemplatesFrom, i)
		use, pick, err := readLibraryUse(at, resolveAlias(item))
		if err != nil {
			return nil, nil, err
		}
		lib, err := read(use, flowDir)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", at, err)
		}
		names, err := lib.picked(pick)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", at, err)
		}
		for _, name := range names {
			if owner, taken := owners[name]; taken {
				return nil, nil, fmt.Errorf("%s: library %s gives a template %q that %s has already; one name is one template: rename it in templates, or list in pick only the packs to take from a library",
					at, describeSource(lib.Source), name, owner)
			}
			owners[name], from[flow.TemplateID(name)] = at, at
			templates = append(templates, pair{textNode(name), packOfLibrary(use, name)})
		}
		libraries = append(libraries, lib)
	}
	target, err := templatesMapping(root, f)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range templates {
		target.Content = append(target.Content, t.key, t.value)
	}
	removeKey(root, keyTemplatesFrom)
	return libraries, from, nil
}

// nil for a flow that takes nothing from a library.
func (f writtenFlow) libraries() *yaml.Node {
	from := resolveAlias(&f.TemplatesFrom)
	if from.IsZero() || from.Kind == yaml.SequenceNode && len(from.Content) == 0 {
		return nil
	}
	return from
}

// nil pick takes every pack.
func readLibraryUse(at string, m *yaml.Node) (use *yaml.Node, pick []string, err error) {
	if m.Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("%s: must be a mapping {use: <folder or Git source>, pick: [<pack>, ...]}", at)
	}
	if valueOf(m, keyWith) != nil {
		return nil, nil, fmt.Errorf("%s.with: a library takes no parameters; declare the template that needs them in templates, with use and with", at)
	}
	if err := pipeline.CheckKeys(at, m, reflect.TypeFor[libraryUse]()); err != nil {
		return nil, nil, err
	}
	for _, key := range []string{keyUse, keyPick} {
		if writtenTwice(m, key) {
			return nil, nil, fmt.Errorf("%s.%s: the key is written twice", at, key)
		}
	}
	if use = valueOf(m, keyUse); use == nil {
		return nil, nil, fmt.Errorf("%s: use is required: the folder or the Git source of the packs", at)
	}
	if list := valueOf(m, keyPick); list != nil {
		if pick = packNames(resolveAlias(list)); pick == nil {
			return nil, nil, fmt.Errorf("%s.pick: must be a list of names of the packs to take, each a text; leave pick out to take them all", at)
		}
	}
	return use, pick, nil
}

// valueOf reads only the first of a repeated key.
func writtenTwice(m *yaml.Node, key string) bool {
	times := 0
	for j := 0; j < len(m.Content); j += 2 {
		if m.Content[j].Value == key {
			times++
		}
	}
	return times > 1
}

// nil for an empty list or one with a non-text item.
func packNames(list *yaml.Node) []string {
	if list.Kind != yaml.SequenceNode {
		return nil
	}
	var names []string
	for _, item := range list.Content {
		name := resolveAlias(item)
		if name.ShortTag() != strTag || name.Value == "" {
			return nil
		}
		names = append(names, name.Value)
	}
	return names
}

func (l LibraryRecord) picked(pick []string) ([]string, error) {
	if len(l.Packs) == 0 {
		return nil, fmt.Errorf("library %s holds no stage pack: no folder right under it has a %s; a single pack is declared in templates with use", describeSource(l.Source), ManifestFile)
	}
	for _, name := range pick {
		if !slices.Contains(l.Packs, name) {
			return nil, fmt.Errorf("pick: library %s has no stage pack %q; it has %s", describeSource(l.Source), name, strings.Join(l.Packs, ", "))
		}
	}
	if len(pick) == 0 {
		return l.Packs, nil
	}
	return pick, nil
}

func packOfLibrary(use *yaml.Node, name string) *yaml.Node {
	source := withAliasesExpanded(use)
	if source.Kind == yaml.MappingNode {
		folder := ""
		if dir := valueOf(source, keyPath); dir != nil {
			folder = dir.Value
		}
		setKey(source, keyPath, textNode(path.Join(folder, name)))
	} else {
		source = textNode(source.Value + "/" + name)
	}
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{textNode(keyUse), source}}
}

func textNode(text string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: strTag, Value: text}
}

// Added to the flow when it declares none.
func templatesMapping(root *yaml.Node, f writtenFlow) (*yaml.Node, error) {
	written := valueOf(root, keyTemplates)
	switch {
	case written == nil && len(f.Templates) > 0:
		return nil, errTemplatesMerged
	case written == nil:
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		root.Content = append(root.Content, textNode(keyTemplates), m)
		return m, nil
	default:
		return resolveAlias(written), nil
	}
}

func setKey(m *yaml.Node, key string, value *yaml.Node) {
	for j := 0; j+1 < len(m.Content); j += 2 {
		if m.Content[j].Value == key {
			m.Content[j+1] = value
			return
		}
	}
	m.Content = append(m.Content, textNode(key), value)
}

func removeKey(m *yaml.Node, key string) {
	for j := 0; j+1 < len(m.Content); j += 2 {
		if m.Content[j].Value == key {
			m.Content = slices.Delete(m.Content, j, j+2)
			return
		}
	}
}

// A Git ref is resolved by commits, so the packs read after come from the same commit.
func readLibrary(ctx context.Context, use *yaml.Node, src pipeline.Source, cacheRoot string, commits refCommits) (LibraryRecord, error) {
	text, err := siteText(use)
	if err != nil {
		return LibraryRecord{}, err
	}
	lib := LibraryRecord{Use: text, Source: src}
	if src.Kind == pipeline.SourceGit {
		if lib.Commit, err = commits.resolve(ctx, src, cacheRoot); err != nil {
			return LibraryRecord{}, fmt.Errorf("%w: %w", errUnreachable, err)
		}
		lib.Packs, err = pipeline.ListGitPackages(ctx, src, cacheRoot, lib.Commit, ManifestFile)
		return lib, err
	}
	folders, err := os.ReadDir(src.Location)
	if err != nil {
		return LibraryRecord{}, fmt.Errorf("%w: %w", errUnreachable, err)
	}
	for _, folder := range folders {
		_, err := os.Lstat(filepath.Join(src.Location, folder.Name(), ManifestFile))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		lib.Packs = append(lib.Packs, folder.Name())
		if err != nil {
			lib.unread = append(lib.unread, folder.Name())
		}
	}
	return lib, nil
}

// false for a library the start did not take.
func libraryOf(libraries []LibraryRecord, use *yaml.Node) (LibraryRecord, bool) {
	i := slices.IndexFunc(libraries, func(l LibraryRecord) bool {
		var recorded yaml.Node
		return yaml.Unmarshal([]byte(l.Use), &recorded) == nil && len(recorded.Content) > 0 && sameValue(use, recorded.Content[0])
	})
	if i < 0 {
		return LibraryRecord{}, false
	}
	return libraries[i], true
}

// Keyed by source without a path.
type refCommits map[pipeline.Source]refCommit

type refCommit struct {
	id  string
	err error
}

func repositoryOf(src pipeline.Source) pipeline.Source {
	src.Subdir = ""
	return src
}

// The repository is asked once.
func (c refCommits) resolve(ctx context.Context, src pipeline.Source, cacheRoot string) (string, error) {
	repo := repositoryOf(src)
	commit, seen := c[repo]
	if !seen {
		commit.id, commit.err = pipeline.ResolveCommit(ctx, src, cacheRoot)
		c[repo] = commit
	}
	return commit.id, commit.err
}
