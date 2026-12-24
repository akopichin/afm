package stagepack

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/pipeline"
)

// ResolvedFile is the expanded flow as a run directory keeps it.
const ResolvedFile = "flow.resolved.yaml"

const (
	keyUse       = "use"
	keyWith      = "with"
	keyID        = "id"
	keySkillsDir = "skills_dir"
	keyHelpers   = "assistants"
	keyScript    = "script"
	mergeKey     = "<<"

	keyDescription = "description"
)

// Options say where a resolution takes the packs from.
type Options struct {
	// CacheRoot holds the pack snapshots and Git clones.
	CacheRoot string
	// Within, when set, is the only directory a local pack may lie in: the snapshot of the pipeline whose flow uses
	// it, which holds nothing but the pipeline's declared resources.
	Within string
	// Continue, when set, names the run directory a start of the flow continues, given the name the flow declares;
	// "" starts a new run. A run that recorded its stage packs continues on them. stageIDs, the stages of the flow, ask
	// also for a run that recorded none but has fixed its templates: they are given for a flow that takes templates from
	// packs, and that run gets none of these. nil does not ask; an empty list does, for a flow left without stages.
	Continue func(flowName string, stageIDs []string) string
	// Pinned are packs an earlier run of the same pipeline commit recorded: a Git pack among them takes the recorded
	// commit instead of resolving its ref again; a continued run that recorded no packs takes them as its own.
	Pinned []PackRecord
	// PinnedLibraries are the libraries of that run, which are not listed again.
	PinnedLibraries []LibraryRecord
	// Handed is the flow as another afm process expanded it (HandOver): the container of a Docker run takes the
	// host's as it is, resolving and fetching nothing.
	Handed []byte
	// Data is the flow file as the caller has read it; nil reads it from its path.
	Data []byte
}

// PackRecord is the provenance of a pack a flow uses: one record per source.
type PackRecord struct {
	Name     string            `json:"name"`
	Version  string            `json:"version"`
	Source   pipeline.Source   `json:"source"`
	Commit   string            `json:"commit,omitempty"`
	Snapshot pipeline.Snapshot `json:"snapshot"`
	Stages   []string          `json:"stages"`
}

// StageRecord tells where the fields of a stage or a template that uses a pack came from.
type StageRecord struct {
	// ID of a template is its flow.TemplateID.
	ID     string          `json:"id"`
	Source pipeline.Source `json:"source"`
	Params []ParamValue    `json:"params,omitempty"`
	// FromPack and FromFlow list the stage's fields in the order they were written; use and with are not fields.
	FromPack []string `json:"from_pack"`
	FromFlow []string `json:"from_flow"`
	// SiteID is the id as the flow wrote it, before parameters; Site is the whole stage written there (use, with and
	// the fields next to use) as YAML, which a continued run expands again on the recorded snapshot.
	SiteID string `json:"site_id"`
	Site   string `json:"site"`
	// FromLibrary marks a template the flow took from a library instead of naming its pack itself.
	FromLibrary bool `json:"from_library,omitempty"`
}

// ParamValue is the value a stage gave a pack parameter, as YAML text.
type ParamValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Default says the flow left the parameter to the pack's default.
	Default bool `json:"default,omitempty"`
}

// Resolved is a flow file with the stage packs it uses expanded into ordinary stages.
type Resolved struct {
	// FlowPath is the flow file as written.
	FlowPath string
	// Packs, Stages and Libraries are empty for a flow that uses no pack.
	Packs     []PackRecord
	Stages    []StageRecord
	Libraries []LibraryRecord
	// data is what the flow parser reads: the expanded flow, or the flow file itself when it uses no pack.
	data []byte
	// expanded tells an expanded flow from one afm parses as written.
	expanded bool
	layer    pipeline.Layer
	// fromLibrary is the entry of templates_from a template comes from, by its id in Stages.
	fromLibrary map[string]string
	// continued is the run the flow was expanded to continue; nil for a new run.
	continued *continuation
}

// libraryHint ends an error about a template the flow took from a library, whose pack the flow does not name itself.
func (r Resolved) libraryHint(id string) string {
	entry := r.fromLibrary[id]
	if entry == "" {
		return ""
	}
	return fmt.Sprintf("; the template comes from %s: leave its pack out with pick there, or declare the template in templates, with use and with", entry)
}

// Bytes is the flow as afm parses it: the expanded flow, or the flow file's own bytes when it uses no pack.
func (r Resolved) Bytes() []byte { return r.data }

// HasPacks is false for a flow afm parses as written, for a new run or one that recorded no packs.
func (r Resolved) HasPacks() bool { return len(r.Packs) > 0 || r.expanded }

