package stagepack

import (
	"bytes"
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
)

// Options say where a resolution takes the packs from.
type Options struct {
	// CacheRoot holds the pack snapshots and Git clones.
	CacheRoot string
	// Within, when set, is the only directory a local pack may lie in: the snapshot of the pipeline whose flow uses
	// it, which holds nothing but the pipeline's declared resources.
	Within string
	// Continue, when set, names the run directory a start of the flow continues, given the name the flow declares;
	// "" starts a new run. A run that recorded its stage packs continues on them.
	Continue func(flowName string) string
	// Pinned are packs an earlier run of the same pipeline commit recorded: a Git pack among them takes the recorded
	// commit instead of resolving its ref again; a continued run that recorded no packs takes them as its own.
	Pinned []PackRecord
	// Handed is the flow as another afm process expanded it (HandOver): the container of a Docker run takes the
	// host's as it is, resolving and fetching nothing.
	Handed []byte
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

// StageRecord tells where the fields of a stage that uses a pack came from.
type StageRecord struct {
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
	// Packs and Stages are empty for a flow that uses no pack.
	Packs  []PackRecord
	Stages []StageRecord
	// data is what the flow parser reads: the expanded flow, or the flow file itself when it uses no pack.
	data  []byte
	layer pipeline.Layer
	// continued is the run the flow was expanded to continue; nil for a new run.
	continued *continuation
}

// Bytes is the flow as afm parses it: the expanded flow, or the flow file's own bytes when it uses no pack.
func (r Resolved) Bytes() []byte { return r.data }

// usesPacks tells a flow afm parses as written from one it expands.
func (r Resolved) usesPacks() bool { return len(r.Stages) > 0 }

// packLoader reads the pack a use names.
type packLoader func(src pipeline.Source) (Pack, error)

// Resolve expands each stage of the flow file that uses a pack at the pack's current version (an unpinned ref resolved
// again, a folder snapshotted again), or as recorded for a start that continues a run (see continue.go).
func Resolve(ctx context.Context, flowPath string, opts Options) (Resolved, error) {
	if opts.Handed != nil {
		return takeOver(flowPath, opts.Handed)
	}
	data, err := os.ReadFile(flowPath)
	if err != nil {
		// The flow parser reports an unreadable file the way it always has.
		return Resolved{FlowPath: flowPath}, nil
	}
	doc, ok := parseDoc(data)
	if !ok {
		return Resolved{FlowPath: flowPath, data: data}, nil
	}
	if opts.Continue != nil {
		if runDir := opts.Continue(declaredName(doc)); runDir != "" {
			c, err := openContinuation(ctx, runDir, opts)
			if err != nil {
				return Resolved{}, err
			}
			if c != nil {
				c.flow = data
				return c.expand(flowPath, data, doc, nil)
			}
			if len(opts.Pinned) > 0 {
				return continueBound(ctx, runDir, flowPath, data, doc, opts)
			}
		}
	}
	return expandDoc(flowPath, data, doc, opts.loader(ctx), nil, nil)
}

// loader reads the current version of a pack a use names; a pinned Git pack is read at its recorded commit.
func (opts Options) loader(ctx context.Context) packLoader {
	return func(src pipeline.Source) (Pack, error) {
		if src.Kind == pipeline.SourceLocal && opts.Within != "" && !inside(opts.Within, src.Location) {
			return Pack{}, errors.New("the pack is outside the pipeline package; a pipeline flow uses packs from its own resources")
		}
		if opts.CacheRoot == "" {
			return Pack{}, errors.New("no cache directory for stage pack snapshots")
		}
		if i := slices.IndexFunc(opts.Pinned, func(p PackRecord) bool { return p.Source == src && p.Commit != "" }); i >= 0 {
			return pinnedPack(ctx, opts.Pinned[i], opts.CacheRoot)
		}
		return Load(ctx, src, opts.CacheRoot, "")
	}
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
	return resolveFile(flowPath, pinned(start.Packs), start.Stages)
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
	return expandDoc(path, data, doc, pinned(start.Packs), nil, start.Stages)
}

func pinned(packs []PackRecord) packLoader {
	return func(src pipeline.Source) (Pack, error) {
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
	}
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != parentDir && !strings.HasPrefix(rel, parentDir+string(filepath.Separator))
}

const parentDir = ".."

func resolveFile(flowPath string, load packLoader, known []StageRecord) (Resolved, error) {
	data, err := os.ReadFile(flowPath)
	if err != nil {
		// The flow parser reports an unreadable file the way it always has.
		return Resolved{FlowPath: flowPath}, nil
	}
	doc, ok := parseDoc(data)
	if !ok {
		return Resolved{FlowPath: flowPath, data: data}, nil
	}
	return expandDoc(flowPath, data, doc, load, nil, known)
}

// expandDoc expands the stages of doc, the flow data, that use a pack; c, for a continued run, holds the stages it
// recorded, and known the stages of the expansion the flow is read again for.
func expandDoc(flowPath string, data []byte, doc *yaml.Node, load packLoader, c *continuation, known []StageRecord) (Resolved, error) {
	plain := Resolved{FlowPath: flowPath, data: data}
	uses := packStages(doc)
	if len(uses) == 0 {
		return plain, nil
	}
	list := stageList(doc)
	if list == nil || len(list.Content) != len(uses) {
		return Resolved{}, errors.New("stages: a flow that uses stage packs writes its stages list directly, not through a merge key")
	}
	abs, err := filepath.Abs(flowPath)
	if err != nil {
		return Resolved{}, err
	}
	x := &expander{
		flowDir:  filepath.Dir(abs),
		load:     load,
		known:    known,
		left:     maxCopiedNodes,
		versions: map[string]packVersion{},
		out:      Resolved{FlowPath: flowPath},
	}
	var recorded []int // per stage, the recorded stage it continues; -1 for none
	if c != nil {
		written, _ := writtenSites(doc)
		recorded = c.matchSites(written)
	}
	for i, used := range uses {
		if !used {
			continue
		}
		var rec *StageRecord
		if recorded != nil && recorded[i] >= 0 {
			rec = &c.stages[recorded[i]]
		}
		stage, err := x.expand(i, list.Content[i], rec)
		if err != nil {
			return Resolved{}, err
		}
		list.Content[i] = stage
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
	x.out.data = buf.Bytes()
	return x.out, nil
}

// packStages reports, per stage as the flow parser reads the stages, whether it uses a pack; nil when none does.
func packStages(doc *yaml.Node) []bool {
	stages := decodeStages(doc)
	if !slices.ContainsFunc(stages, usesPack) {
		return nil
	}
	uses := make([]bool, len(stages))
	for i, stage := range stages {
		uses[i] = usesPack(stage)
	}
	return uses
}

// decodeStages reads the stages the flow parser's way, so a use that only a merge key or an alias brings in is seen
// as well; nil when the flow does not decode.
func decodeStages(doc *yaml.Node) []map[string]yaml.Node {
	var parsed struct {
		Stages []map[string]yaml.Node `yaml:"stages"`
	}
	if doc.Decode(&parsed) != nil {
		return nil
	}
	return parsed.Stages
}

// usesPack is true for a stage with use, and for one with with, which only a pack can take.
func usesPack(stage map[string]yaml.Node) bool {
	_, use := stage[keyUse]
	_, with := stage[keyWith]
	return use || with
}

// stageList is the stages sequence written in the flow's top-level mapping, or nil.
func stageList(doc *yaml.Node) *yaml.Node {
	if len(doc.Content) == 0 {
		return nil
	}
	root := resolveAlias(doc.Content[0])
	if root.Kind != yaml.MappingNode {
		return nil
	}
	var list *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "stages" {
			list = resolveAlias(root.Content[i+1])
		}
	}
	if list == nil || list.Kind != yaml.SequenceNode {
		return nil
	}
	return list
}

// checkAliases requires every alias of the expanded flow to follow its anchor: an anchor inside use, with or a
// replaced field is gone from it.
func checkAliases(n *yaml.Node, anchors map[string]bool) error {
	if n.Kind == yaml.AliasNode {
		if !anchors[n.Value] {
			return fmt.Errorf("alias *%s (line %d) refers to an anchor in a field a stage pack replaces (use, with, a pack field, or one a continued run keeps as recorded); write the value out", n.Value, n.Line)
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

// useSite is a stage as the flow writes it next to use.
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

// expand turns the i-th stage, which uses a pack, into an ordinary stage. rec, for a continued run, is the stage it
// recorded there: its use, with and overrides are taken, and its source, wherever the flow file is now.
func (x *expander) expand(i int, item *yaml.Node, rec *StageRecord) (*yaml.Node, error) {
	written := resolveAlias(item)
	var text string
	var src pipeline.Source
	var recorded *yaml.Node
	var err error
	if rec != nil {
		if recorded, err = rec.siteNode(); err != nil {
			return nil, fmt.Errorf("stages[%d]: %w", i, err)
		}
		written, text, src = continuedSite(recorded, written), rec.Site, rec.Source
	} else if text, err = siteText(written); err != nil {
		return nil, fmt.Errorf("stages[%d]: %w", i, err)
	}
	site, err := readUseSite(i, written)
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
	site.expandedID(flowFields)
	if err := x.addPack(pack, src, site.id); err != nil {
		return nil, fmt.Errorf("%s: %w", site.at, err)
	}
	packFields, err := sub.fields(&pack.Manifest.Stage)
	if err != nil {
		return nil, inPack(err)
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
	x.out.Stages = append(x.out.Stages, StageRecord{ID: site.id, Source: src, Params: applied, FromPack: keysOf(packFields), FromFlow: fromFlow, SiteID: site.writtenID, Site: text})
	return stage, nil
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

// readUseSite reads the use-site stage m, the i-th of the flow, and checks what only the flow can get wrong.
func readUseSite(i int, m *yaml.Node) (useSite, error) {
	site := useSite{at: fmt.Sprintf("stages[%d]", i), comments: m}
	if m.Kind != yaml.MappingNode {
		return site, fmt.Errorf("%s: a stage that uses a pack must be a mapping", site.at)
	}
	if id := writtenID(m); id != "" {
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
