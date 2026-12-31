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

type Options struct {
	CacheRoot string
	// When set, the only directory a local pack may lie in: the pipeline snapshot, declared resources only.
	Within string
	// Names the run a start continues, "" for a new one. stageIDs ask also for a run that fixed templates but recorded no
	// packs; nil does not ask, an empty list does.
	Continue func(flowName string, stageIDs []string) string
	// A pinned Git pack takes the recorded commit; a continued run without records takes them as its own.
	Pinned []PackRecord
	// Not listed again.
	PinnedLibraries []LibraryRecord
	// The flow another afm process expanded (HandOver), taken as is: nothing is resolved or fetched.
	Handed []byte
	// nil reads it from its path.
	Data []byte
}

// One record per source.
type PackRecord struct {
	Name     string            `json:"name"`
	Version  string            `json:"version"`
	Source   pipeline.Source   `json:"source"`
	Commit   string            `json:"commit,omitempty"`
	Snapshot pipeline.Snapshot `json:"snapshot"`
	Stages   []string          `json:"stages"`
}

type StageRecord struct {
	ID     string          `json:"id"`
	Source pipeline.Source `json:"source"`
	Params []ParamValue    `json:"params,omitempty"`
	// In written order; use and with are not fields.
	FromPack []string `json:"from_pack"`
	FromFlow []string `json:"from_flow"`
	// Before parameters; Site is the whole stage as YAML, expanded again on the recorded snapshot.
	SiteID      string `json:"site_id"`
	Site        string `json:"site"`
	FromLibrary bool   `json:"from_library,omitempty"`
}

// As YAML text.
type ParamValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Left to the pack's default.
	Default bool `json:"default,omitempty"`
}

type Resolved struct {
	FlowPath string
	// Empty for a flow that uses no pack.
	Packs     []PackRecord
	Stages    []StageRecord
	Libraries []LibraryRecord
	// The expanded flow, or the flow file itself when it uses no pack.
	data     []byte
	expanded bool
	layer    pipeline.Layer
	// By template id in Stages.
	fromLibrary map[string]string
	// nil for a new run.
	continued *continuation
}

// The flow does not name the pack of a library template itself.
func (r Resolved) libraryHint(id string) string {
	entry := r.fromLibrary[id]
	if entry == "" {
		return ""
	}
	return fmt.Sprintf("; the template comes from %s: leave its pack out with pick there, or declare the template in templates, with use and with", entry)
}

func (r Resolved) Bytes() []byte { return r.data }

// Also false for a continued run that recorded no packs.
func (r Resolved) HasPacks() bool { return len(r.Packs) > 0 || r.expanded }

// "" when it took the current packs.
func (r Resolved) ContinuedRun() string {
	if r.continued == nil {
		return ""
	}
	return filepath.Base(r.continued.runDir)
}

// For a continued run, the recorded ones.
func (r Resolved) HasPackTemplates() bool { return slices.ContainsFunc(r.Stages, isTemplate) }

type packLoader func(src pipeline.Source) (Pack, error)

type libraryReader func(use *yaml.Node, flowDir string) (LibraryRecord, error)

type sources struct {
	pack    packLoader
	library libraryReader
}