// ContinuedRun is the ID of the run whose packs the flow was expanded on; "" when it took the current ones.
func (r Resolved) ContinuedRun() string {
	if r.continued == nil {
		return ""
	}
	return filepath.Base(r.continued.runDir)
}

// HasPackTemplates is true for a flow with templates from stage packs; for a continued run those are the ones it recorded.
func (r Resolved) HasPackTemplates() bool { return slices.ContainsFunc(r.Stages, isTemplate) }

// packLoader reads the pack a use names.
type packLoader func(src pipeline.Source) (Pack, error)

// libraryReader lists the packs of the folder an entry of templates_from uses.
type libraryReader func(use *yaml.Node, flowDir string) (LibraryRecord, error)

// sources read what a flow names.
type sources struct {
	pack    packLoader
	library libraryReader
}

// Resolve expands each stage and template of the flow file that uses a pack at the pack's current version (an unpinned
// ref resolved again, a folder snapshotted again), or as recorded for a start that continues a run (see continue.go).
func Resolve(ctx context.Context, flowPath string, opts Options) (Resolved, error) {
	if opts.Handed != nil {
		return takeOver(flowPath, opts.Handed)
	}
	data := opts.Data
	if data == nil {
		var err error
		if data, err = os.ReadFile(flowPath); err != nil {
			// The flow parser reports an unreadable file the way it always has.
			return Resolved{FlowPath: flowPath}, nil
		}
	}
	doc, ok := parseDoc(data)
	if !ok {
		return Resolved{FlowPath: flowPath, data: data}, nil
	}
	if opts.Continue != nil {
		stageIDs := stagesOfPackTemplates(doc)
		if runDir := opts.Continue(declaredName(doc), stageIDs); runDir != "" {
			c, err := openContinuation(ctx, runDir, opts)
			if err != nil {
				return Resolved{}, err
			}
			if c != nil {
				c.flow = data
				return c.expand(flowPath, data, doc, nil)
			}
			if len(opts.Pinned) > 0 {
				return continueUnrecorded(ctx, runDir, flowPath, data, doc, opts, nil)
			}
			if stageIDs != nil {
				return continueUnrecorded(ctx, runDir, flowPath, data, doc, opts, &continuation{})
			}
		}
	}
	return expandDoc(flowPath, data, doc, opts.sources(ctx), nil, nil)
}

// sources read the current version of what a flow names; a pinned Git pack is read at its recorded commit, and the
// packs of a Git library all at the commit the library was listed at.
func (opts Options) sources(ctx context.Context) sources {
	commits := refCommits{}
	return sources{
		pack: func(src pipeline.Source) (Pack, error) {
			if err := opts.check(src, "the pack"); err != nil {
				return Pack{}, err
			}
			if i := slices.IndexFunc(opts.Pinned, func(p PackRecord) bool { return p.Source == src && p.Commit != "" }); i >= 0 {
				return pinnedPack(ctx, opts.Pinned[i], opts.CacheRoot)
			}
			return Load(ctx, src, opts.CacheRoot, commits[repositoryOf(src)].id)
		},
		library: func(use *yaml.Node, flowDir string) (LibraryRecord, error) {
			src, err := ParseSource(use, flowDir)
			if err != nil {
				return LibraryRecord{}, err
			}
			if err := opts.check(src, "it"); err != nil {
				return LibraryRecord{}, fmt.Errorf("library %s: %w", describeSource(src), err)
			}
			if lib, ok := libraryOf(opts.PinnedLibraries, use); ok {
				return lib, nil
			}
			lib, err := readLibrary(ctx, use, src, opts.CacheRoot, commits)
			if err != nil {
				return LibraryRecord{}, fmt.Errorf("library %s: %w", describeSource(src), err)
			}
			return lib, nil
		},
	}
}

// check refuses a source these options do not let a flow read; what names it in the error.
func (opts Options) check(src pipeline.Source, what string) error {
	if src.Kind == pipeline.SourceLocal && opts.Within != "" && !inside(opts.Within, src.Location) {
		return fmt.Errorf("%s is outside the pipeline package; a pipeline flow uses packs from its own resources", what)
	}
	if opts.CacheRoot == "" {
		return errors.New("no cache directory for stage pack snapshots")
	}
	return nil
}

// declaredName is the name the flow declares at its top level, "" without one.
func declaredName(doc *yaml.Node) string {
	var head struct {
		Name string `yaml:"name"`
	}
	_ = doc.Decode(&head)
	return head.Name
}

