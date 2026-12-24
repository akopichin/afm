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

// LibraryRecord is a folder of packs named in templates_from, as a start of the flow found it.
type LibraryRecord struct {
	// Use is the source as the flow wrote it, as YAML.
	Use    string          `json:"use"`
	Source pipeline.Source `json:"source"`
	Commit string          `json:"commit,omitempty"`
	// Packs are the names of all packs of the folder, those the flow did not pick included.
	Packs []string `json:"packs"`
	// unread are the folders among Packs that could not be looked into: a pack in one is not left out silently, loading
	// it fails.
	unread []string
}

// libraryUse is an entry of templates_from.
type libraryUse struct {
	Use  yaml.Node `yaml:"use"`
	Pick yaml.Node `yaml:"pick,omitempty"`
}

// errUnreachable marks a library whose folder or ref cannot be found now, unlike one that is there and is wrong.
var errUnreachable = errors.New("cannot be reached")

// expandLibraries declares every pack the libraries of templates_from give as a template with use, and takes
// templates_from out of the flow. It returns the libraries and, by flow.TemplateID, the entry a template comes from;
// after an error the flow is as it was.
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

// libraries is the value of templates_from, nil for a flow that takes nothing from a library.
func (f writtenFlow) libraries() *yaml.Node {
	from := resolveAlias(&f.TemplatesFrom)
	if from.IsZero() || from.Kind == yaml.SequenceNode && len(from.Content) == 0 {
		return nil
	}
	return from
}

// readLibraryUse reads the entry m of templates_from at key path at; pick is nil for an entry that takes every pack.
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

// writtenTwice finds a repeated key, of which valueOf reads only the first.
func writtenTwice(m *yaml.Node, key string) bool {
	times := 0
	for j := 0; j < len(m.Content); j += 2 {
		if m.Content[j].Value == key {
			times++
		}
	}
	return times > 1
}

// packNames are the texts of the list, nil for an empty list or for one with anything else in it.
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

// picked are the packs to take: all of them without pick.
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

// packOfLibrary is the template a flow would write itself for the pack name of the library at use.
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

// templatesMapping is the mapping of the flow's templates, put into the flow when it declares none.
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

// setKey gives key of the mapping m the value, in place of the one it has.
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

// readLibrary lists the packs in the folder a library use names: a Git ref is resolved by commits, so the packs read
// after it come from the same commit.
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

// libraryOf is the record of the library the flow names with use now, false for one the start did not take.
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

// refCommits are the commits the refs of repositories named when they were first resolved, by source without a path.
type refCommits map[pipeline.Source]refCommit

type refCommit struct {
	id  string
	err error
}

func repositoryOf(src pipeline.Source) pipeline.Source {
	src.Subdir = ""
	return src
}

// resolve is the commit src's ref names, asked from the repository once.
func (c refCommits) resolve(ctx context.Context, src pipeline.Source, cacheRoot string) (string, error) {
	repo := repositoryOf(src)
	commit, seen := c[repo]
	if !seen {
		commit.id, commit.err = pipeline.ResolveCommit(ctx, src, cacheRoot)
		c[repo] = commit
	}
	return commit.id, commit.err
}