// At the current pack version, or as recorded for a start that continues a run.
func Resolve(ctx context.Context, flowPath string, opts Options) (Resolved, error) {
	if opts.Handed != nil {
		return takeOver(flowPath, opts.Handed)
	}
	data := opts.Data
	if data == nil {
		var err error
		if data, err = os.ReadFile(flowPath); err != nil {
			// The flow parser reports an unreadable file.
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

// A pinned Git pack is read at its recorded commit; a Git library's packs all at the commit it was listed at.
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

// what names the source in the error.
func (opts Options) check(src pipeline.Source, what string) error {
	if src.Kind == pipeline.SourceLocal && opts.Within != "" && !inside(opts.Within, src.Location) {
		return fmt.Errorf("%s is outside the pipeline package; a pipeline flow uses packs from its own resources", what)
	}
	if opts.CacheRoot == "" {
		return errors.New("no cache directory for stage pack snapshots")
	}
	return nil
}

func declaredName(doc *yaml.Node) string {
	var head struct {
		Name string `yaml:"name"`
	}
	_ = doc.Decode(&head)
	return head.Name
}

// false for data the flow parser rejects itself.
func parseDoc(data []byte) (*yaml.Node, bool) {
	var doc yaml.Node
	return &doc, yaml.Unmarshal(data, &doc) == nil
}

// Nothing is fetched again, so later pack edits are not seen; a source not among start's is an error.
func ResolvePinned(flowPath string, start Resolved) (Resolved, error) {
	return resolveFile(flowPath, pinned(start), start.Stages)
}

// For the run start was expanded for, on its snapshots. data, when not nil, is what the caller read from path.
func ResolveAgain(path string, data []byte, start Resolved) (Resolved, error) {
	if data == nil {
		var err error
		if data, err = os.ReadFile(path); err != nil {
			// The flow parser reports an unreadable file.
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

// Whatever became of their sources.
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
		// The flow parser reports an unreadable file.
		return Resolved{FlowPath: flowPath}, nil
	}
	doc, ok := parseDoc(data)
	if !ok {
		return Resolved{FlowPath: flowPath, data: data}, nil
	}
	return expandDoc(flowPath, data, doc, from, nil, known)
}

// c holds the records of a continued run, known those of the expansion being read again.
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
	recorded := make([]*StageRecord, len(uses)) // nil for none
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

type packUse struct {
	// Takes the ordinary stage.
	slot **yaml.Node
	// For errors about a stage without an id.
	at string
	// The flow.TemplateID; "" for a stage, which writes its id itself.
	template string
}

func (u packUse) written() *yaml.Node { return resolveAlias(*u.slot) }

func (u packUse) writtenID() string { return cmp.Or(u.template, writtenID(u.written())) }

// Stages first, then templates.
func packUses(doc *yaml.Node) ([]packUse, error) {
	f, _ := decodeFlow(doc)
	stages, err := f.stageUses(doc)
	if err != nil {
		return nil, err
	}
	templates, err := f.templateUses(doc)
	return append(stages, templates...), err
}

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

func (f writtenFlow) takesPackTemplates() bool {
	return f.libraries() != nil || slices.ContainsFunc(slices.Collect(maps.Values(f.Templates)), usesPack)
}

// As written; nil for a flow that takes no templates from packs.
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

// Decoded like the flow parser, so a use brought in by a merge key or alias is seen.
type writtenFlow struct {
	Stages        []map[string]yaml.Node          `yaml:"stages"`
	Templates     map[string]map[string]yaml.Node `yaml:"templates"`
	TemplatesFrom yaml.Node                       `yaml:"templates_from"`
}

// The flow parser rejects such a flow itself.
func decodeFlow(doc *yaml.Node) (writtenFlow, bool) {
	var f writtenFlow
	if doc.Decode(&f) != nil {
		return writtenFlow{}, false
	}
	return f, true
}

// with alone counts: only a pack can take it.
func usesPack(stage map[string]yaml.Node) bool {
	_, use := stage[keyUse]
	_, with := stage[keyWith]
	return use || with
}

func rootMapping(doc *yaml.Node) *yaml.Node {
	if len(doc.Content) == 0 || resolveAlias(doc.Content[0]).Kind != yaml.MappingNode {
		return nil
	}
	return resolveAlias(doc.Content[0])
}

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

// nil when the name is not written there.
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

// An anchor inside use, with or a replaced field is gone from the expanded flow.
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

// Nested aliases could otherwise grow without limit.
const maxCopiedNodes = 100_000

// To refuse a second version of a pack name.
type packVersion struct {
	snapshot pipeline.Snapshot
	version  string
	source   pipeline.Source
	stage    string
}

type expander struct {
	flowDir string
	load    packLoader
	// nil for a first expansion.
	known    []StageRecord
	left     int
	versions map[string]packVersion
	owners   map[string]string
	out      Resolved
}

type pair struct {
	key, value *yaml.Node
}

type useSite struct {
	at string
	id string
	// Before parameters.
	writtenID string
	use       *yaml.Node
	with      *yaml.Node
	fields    []pair // in the order written
	comments  *yaml.Node
}

// rec, for a continued run, gives use, with, overrides and source, wherever the flow file is now.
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
	// The stage id is the flow's, so errors from here name the pack.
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

// The stage that writes a stage plan chooses a template by its description.
func describedByPack(fields []pair, description string) []pair {
	if description == "" || slices.Contains(keysOf(fields), keyDescription) {
		return fields
	}
	return append(fields, pair{textNode(keyDescription), textNode(description)})
}

// A re-read keeps the source found for the same use: a ~ use means the host's home also in its container.
func (x *expander) sourceOf(use *yaml.Node) (pipeline.Source, error) {
	for _, s := range x.known {
		if site, err := s.siteNode(); err == nil && sameValue(use, valueOf(site, keyUse)) {
			return s.Source, nil
		}
	}
	return ParseSource(use, x.flowDir)
}

// A parameter may build the id the parser gets.
func (site *useSite) expandedID(fields []pair) {
	for _, f := range fields {
		if v := resolveAlias(f.value); f.key.Value == keyID && v.Kind == yaml.ScalarNode {
			site.id, site.at = v.Value, fmt.Sprintf("stage %q", v.Value)
		}
	}
}

// Checks what only the flow can get wrong.
func readUseSite(use packUse, m *yaml.Node) (useSite, error) {
	site := useSite{at: use.at, id: use.template, writtenID: use.template, comments: m}
	if m.Kind != yaml.MappingNode {
		return site, fmt.Errorf("%s: a stage that uses a pack must be a mapping", site.at)
	}
	if id := writtenID(m); id != "" && use.template == "" {
		site.id, site.writtenID, site.at = id, id, fmt.Sprintf("stage %q", id)
	}
	// The flow parser's decoding has already refused a duplicate key.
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

// Refuses a second version of a pack name and a recipe two packs define.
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

// The prefix rule keeps packs apart unless one pack's name starts with another's.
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

func packRecord(p Pack, src pipeline.Source) PackRecord {
	return PackRecord{Name: p.Manifest.Name, Version: p.Manifest.Version, Source: src, Commit: p.Commit, Snapshot: p.Snapshot}
}

func (x *expander) recordOf(src pipeline.Source) PackRecord {
	i := slices.IndexFunc(x.out.Packs, func(r PackRecord) bool { return r.Source == src })
	return x.out.Packs[i]
}

// The value in with, else the default.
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

// As a pipeline's are pinned to its snapshot.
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
		}
	}
	return nil
}

// No exception for absolute paths (from ${pack.dir}): only the flow may choose libraries outside the snapshot.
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

// A script stage runs no agent and an agent stage no script.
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

func describePack(r PackRecord) string {
	text := fmt.Sprintf("%s %s, %s", r.Name, r.Version, describeSource(r.Source))
	if r.Commit != "" {
		text += fmt.Sprintf(", commit %.12s", r.Commit)
	}
	return text + fmt.Sprintf(", sha256:%.12s", r.Snapshot.SHA256)
}