// parseDoc is data as a YAML document; false for data the flow parser rejects itself.
func parseDoc(data []byte) (*yaml.Node, bool) {
	var doc yaml.Node
	return &doc, yaml.Unmarshal(data, &doc) == nil
}

// ResolvePinned expands the flow file on the packs of the earlier resolution start: no source is fetched again, so the
// edits a pack got since then are not seen, and a source that is not among them is an error.
func ResolvePinned(flowPath string, start Resolved) (Resolved, error) {
	return resolveFile(flowPath, pinned(start), start.Stages)
}

// ResolveAgain expands the flow file at path once more for the run start was expanded for: on start's snapshots and,
// when start continues a run, with the stages that run recorded. data, when not nil, is what the caller read from path.
func ResolveAgain(path string, data []byte, start Resolved) (Resolved, error) {
	if data == nil {
		var err error
		if data, err = os.ReadFile(path); err != nil {
			// The flow parser reports an unreadable file the way it always has.
			return Resolved{FlowPath: path}, nil
		}
	}
	doc, ok := parseDoc(data)
	if !ok {
		return Resolved{FlowPath: path, data: data}, nil
	}
	if start.continued != nil {
		return start.continued.expand(path, data, doc, start.Stages)
	}
	return expandDoc(path, data, doc, pinned(start), nil, start.Stages)
}

// pinned reads the packs and libraries start found, whatever became of their sources.
func pinned(start Resolved) sources {
	packs := start.Packs
	return sources{
		pack: func(src pipeline.Source) (Pack, error) {
			i := slices.IndexFunc(packs, func(p PackRecord) bool { return p.Source == src })
			if i < 0 {
				return Pack{}, errors.New("this afm run did not start with this pack; a new pack or version takes effect after a restart")
			}
			p, err := loadSnapshot(packs[i].Snapshot.Dir)
			if err != nil {
				return Pack{}, err
			}
			if p.Snapshot.SHA256 != packs[i].Snapshot.SHA256 {
				return Pack{}, fmt.Errorf("snapshot %s has content %s, recorded %s", p.Snapshot.Dir, p.Snapshot.SHA256, packs[i].Snapshot.SHA256)
			}
			p.Commit = packs[i].Commit
			return p, nil
		},
		library: func(use *yaml.Node, _ string) (LibraryRecord, error) {
			lib, ok := libraryOf(start.Libraries, use)
			if !ok {
				return LibraryRecord{}, fmt.Errorf("this afm run did not start with the library %s; a new library or version takes effect after a restart", yamlText(use))
			}
			return lib, nil
		},
	}
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != parentDir && !strings.HasPrefix(rel, parentDir+string(filepath.Separator))
}

const parentDir = ".."

func resolveFile(flowPath string, from sources, known []StageRecord) (Resolved, error) {
	data, err := os.ReadFile(flowPath)
	if err != nil {
		// The flow parser reports an unreadable file the way it always has.
		return Resolved{FlowPath: flowPath}, nil
	}
	doc, ok := parseDoc(data)
	if !ok {
		return Resolved{FlowPath: flowPath, data: data}, nil
	}
	return expandDoc(flowPath, data, doc, from, nil, known)
}

// expandDoc expands the stages and templates of doc, the flow data, that use a pack; c, for a continued run, holds the
// ones it recorded, and known those of the expansion the flow is read again for.
func expandDoc(flowPath string, data []byte, doc *yaml.Node, from sources, c *continuation, known []StageRecord) (Resolved, error) {
	abs, err := filepath.Abs(flowPath)
	if err != nil {
		return Resolved{}, err
	}
	x := &expander{
		flowDir:  filepath.Dir(abs),
		load:     from.pack,
		known:    known,
		left:     maxCopiedNodes,
		versions: map[string]packVersion{},
		out:      Resolved{FlowPath: flowPath},
	}
	var rewritten bool
	if c != nil {
		rewritten, err = c.keepTemplates(doc)
	} else {
		x.out.Libraries, x.out.fromLibrary, err = expandLibraries(doc, x.flowDir, from.library)
	}
	if err != nil {
		return Resolved{}, err
	}
	uses, err := packUses(doc)
	if err != nil {
		return Resolved{}, err
	}
	if len(uses) == 0 && !rewritten {
		return Resolved{FlowPath: flowPath, data: data}, nil
	}
	recorded := make([]*StageRecord, len(uses)) // the recorded stage each use continues, nil for none
	if c != nil {
		for i, j := range c.matchSites(uses) {
			if j >= 0 {
				recorded[i] = &c.stages[j]
			}
		}
	}
	for i, use := range uses {
		stage, err := x.expand(use, recorded[i])
		if err != nil {
			return Resolved{}, fmt.Errorf("%w%s", err, x.out.libraryHint(use.template))
		}
		*use.slot = stage
	}
	if err := checkAliases(doc, map[string]bool{}); err != nil {
		return Resolved{}, err
	}
	doc.HeadComment = strings.TrimSpace("Expanded by afm from " + flowPath + ": every stage with use is replaced by its stage pack.\n" + doc.HeadComment)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return Resolved{}, fmt.Errorf("write the expanded flow: %w", err)
	}
	if err := enc.Close(); err != nil {
		return Resolved{}, fmt.Errorf("write the expanded flow: %w", err)
	}
	x.out.data, x.out.expanded = buf.Bytes(), true
	return x.out, nil
}

// packUse is a stage or a template of the flow that uses a pack.
type packUse struct {
	// slot is where the flow holds it, which takes the ordinary stage.
	slot **yaml.Node
	// at is its place in the flow, for errors about a stage without an id.
	at string
	// template is the flow.TemplateID of a template; "" for a stage, which writes its id itself.
	template string
}

func (u packUse) written() *yaml.Node { return resolveAlias(*u.slot) }

// writtenID is the id before parameters.
func (u packUse) writtenID() string { return cmp.Or(u.template, writtenID(u.written())) }

// packUses are the stages, then the templates of the flow that use a pack.
func packUses(doc *yaml.Node) ([]packUse, error) {
	f, _ := decodeFlow(doc)
	stages, err := f.stageUses(doc)
	if err != nil {
		return nil, err
	}
	templates, err := f.templateUses(doc)
	return append(stages, templates...), err
}

// stageUses are the stages of f, the decoded doc, that use a pack.
func (f writtenFlow) stageUses(doc *yaml.Node) ([]packUse, error) {
	if !slices.ContainsFunc(f.Stages, usesPack) {
		return nil, nil
	}
	list := stageList(doc)
	if list == nil || len(list.Content) != len(f.Stages) {
		return nil, errors.New("stages: a flow that uses stage packs writes its stages list directly, not through a merge key")
	}
	var uses []packUse
	for i, stage := range f.Stages {
		if usesPack(stage) {
			uses = append(uses, packUse{slot: &list.Content[i], at: fmt.Sprintf("stages[%d]", i)})
		}
	}
	return uses, nil
}

// templateUses are the templates of f, the decoded doc, that use a pack.
func (f writtenFlow) templateUses(doc *yaml.Node) ([]packUse, error) {
	var uses []packUse
	for _, name := range slices.Sorted(maps.Keys(f.Templates)) {
		if !usesPack(f.Templates[name]) {
			continue
		}
		slot := templateSlot(doc, name)
		if slot == nil {
			return nil, errTemplatesMerged
		}
		id := flow.TemplateID(name)
		uses = append(uses, packUse{slot: slot, at: fmt.Sprintf("stage %q", id), template: id})
	}
	return uses, nil
}

// takesPackTemplates is true for a flow that takes templates from stage packs, in templates or in templates_from.
func (f writtenFlow) takesPackTemplates() bool {
	return f.libraries() != nil || slices.ContainsFunc(slices.Collect(maps.Values(f.Templates)), usesPack)
}

// stagesOfPackTemplates are the ids of the stages, as written, of a flow that takes templates from stage packs, an empty
// list when it has no stages; nil for any other flow.
func stagesOfPackTemplates(doc *yaml.Node) []string {
	f, _ := decodeFlow(doc)
	if !f.takesPackTemplates() {
		return nil
	}
	ids := make([]string, len(f.Stages))
	for i, stage := range f.Stages {
		id := stage[keyID]
		ids[i] = resolveAlias(&id).Value
	}
	return ids
}

var errTemplatesMerged = errors.New("templates: a flow that takes templates from stage packs writes them directly in templates, not through a merge key")

// writtenFlow is what of a flow may use packs, read the flow parser's way: a use that only a merge key or an alias
// brings in is seen as well.
type writtenFlow struct {
	Stages        []map[string]yaml.Node          `yaml:"stages"`
	Templates     map[string]map[string]yaml.Node `yaml:"templates"`
	TemplatesFrom yaml.Node                       `yaml:"templates_from"`
}

// decodeFlow is false for a flow that does not decode, which the flow parser rejects itself.
func decodeFlow(doc *yaml.Node) (writtenFlow, bool) {
	var f writtenFlow
	if doc.Decode(&f) != nil {
		return writtenFlow{}, false
	}
	return f, true
}

// usesPack is true for a stage with use, and for one with with, which only a pack can take.
func usesPack(stage map[string]yaml.Node) bool {
	_, use := stage[keyUse]
	_, with := stage[keyWith]
	return use || with
}

// rootMapping is the flow's top-level mapping, or nil.
func rootMapping(doc *yaml.Node) *yaml.Node {
	if len(doc.Content) == 0 || resolveAlias(doc.Content[0]).Kind != yaml.MappingNode {
		return nil
	}
	return resolveAlias(doc.Content[0])
}

// stageList is the stages sequence written in the flow's top-level mapping, or nil.
func stageList(doc *yaml.Node) *yaml.Node {
	root := rootMapping(doc)
	if root == nil {
		return nil
	}
	list := valueOf(root, "stages")
	if list == nil || resolveAlias(list).Kind != yaml.SequenceNode {
		return nil
	}
	return resolveAlias(list)
}

// templateSlot is where the flow's templates mapping holds the template name, nil when it is not written there.
func templateSlot(doc *yaml.Node, name string) **yaml.Node {
	root := rootMapping(doc)
	if root == nil {
		return nil
	}
	templates := valueOf(root, keyTemplates)
	if templates == nil {
		return nil
	}
	m := resolveAlias(templates)
	for j := 0; j+1 < len(m.Content); j += 2 {
		if m.Content[j].Value == name {
			return &m.Content[j+1]
		}
	}
	return nil
}

// checkAliases requires every alias of the expanded flow to follow its anchor: an anchor inside use, with or a
// replaced field is gone from it.
func checkAliases(n *yaml.Node, anchors map[string]bool) error {
	if n.Kind == yaml.AliasNode {
		if !anchors[n.Value] {
			return fmt.Errorf("alias *%s (line %d) refers to an anchor in a field a stage pack replaces (use, with, templates_from, a pack field, or one a continued run keeps as recorded); write the value out", n.Value, n.Line)
		}
		return nil
	}
	if n.Anchor != "" {
		anchors[n.Anchor] = true
	}
	for _, c := range n.Content {
		if err := checkAliases(c, anchors); err != nil {
			return err
		}
	}
	return nil
}

// maxCopiedNodes bounds the YAML nodes one expansion copies: aliases are expanded, and nested aliases could
// otherwise grow without limit.
const maxCopiedNodes = 100_000

// packVersion is the snapshot a pack name was first loaded at, to refuse a second one.
type packVersion struct {
	snapshot pipeline.Snapshot
	version  string
	source   pipeline.Source
	stage    string
}

type expander struct {
	flowDir string
	load    packLoader
	// known are the stages of an earlier expansion the flow is read again for, nil for a first one.
	known    []StageRecord
	left     int
	versions map[string]packVersion
	// owners maps a recipe or profile name to the pack that defines it.
	owners map[string]string
	out    Resolved
}

// pair is one key and value of a stage mapping.
type pair struct {
	key, value *yaml.Node
}

// useSite is a stage or a template as the flow writes it next to use.
type useSite struct {
	at string
	id string
	// writtenID is id before parameters, as the flow wrote it.
	writtenID string
	use       *yaml.Node
	with      *yaml.Node
	fields    []pair // every key but use and with, in the order written
	comments  *yaml.Node
}

// expand turns a stage or a template that uses a pack into an ordinary one. rec, for a continued run, is what it
// recorded there: its use, with and overrides are taken, and its source, wherever the flow file is now.
func (x *expander) expand(use packUse, rec *StageRecord) (*yaml.Node, error) {
	written := use.written()
	var text string
	var src pipeline.Source
	var recorded *yaml.Node
	var err error
	if rec != nil {
		if recorded, err = rec.siteNode(); err != nil {
			return nil, fmt.Errorf("%s: %w", use.at, err)
		}
		written, text, src = continuedSite(recorded, written, use.flowKeys()), rec.Site, rec.Source
	} else if text, err = siteText(written); err != nil {
		return nil, fmt.Errorf("%s: %w", use.at, err)
	}
	site, err := readUseSite(use, written)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		if src, err = x.sourceOf(site.use); err != nil {
			return nil, fmt.Errorf("%s: %w", site.at, err)
		}
	}
	pack, err := x.load(src)
	if err != nil {
		return nil, fmt.Errorf("%s: stage pack %s: %w", site.at, describeSource(src), err)
	}
	// The stage id is the flow's, not the pack's name: an error from here on names the pack.
	inPack := func(err error) error {
		return fmt.Errorf("%s: stage pack %s: %w", site.at, describePack(packRecord(pack, src)), err)
	}
	params, applied, err := bindParams(pack.Manifest.Params, site.with)
	if err != nil {
		return nil, inPack(err)
	}
	sub := substitution{params: params, packDir: pack.Snapshot.Dir, left: &x.left}
	flowFields, err := sub.overrides(site.fields)
	if err != nil {
		return nil, inPack(err)
	}
	if use.template == "" {
		site.expandedID(flowFields)
	}
	if err := x.addPack(pack, src, site.id); err != nil {
		return nil, fmt.Errorf("%s: %w", site.at, err)
	}
	packFields, err := sub.fields(&pack.Manifest.Stage)
	if err != nil {
		return nil, inPack(err)
	}
	if use.template != "" {
		packFields = describedByPack(packFields, pack.Manifest.Description)
	}
	fromFlow := keysOf(flowFields)
	if err := checkStageType(keysOf(packFields), fromFlow); err != nil {
		return nil, inPack(err)
	}
	packFields = slices.DeleteFunc(packFields, func(p pair) bool { return slices.Contains(fromFlow, p.key.Value) })
	if err := pinSkillsDirs(pack.Snapshot.Dir, packFields); err != nil {
		return nil, inPack(err)
	}

	stage := &yaml.Node{
		Kind:        yaml.MappingNode,
		Tag:         "!!map",
		HeadComment: strings.TrimSpace(site.comments.HeadComment + "\nfrom stage pack " + describePack(x.recordOf(src))),
		LineComment: site.comments.LineComment,
		FootComment: site.comments.FootComment,
	}
	for _, p := range append(flowFields, packFields...) {
		stage.Content = append(stage.Content, p.key, p.value)
	}
	x.out.Stages = append(x.out.Stages, StageRecord{ID: site.id, Source: src, Params: applied, FromPack: keysOf(packFields), FromFlow: fromFlow, SiteID: site.writtenID, Site: text,
		FromLibrary: x.out.fromLibrary[use.template] != "" || rec != nil && rec.FromLibrary})
	return stage, nil
}

// describedByPack gives a template whose pack does not describe its stage the description of the pack: the stage that
// writes a stage plan chooses a template by it.
func describedByPack(fields []pair, description string) []pair {
	if description == "" || slices.Contains(keysOf(fields), keyDescription) {
		return fields
	}
	return append(fields, pair{textNode(keyDescription), textNode(description)})
}

// sourceOf is the source use names. A flow read again keeps the source found for the same use: a use under ~ names the
// host's home also in its container.
func (x *expander) sourceOf(use *yaml.Node) (pipeline.Source, error) {
	for _, s := range x.known {
		if site, err := s.siteNode(); err == nil && sameValue(use, valueOf(site, keyUse)) {
			return s.Source, nil
		}
	}
	return ParseSource(use, x.flowDir)
}

// expandedID takes the id the parser gets, which a parameter may build, for the records and the errors.
func (site *useSite) expandedID(fields []pair) {
	for _, f := range fields {
		if v := resolveAlias(f.value); f.key.Value == keyID && v.Kind == yaml.ScalarNode {
			site.id, site.at = v.Value, fmt.Sprintf("stage %q", v.Value)
		}
	}
}

// readUseSite reads the stage or template m written at use and checks what only the flow can get wrong.
func readUseSite(use packUse, m *yaml.Node) (useSite, error) {
	site := useSite{at: use.at, id: use.template, writtenID: use.template, comments: m}
	if m.Kind != yaml.MappingNode {
		return site, fmt.Errorf("%s: a stage that uses a pack must be a mapping", site.at)
	}
	if id := writtenID(m); id != "" && use.template == "" {
		site.id, site.writtenID, site.at = id, id, fmt.Sprintf("stage %q", id)
	}
	// A duplicate key never gets here: the flow parser's own decoding of the stages refused it first.
	rest := &yaml.Node{Kind: yaml.MappingNode}
	for j := 0; j+1 < len(m.Content); j += 2 {
		key, value := m.Content[j], m.Content[j+1]
		switch key.Value {
		case mergeKey:
			return site, fmt.Errorf("%s: a merge key (<<) cannot bring fields into a stage that uses a pack; write them out", site.at)
		case keyUse:
			site.use = value
		case keyWith:
			site.with = value
		default:
			site.fields = append(site.fields, pair{key, value})
			rest.Content = append(rest.Content, key, value)
		}
	}
	switch {
	case site.use == nil:
		return site, fmt.Errorf("%s: with sets the parameters of a stage pack and needs use", site.at)
	case site.id == "":
		return site, fmt.Errorf("%s: id is required where a flow uses a pack", site.at)
	}
	return site, pipeline.CheckKeys(site.at, rest, reflect.TypeFor[flow.Stage]())
}

// addPack records that the stage stageID uses pack p from src, refusing a second version of a pack name and a recipe
// two packs define.
func (x *expander) addPack(p Pack, src pipeline.Source, stageID string) error {
	m := p.Manifest
	if v, ok := x.versions[m.Name]; ok && v.snapshot.SHA256 != p.Snapshot.SHA256 {
		return fmt.Errorf("use: stage pack %s is used in two versions: stage %q has %s, %s (sha256:%.12s), stage %q has %s, %s (sha256:%.12s); a flow uses one version of a pack",
			m.Name, v.stage, v.version, describeSource(v.source), v.snapshot.SHA256, stageID, m.Version, describeSource(src), p.Snapshot.SHA256)
	} else if !ok {
		x.versions[m.Name] = packVersion{snapshot: p.Snapshot, version: m.Version, source: src, stage: stageID}
		if err := x.addLayer(m.Name, p.Layer); err != nil {
			return err
		}
	}
	i := slices.IndexFunc(x.out.Packs, func(r PackRecord) bool { return r.Source == src })
	if i < 0 {
		x.out.Packs = append(x.out.Packs, packRecord(p, src))
		i = len(x.out.Packs) - 1
	}
	x.out.Packs[i].Stages = append(x.out.Packs[i].Stages, stageID)
	return nil
}

// addLayer joins the recipes and profiles of the pack name; the prefix rule keeps packs apart unless one pack's name
// starts with another's.
func (x *expander) addLayer(name string, l pipeline.Layer) error {
	if x.owners == nil {
		x.owners = map[string]string{}
		x.out.layer = pipeline.Layer{Origin: pipeline.OriginPackage, Agents: map[string]config.AgentRecipe{}, Profiles: map[string]config.ProfileConfig{}}
	}
	for _, command := range slices.Sorted(maps.Keys(l.Agents)) {
		if owner, taken := x.owners["docker.agents."+command]; taken {
			return fmt.Errorf("docker.agents.%s is defined by stage packs %s and %s", command, owner, name)
		}
		x.owners["docker.agents."+command] = name
		x.out.layer.Agents[command] = l.Agents[command]
	}
	for _, id := range slices.Sorted(maps.Keys(l.Profiles)) {
		if owner, taken := x.owners["collaboration.profiles."+id]; taken {
			return fmt.Errorf("collaboration.profiles.%s is defined by stage packs %s and %s", id, owner, name)
		}
		x.owners["collaboration.profiles."+id] = name
		x.out.layer.Profiles[id] = l.Profiles[id]
	}
	return nil
}

// packRecord is the record of pack p loaded from src, before any stage uses it.
func packRecord(p Pack, src pipeline.Source) PackRecord {
	return PackRecord{Name: p.Manifest.Name, Version: p.Manifest.Version, Source: src, Commit: p.Commit, Snapshot: p.Snapshot}
}

func (x *expander) recordOf(src pipeline.Source) PackRecord {
	i := slices.IndexFunc(x.out.Packs, func(r PackRecord) bool { return r.Source == src })
	return x.out.Packs[i]
}

// bindParams gives every declared parameter its value: the one in with, else the default.
func bindParams(decl Params, with *yaml.Node) (map[string]*yaml.Node, []ParamValue, error) {
	given := map[string]*yaml.Node{}
	if with != nil {
		w := resolveAlias(with)
		if w.Kind != yaml.MappingNode {
			return nil, nil, errors.New("with: must be a mapping of parameter names to values")
		}
		for i := 0; i+1 < len(w.Content); i += 2 {
			name, value := w.Content[i].Value, resolveAlias(w.Content[i+1])
			p, declared := decl[name]
			switch {
			case given[name] != nil:
				return nil, nil, fmt.Errorf("with.%s: duplicate key", name)
			case !declared:
				return nil, nil, fmt.Errorf("with.%s: the pack declares no parameter %s (declared: %s)", name, name, strings.Join(slices.Sorted(maps.Keys(decl)), ", "))
			case valueType(value) != p.Type:
				return nil, nil, fmt.Errorf("with.%s: want %s, got %s", name, p.Type, valueType(value))
			}
			given[name] = value
		}
	}
	values := make(map[string]*yaml.Node, len(decl))
	applied := make([]ParamValue, 0, len(decl))
	for _, name := range slices.Sorted(maps.Keys(decl)) {
		value, fromFlow := given[name]
		if !fromFlow {
			def := decl[name].Default
			if def.Kind == 0 {
				return nil, nil, fmt.Errorf("with.%s is required: the pack gives it no default", name)
			}
			value = resolveAlias(&def)
		}
		values[name] = value
		applied = append(applied, ParamValue{Name: name, Value: yamlText(value), Default: !fromFlow})
	}
	return values, applied, nil
}

// yamlText renders a parameter value on one line.
func yamlText(v *yaml.Node) string {
	if v.Kind == yaml.ScalarNode && strings.ContainsAny(v.Value, "\r\n") {
		return strconv.Quote(v.Value)
	}
	if v.Kind == yaml.ScalarNode {
		return v.Value
	}
	flat := *v
	flat.Style = yaml.FlowStyle
	text, err := yaml.Marshal(&flat)
	if err != nil {
		return v.Value
	}
	return strings.TrimSpace(string(text))
}

// pinSkillsDirs points the library paths of the pack fields the stage keeps at the pack's snapshot, as a pipeline's
// are pinned to the pipeline's.
func pinSkillsDirs(snapshotDir string, fields []pair) error {
	pin := func(at string, m *yaml.Node) error {
		for i := 0; i+1 < len(m.Content); i += 2 {
			dir := m.Content[i+1]
			if m.Content[i].Value != keySkillsDir || dir.Kind != yaml.ScalarNode || dir.ShortTag() != strTag || dir.Value == "" {
				continue
			}
			abs, err := pinPackDir(snapshotDir, dir.Value)
			if err != nil {
				return fmt.Errorf("%s.%s: %w", at, keySkillsDir, err)
			}
			dir.Value = abs
		}
		return nil
	}
	for _, f := range fields {
		switch {
		case f.key.Value == keySkillsDir:
			if err := pin(kindStage, &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{f.key, f.value}}); err != nil {
				return err
			}
		case f.key.Value == keyHelpers && f.value.Kind == yaml.MappingNode:
			if err := pin(kindStage+"."+keyHelpers, f.value); err != nil {
				return err
			}
		case f.key.Value == keyHelpers && f.value.Kind == yaml.SequenceNode:
			for i, item := range f.value.Content {
				if item.Kind != yaml.MappingNode {
					continue
				}
				if err := pin(fmt.Sprintf("%s.%s[%d]", kindStage, keyHelpers, i), item); err != nil {
					return err
				}
			}
		default:
			// Other fields hold no library path of the pack.
		}
	}
	return nil
}

// pinPackDir requires a library of the pack to be a directory of its snapshot. Unlike a pipeline's, an absolute path
// (one built from ${pack.dir}) is no exception: the flow, not the pack, chooses libraries outside it.
func pinPackDir(snapshotDir, dir string) (string, error) {
	if filepath.IsAbs(dir) {
		rel, err := filepath.Rel(snapshotDir, dir)
		if err != nil || !inside(snapshotDir, dir) {
			return "", fmt.Errorf("%q is outside the pack; the flow can set a skills_dir of its own", dir)
		}
		dir = rel
	}
	return pipeline.PinSkillsDir(snapshotDir, dir)
}

// checkStageType keeps the stage type the pack chose: a script stage runs no agent and an agent stage no script.
func checkStageType(packKeys, flowKeys []string) error {
	agentKeys := []string{"agents", "plan"}
	packAgent := slices.ContainsFunc(agentKeys, func(k string) bool { return slices.Contains(packKeys, k) })
	switch {
	case slices.Contains(packKeys, keyScript):
		for _, k := range agentKeys {
			if slices.Contains(flowKeys, k) {
				return fmt.Errorf("the pack is a script stage (script); the flow cannot give it %s", k)
			}
		}
	case packAgent && slices.Contains(flowKeys, keyScript):
		return errors.New("the pack is an agent stage (agents or plan); the flow cannot give it a script")
	default:
		// A pack that sets neither leaves the type to the flow.
	}
	return nil
}

func keysOf(fields []pair) []string {
	keys := make([]string, len(fields))
	for i, f := range fields {
		keys[i] = f.key.Value
	}
	return keys
}

func describeSource(s pipeline.Source) string {
	if s.Kind == pipeline.SourceLocal {
		return "local " + s.Location
	}
	text := "git " + s.Location
	if s.Subdir != "" {
		text += "//" + s.Subdir
	}
	return text + "@" + s.Ref
}

// describePack names a pack version the way a user can find it again.
func describePack(r PackRecord) string {
	text := fmt.Sprintf("%s %s, %s", r.Name, r.Version, describeSource(r.Source))
	if r.Commit != "" {
		text += fmt.Sprintf(", commit %.12s", r.Commit)
	}
	return text + fmt.Sprintf(", sha256:%.12s", r.Snapshot.SHA256)
}
