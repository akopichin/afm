package stagepack

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/fsutil"
	"github.com/akopichin/afm/pkg/pipeline"
)

// ProvenanceFile is where a run directory keeps the stage packs its flow was expanded with.
const ProvenanceFile = "stage-packs.json"

const provenanceVersion = 1

// provenance is what a run keeps to continue on its stage packs: the packs, the libraries they came from and every stage
// and template as the flow wrote it.
type provenance struct {
	Version   int             `json:"version"`
	Packs     []PackRecord    `json:"packs"`
	Stages    []StageRecord   `json:"stages"`
	Libraries []LibraryRecord `json:"libraries,omitempty"`
	// AuthRefs are the auth.from references (never values) of the packs' agent recipes by recipe name: afm report
	// masks what they name even when the snapshots are gone.
	AuthRefs map[string]string `json:"auth_refs,omitempty"`
}

// ErrSnapshotMissing marks a continued run whose pack snapshot is gone and cannot be put back here; afm run adds the
// command that continues the run once it is restored.
var ErrSnapshotMissing = errors.New("the snapshot this run started on is missing")

// newRunHint is how a user starts a run on the current pack versions instead of continuing one.
const newRunHint = "or start a new run on the current version instead: add --worktree <new name> to run beside this run, or --worktree-clear to replace it"

// continuation is a run the flow was expanded to continue.
type continuation struct {
	runDir string
	// recorded are the packs as the run recorded them; records name the snapshots this process reads them from, and
	// packs what those hold.
	recorded, records []PackRecord
	packs             []Pack
	stages            []StageRecord
	libraries         []LibraryRecord
	// flow is the flow file as read and within the pipeline snapshot it lies in ("" for any other flow), which
	// Changes compares with the record.
	flow   []byte
	within string
	// unrecorded marks a run without a record of its stage packs: Record writes it.
	unrecorded bool
	// takenOver marks a continuation the host handed over: Changes gives the host's changes (handed) and looks at no
	// source, which the container may not reach.
	takenOver bool
	handed    []Change
}

// openContinuation reads the record of the run in runDir and the snapshots it names; nil for a run without one.
func openContinuation(ctx context.Context, runDir string, opts Options) (*continuation, error) {
	rec, found, err := readProvenance(runDir)
	if err != nil || !found {
		return nil, err
	}
	if opts.CacheRoot == "" {
		return nil, errors.New("no cache directory for stage pack snapshots")
	}
	c := &continuation{runDir: runDir, recorded: rec.Packs, records: slices.Clone(rec.Packs), stages: rec.Stages, libraries: rec.Libraries, within: opts.Within}
	for i, r := range rec.Packs {
		p, err := recordedPack(ctx, r, opts.CacheRoot)
		if err != nil {
			return nil, err
		}
		c.packs = append(c.packs, p)
		c.records[i].Snapshot = p.Snapshot
	}
	return c, nil
}

// expand expands the flow file for the run c continues (known as in expandDoc), with the recipes of every recorded
// pack: the run's frozen stages still run the packs of stages the flow no longer uses.
func (c *continuation) expand(flowPath string, data []byte, doc *yaml.Node, known []StageRecord) (Resolved, error) {
	r, err := expandDoc(flowPath, data, doc, sources{pack: c.load}, c, known)
	if err != nil {
		return Resolved{}, err
	}
	layer, err := joinLayers(c.packs)
	if err != nil {
		return Resolved{}, err
	}
	r.Packs, r.Libraries, r.layer, r.continued = c.records, c.libraries, layer, c
	return r, nil
}

// continueUnrecorded expands the flow for a run without a record of its stage packs; those of the flow now become its
// record, which Changes compares and Record writes. start is nil for a pipeline run, whose binding pinned the packs,
// and an empty record for a run that started without packs: it leaves the flow no pack template.
func continueUnrecorded(ctx context.Context, runDir, flowPath string, data []byte, doc *yaml.Node, opts Options, start *continuation) (Resolved, error) {
	loaded := map[pipeline.Source]Pack{}
	from := opts.sources(ctx)
	load := from.pack
	from.pack = func(src pipeline.Source) (Pack, error) {
		p, err := load(src)
		loaded[src] = p
		return p, err
	}
	r, err := expandDoc(flowPath, data, doc, from, start, nil)
	if err != nil {
		return r, err
	}
	c := &continuation{runDir: runDir, recorded: r.Packs, records: r.Packs, stages: r.Stages, libraries: r.Libraries, flow: data, within: opts.Within, unrecorded: true}
	for _, rec := range r.Packs {
		c.packs = append(c.packs, loaded[rec.Source])
	}
	r.continued = c
	return r, nil
}

// keepTemplates gives the flow the pack templates the run recorded and no other: what a stage of the run may still add
// is fixed when the run starts. It reports whether the flow changed.
func (c *continuation) keepTemplates(doc *yaml.Node) (bool, error) {
	f, ok := decodeFlow(doc)
	root := rootMapping(doc)
	if !ok || root == nil || !f.takesPackTemplates() && !slices.ContainsFunc(c.stages, isTemplate) {
		return false, nil
	}
	// An alias elsewhere in the flow may refer to an anchor in a template left out here.
	if whole := withAliasesExpanded(root); whole != nil {
		*root = *whole
	}
	removeKey(root, keyTemplatesFrom)
	var written struct {
		Templates map[string]yaml.Node `yaml:"templates"`
	}
	if err := doc.Decode(&written); err != nil {
		return false, err
	}
	// The mapping is written anew: templates that came through a merge key cannot be taken out of it one by one.
	templates := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, name := range slices.Sorted(maps.Keys(f.Templates)) {
		if node := written.Templates[name]; !usesPack(f.Templates[name]) {
			setKey(templates, name, &node)
		}
	}
	for _, s := range c.stages {
		if name, ok := strings.CutPrefix(s.ID, flow.TemplateID("")); ok {
			site, err := s.siteNode()
			if err != nil {
				return false, err
			}
			setKey(templates, name, site)
		}
	}
	setKey(root, keyTemplates, templates)
	return true, nil
}

func (c *continuation) load(src pipeline.Source) (Pack, error) {
	i := slices.IndexFunc(c.records, func(r PackRecord) bool { return r.Source == src })
	if i < 0 {
		return Pack{}, errors.New("the run afm continues did not use this pack; a new pack applies to a new run: remove the stage until this run ends, " + newRunHint)
	}
	return c.packs[i], nil
}

// record checks that dir is the run c continues and that its stages find their packs where they were frozen with
// them, then adds changes to the run's feed. Nothing is written into any other run.
func (c *continuation) record(dir string, r Resolved, changes []Change) error {
	if filepath.Base(dir) != filepath.Base(c.runDir) {
		return fmt.Errorf("afm expected to continue run %s, but run %s was opened; nothing was started, run the command again", filepath.Base(c.runDir), filepath.Base(dir))
	}
	for i, p := range c.packs {
		if want := c.recorded[i].Snapshot.Dir; p.Snapshot.Dir != want {
			return fmt.Errorf("stage pack %s: %w at %s, where this run's stages read it (the same content is at %s): restore that directory, %s",
				describePack(c.recorded[i]), ErrSnapshotMissing, want, p.Snapshot.Dir, newRunHint)
		}
	}
	if c.unrecorded {
		if err := recordRun(dir, r); err != nil {
			return err
		}
	}
	return recordChanges(dir, changes)
}

// joinLayers joins the recipes and profiles of packs, once per pack name.
func joinLayers(packs []Pack) (pipeline.Layer, error) {
	x := &expander{}
	joined := map[string]bool{}
	for _, p := range packs {
		if joined[p.Manifest.Name] {
			continue
		}
		joined[p.Manifest.Name] = true
		if err := x.addLayer(p.Manifest.Name, p.Layer); err != nil {
			return pipeline.Layer{}, err
		}
	}
	return x.out.layer, nil
}

// Recorded is what the stopped run in runDir recorded of its stage packs, for a reader such as afm report: the packs
// and, for MergeConfig, their agent recipes with the secret references afm report masks, read from the record alone.
func Recorded(runDir string) Resolved {
	rec, found, err := readProvenance(runDir)
	if err != nil || !found {
		return Resolved{}
	}
	agents := make(map[string]config.AgentRecipe, len(rec.AuthRefs))
	for name, ref := range rec.AuthRefs {
		agents[name] = config.AgentRecipe{Auth: config.RecipeAuth{From: ref}}
	}
	return Resolved{Packs: rec.Packs, layer: pipeline.Layer{Origin: pipeline.OriginPackage, Agents: agents}}
}

// readProvenance reads the record of the run in runDir; false for a run that recorded none.
func readProvenance(runDir string) (provenance, bool, error) {
	path := filepath.Join(runDir, ProvenanceFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return provenance{}, false, nil
	}
	if err != nil {
		return provenance{}, false, fmt.Errorf("read the stage packs of the run: %w", err)
	}
	var rec provenance
	if err := json.Unmarshal(data, &rec); err != nil {
		return provenance{}, false, fmt.Errorf("%s: %w", path, err)
	}
	if rec.Version != provenanceVersion {
		return provenance{}, false, fmt.Errorf("%s has version %d; this afm reads version %d", path, rec.Version, provenanceVersion)
	}
	for _, s := range rec.Stages {
		if !slices.ContainsFunc(rec.Packs, func(p PackRecord) bool { return p.Source == s.Source }) {
			return provenance{}, false, fmt.Errorf("%s: stage %q names a pack the record does not hold", path, s.ID)
		}
	}
	return rec, true, nil
}

// writeProvenance records the stage packs of r in the run directory dir, replacing the file whole: a record cut short
// would stop every later start of the run.
func writeProvenance(dir string, r Resolved) error {
	rec := provenance{Version: provenanceVersion, Packs: r.Packs, Stages: r.Stages, Libraries: r.Libraries}
	for name, recipe := range r.layer.Agents {
		if recipe.Auth.From != "" {
			if rec.AuthRefs == nil {
				rec.AuthRefs = map[string]string{}
			}
			rec.AuthRefs[name] = recipe.Auth.From
		}
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.AtomicWriteFile(filepath.Join(dir, ProvenanceFile), append(data, '\n'), 0o644)
}

var snapshotHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// recordedPack reads the snapshot rec names (see snapshotOf); a missing one is rebuilt from the same content.
func recordedPack(ctx context.Context, rec PackRecord, cacheRoot string) (Pack, error) {
	p, err := snapshotOf(rec, cacheRoot)
	if errors.Is(err, fs.ErrNotExist) {
		if p, err = sameContent(ctx, rec, cacheRoot); err != nil {
			return Pack{}, missingSnapshot(rec, err)
		}
	}
	if err != nil {
		return Pack{}, fmt.Errorf("stage pack %s: %w", describePack(rec), err)
	}
	p.Commit = rec.Commit
	return p, nil
}

// pinnedPack reads a pack a binding pinned: its recorded snapshot while there, else the recorded commit.
func pinnedPack(ctx context.Context, rec PackRecord, cacheRoot string) (Pack, error) {
	p, err := snapshotOf(rec, cacheRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return sameContent(ctx, rec, cacheRoot)
	}
	return p, err
}

// snapshotOf reads the snapshot rec names from the directory the run's stages were frozen with while it holds the
// recorded content, else from the cache at cacheRoot by its hash; fs.ErrNotExist when neither has it.
func snapshotOf(rec PackRecord, cacheRoot string) (Pack, error) {
	if !snapshotHash.MatchString(rec.Snapshot.SHA256) {
		return Pack{}, errors.New("no valid snapshot hash was recorded")
	}
	p, err := loadSnapshot(rec.Snapshot.Dir)
	if err != nil || p.Snapshot.SHA256 != rec.Snapshot.SHA256 {
		p, err = loadSnapshot(filepath.Join(pipeline.SnapshotsRoot(cacheRoot), rec.Snapshot.SHA256))
	}
	p.Commit = rec.Commit
	return p, err
}

// sameContent loads rec's pack from its source with the content rec recorded: a Git pack at the recorded commit,
// never at its ref, which may have moved, and fetched only when the cache lacks it; a local pack from its folder.
func sameContent(ctx context.Context, rec PackRecord, cacheRoot string) (Pack, error) {
	src := rec.Source
	if src.Kind == pipeline.SourceGit {
		if rec.Commit == "" {
			return Pack{}, errors.New("the run recorded no commit")
		}
		src.Ref = rec.Commit
	}
	p, err := Load(ctx, src, cacheRoot, "")
	switch {
	case err != nil:
		return Pack{}, err
	case p.Snapshot.SHA256 == rec.Snapshot.SHA256:
		return p, nil
	case src.Kind == pipeline.SourceGit:
		return Pack{}, fmt.Errorf("commit %.12s now yields content sha256:%.12s", rec.Commit, p.Snapshot.SHA256)
	default:
		return Pack{}, fmt.Errorf("the pack folder now has other content (sha256:%.12s)", p.Snapshot.SHA256)
	}
}

// missingSnapshot says how to get back the snapshot the run started on.
func missingSnapshot(rec PackRecord, cause error) error {
	how := "put the pack folder back as it was when the run started"
	if rec.Source.Kind == pipeline.SourceGit {
		how = fmt.Sprintf("make the repository reachable, so that commit %.12s is fetched again", rec.Commit)
	}
	return fmt.Errorf("stage pack %s: %w and cannot be rebuilt: %v; %s, %s", describePack(rec), ErrSnapshotMissing, cause, how, newRunHint)
}

// flowSiteKeys are the fields a continued run takes from the flow as it is now, not from its record: the links to
// other stages and the budget, which the engine itself reads from the flow file when a run continues.
var flowSiteKeys = []string{"depends_on", "inputs", "budget"}

// flowKeys are the flowSiteKeys of a stage; the engine keeps a template whole, its budget included.
func (u packUse) flowKeys() []string {
	if u.template != "" {
		return nil
	}
	return flowSiteKeys
}

// matchSites gives each use of a pack written now the index of its recorded stage, -1 for none: first by the id it
// expands to, so stages of one id template keep their records wherever they move, then by the id as written, in order.
func (c *continuation) matchSites(written []packUse) []int {
	stages := c.stages
	match := slices.Repeat([]int{-1}, len(written))
	taken := make([]bool, len(stages))
	pass := func(same func(w packUse, s StageRecord) bool) {
		for i, w := range written {
			if match[i] >= 0 {
				continue
			}
			for j, s := range stages {
				if !taken[j] && same(w, s) {
					match[i], taken[j] = j, true
					break
				}
			}
		}
	}
	pass(func(w packUse, s StageRecord) bool { return w.template == "" && c.expandedID(w.written(), s) == s.ID })
	pass(func(w packUse, s StageRecord) bool { return w.writtenID() == s.SiteID })
	return match
}

// expandedID is the id the stage written as w expands to on the pack of rec, its parameters bound as in the first
// expansion; "" when its use names another pack or the id is not a text.
func (c *continuation) expandedID(w *yaml.Node, rec StageRecord) string {
	id := valueOf(w, keyID)
	recorded, err := rec.siteNode()
	if id == nil || err != nil || !sameValue(valueOf(w, keyUse), valueOf(recorded, keyUse)) {
		return ""
	}
	pack, err := c.load(rec.Source)
	if err != nil {
		return ""
	}
	params, _, err := bindParams(pack.Manifest.Params, valueOf(w, keyWith))
	if err != nil {
		return ""
	}
	left := maxExpandedNodes
	v, err := substitution{params: params, packDir: pack.Snapshot.Dir, left: &left}.apply(id, keyID)
	if err != nil || v.Kind != yaml.ScalarNode {
		return ""
	}
	return v.Value
}

// writtenID is the id a stage declares as written, before parameters.
func writtenID(m *yaml.Node) string {
	if v := valueOf(m, keyID); v != nil && resolveAlias(v).Kind == yaml.ScalarNode {
		return resolveAlias(v).Value
	}
	return ""
}

// valueOf is the value of key in the mapping m as written, nil without one.
func valueOf(m *yaml.Node, key string) *yaml.Node {
	for j := 0; j+1 < len(m.Content); j += 2 {
		if m.Content[j].Value == key {
			return m.Content[j+1]
		}
	}
	return nil
}

// siteNode is the stage as the run recorded it.
func (s StageRecord) siteNode() (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(s.Site), &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("the run's record of stage %q cannot be read", s.ID)
	}
	return doc.Content[0], nil
}

// continuedSite is the recorded stage with the fields flowKeys taken from the stage written now. A recorded field the
// flow still writes the same way is the flow's own node, so its anchors keep serving the aliases after it.
func continuedSite(recorded, written *yaml.Node, flowKeys []string) *yaml.Node {
	site := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: written.HeadComment, LineComment: written.LineComment, FootComment: written.FootComment}
	for j := 0; j+1 < len(recorded.Content); j += 2 {
		key, value := recorded.Content[j], recorded.Content[j+1]
		if slices.Contains(flowKeys, key.Value) {
			continue
		}
		if now := valueOf(written, key.Value); now != nil && sameValue(value, now) {
			value = now
		}
		site.Content = append(site.Content, key, value)
	}
	for j := 0; j+1 < len(written.Content); j += 2 {
		if slices.Contains(flowKeys, written.Content[j].Value) {
			site.Content = append(site.Content, written.Content[j], written.Content[j+1])
		}
	}
	return site
}

// sameValue tells whether two YAML values, both present, are written the same, as plain sees them.
func sameValue(a, b *yaml.Node) bool {
	if a == nil || b == nil {
		return false
	}
	av, bv := plain(a), plain(b)
	return av != nil && bv != nil && reflect.DeepEqual(av, bv)
}

// sameUse tells whether two use sites name the same pack with the same parameters and overrides, flowKeys left out.
func sameUse(a, b *yaml.Node, flowKeys []string) bool {
	av, aok := plain(a).(map[string]any)
	bv, bok := plain(b).(map[string]any)
	for _, k := range append([]string{keyID}, flowKeys...) {
		delete(av, k)
		delete(bv, k)
	}
	return aok && bok && reflect.DeepEqual(av, bv)
}

// plain is n for a comparison: a scalar is its tag and text, since a pack takes the text (tags 1.1 and 1.10 decode to
// one number), and a mapping does not keep its order. nil once its aliases expand past maxExpandedNodes.
func plain(n *yaml.Node) any {
	n = withAliasesExpanded(n)
	if n == nil {
		return nil
	}
	var walk func(n *yaml.Node) any
	walk = func(n *yaml.Node) any {
		switch n.Kind {
		case yaml.MappingNode:
			m := make(map[string]any, len(n.Content)/2)
			for i := 0; i+1 < len(n.Content); i += 2 {
				m[n.Content[i].Value] = walk(n.Content[i+1])
			}
			return m
		case yaml.SequenceNode:
			s := make([]any, len(n.Content))
			for i, c := range n.Content {
				s[i] = walk(c)
			}
			return s
		default:
			return [2]string{n.ShortTag(), n.Value}
		}
	}
	return walk(n)
}

// siteText is the stage as the flow wrote it, aliases expanded and comments left out, for the run's record.
func siteText(m *yaml.Node) (string, error) {
	c := withAliasesExpanded(m)
	if c == nil {
		return "", errors.New("the stage is too large to record once its aliases are expanded")
	}
	dropComments(c)
	text, err := yaml.Marshal(c)
	return string(text), err
}

func dropComments(n *yaml.Node) {
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	for _, c := range n.Content {
		dropComments(c)
	}
}

// siteState is what became of a recorded stage in the flow file now.
type siteState int

const (
	siteGone   siteState = iota // no stage of the flow continues it
	siteKept                    // written as the run recorded it
	siteEdited                  // its use, with or a field next to use changed
)

// siteStates tells, per recorded stage or template, what became of it in the flow file data in flowDir and its use
// there now (nil for none), then the changes that are about none of them. Stages that cannot be read count as unchanged,
// and so do templates.
func (c *continuation) siteStates(data []byte, flowDir string, read libraryReader) ([]siteState, []*yaml.Node, []Change) {
	states, sites := slices.Repeat([]siteState{siteKept}, len(c.stages)), make([]*yaml.Node, len(c.stages))
	doc, ok := parseDoc(data)
	if !ok {
		return states, sites, nil
	}
	_, _, templatesErr := expandLibraries(doc, flowDir, read)
	f, ok := decodeFlow(doc)
	if !ok {
		return states, sites, nil
	}
	stages, _ := f.stageUses(doc) // fails only without a stages list of its own
	templates, err := f.templateUses(doc)
	if templatesErr == nil {
		templatesErr = err
	}
	var others []Change
	if templatesErr != nil {
		others = append(others, Change{Text: templatesErr.Error() + "; this run keeps the templates it started with, a new run does not start"})
	}
	for i, s := range c.stages {
		if isTemplate(s) && templatesErr == nil || !isTemplate(s) && stageList(doc) != nil {
			states[i] = siteGone
		}
	}
	written := append(stages, templates...)
	for i, j := range c.matchSites(written) {
		use := written[i]
		if j < 0 {
			what := "the stage is new in the flow file"
			if use.template != "" {
				what = "the template is new in the flow file or its library"
			}
			others = append(others, Change{StageID: cmp.Or(use.writtenID(), use.at), Text: what + " and not part of this run; it applies to a new run"})
			continue
		}
		states[j], sites[j] = siteEdited, use.written()
		if recorded, err := c.stages[j].siteNode(); err == nil && sameUse(recorded, use.written(), use.flowKeys()) {
			states[j] = siteKept
		}
	}
	return states, sites, others
}

func isTemplate(s StageRecord) bool { return strings.HasPrefix(s.ID, flow.TemplateID("")) }

// librariesNow lists a library as it is now, and as the run recorded it as far as it cannot be reached.
func (c *continuation) librariesNow(ctx context.Context, cacheRoot string, commits refCommits) libraryReader {
	return func(use *yaml.Node, flowDir string) (LibraryRecord, error) {
		src, err := ParseSource(use, flowDir)
		if err != nil {
			return LibraryRecord{}, err
		}
		lib, err := readLibrary(ctx, use, src, cacheRoot, commits)
		recorded, ok := libraryOf(c.libraries, use)
		if ok && errors.Is(err, errUnreachable) {
			return recorded, nil
		}
		lib.Packs = slices.DeleteFunc(lib.Packs, func(name string) bool {
			return slices.Contains(lib.unread, name) && !slices.Contains(recorded.Packs, name)
		})
		return lib, err
	}
}

// Change is a stage of a continued run whose pack or use changed since the run started.
type Change struct {
	// StageID of a template is its flow.TemplateID; "" for an error about the templates of the flow as a whole.
	StageID string `json:"stage_id"`
	// Text says what changed and that the run keeps its recorded version.
	Text string `json:"text"`
}

// String names what changed; an error about no single stage names its place in the flow itself.
func (c Change) String() string {
	if c.StageID == "" {
		return c.Text
	}
	return fmt.Sprintf("stage %q: %s", c.StageID, c.Text)
}

// changeCheckWait bounds the look at the packs' sources: a source that does not answer in time is not reported.
const changeCheckWait = 30 * time.Second

// Changes lists the pack stages of a continued run whose use or source (an edited folder, a moved tag) changed since it
// started; sourceDir is a pipeline's local directory, which the user edits. A handed-over flow has the host's changes.
func Changes(ctx context.Context, r Resolved, cacheRoot, sourceDir string) []Change {
	c := r.continued
	if c == nil {
		return nil
	}
	if c.takenOver {
		return c.handed
	}
	ctx, cancel := context.WithTimeout(ctx, changeCheckWait)
	defer cancel()
	flowPath, flowNow := r.FlowPath, c.flow
	if sourceDir != "" && c.within != "" {
		flowPath, flowNow = c.inSource(r.FlowPath, sourceDir)
	}
	flowDir := filepath.Dir(flowPath)
	if abs, err := filepath.Abs(flowDir); err == nil {
		flowDir = abs
	}
	commits := refCommits{}
	states, sites, others := c.siteStates(flowNow, flowDir, c.librariesNow(ctx, cacheRoot, commits))
	type comparison struct {
		recorded, now pipeline.Source
		fromLibrary   bool
	}
	texts := map[comparison]string{}
	var out []Change
	for i, s := range c.stages {
		rec := r.packOf(s)
		var what string
		switch states[i] {
		case siteGone:
			what = "the stage is no longer in the flow file; this run keeps it"
			if isTemplate(s) {
				what = "the template no longer comes from a stage pack in the flow file or its library; this run keeps it"
			}
		case siteEdited:
			what = "its use in the flow file changed (use, with or a field next to use)"
		default:
			now := currentSource(sites[i], flowDir, rec.Source)
			key := comparison{rec.Source, now, s.FromLibrary}
			text, seen := texts[key]
			if !seen {
				text = sourceChange(ctx, rec, now, s.FromLibrary, cacheRoot, commits)
				texts[key] = text
			}
			if text == "" {
				continue
			}
			what = text
		}
		out = append(out, Change{StageID: s.ID, Text: fmt.Sprintf("%s; this run continues on stage pack %s, the change applies to a new run", what, describePack(rec))})
	}
	return append(out, others...)
}

// inSource is the pipeline's flow file in sourceDir: its path and its content, nil when it cannot be read.
func (c *continuation) inSource(flowPath, sourceDir string) (string, []byte) {
	rel, err := filepath.Rel(c.within, flowPath)
	if err != nil || !inside(c.within, flowPath) {
		return flowPath, nil
	}
	path := filepath.Join(sourceDir, rel)
	data, _ := os.ReadFile(path)
	return path, data
}

// currentSource is the pack the stage written as site in the flow file in flowDir names now, as a new run would read
// it: a relative use is taken from where the file is now. recorded serves when the flow cannot be read.
func currentSource(site *yaml.Node, flowDir string, recorded pipeline.Source) pipeline.Source {
	if site == nil || valueOf(site, keyUse) == nil {
		return recorded
	}
	src, err := ParseSource(valueOf(site, keyUse), flowDir)
	if err != nil {
		return recorded
	}
	return src
}

// sourceChange says what the source src of the recorded pack rec holds now that differs from it, "" when nothing
// differs or the source cannot be reached. A source that changed into something that no longer loads is a change, but
// a folder of a library closed to this user is only out of reach, as the whole library may be.
func sourceChange(ctx context.Context, rec PackRecord, src pipeline.Source, fromLibrary bool, cacheRoot string, commits refCommits) string {
	if src.Kind == pipeline.SourceGit {
		commit, err := commits.resolve(ctx, src, cacheRoot)
		if err != nil || commit == rec.Commit {
			return ""
		}
		ref := src.Ref
		src.Ref = commit
		p, err := Load(ctx, src, cacheRoot, "")
		if err != nil {
			return fmt.Sprintf("its ref %s now names commit %.12s, which does not load as a stage pack: %v", ref, commit, err)
		}
		return contentChange(p, rec)
	}
	if _, err := os.Stat(src.Location); err != nil {
		return ""
	}
	p, err := Load(ctx, src, cacheRoot, "")
	if fromLibrary && errors.Is(err, fs.ErrPermission) {
		return ""
	}
	if err != nil {
		return "its source no longer loads as a stage pack: " + err.Error()
	}
	return contentChange(p, rec)
}

// contentChange names the content p holds now when it differs from the recorded rec, "" when it is the same.
func contentChange(p Pack, rec PackRecord) string {
	if p.Snapshot.SHA256 == rec.Snapshot.SHA256 {
		return ""
	}
	text := "its source now has other content: version " + p.Manifest.Version
	if p.Commit != "" {
		text += fmt.Sprintf(", commit %.12s", p.Commit)
	}
	return text + fmt.Sprintf(", sha256:%.12s", p.Snapshot.SHA256)
}

// NoticeChanged is the type of the feed notice of a Change.
const NoticeChanged = "stage_pack_changed"

// recordChanges adds every change to the feed of the run in runDir: notices.jsonl, which the dashboard replays to each
// client that connects. The engine publishes no notice for afm, so it is written when the run is opened.
func recordChanges(runDir string, changes []Change) error {
	if len(changes) == 0 {
		return nil
	}
	var lines []byte
	for _, c := range changes {
		line, err := json.Marshal(notice{Time: time.Now(), Type: NoticeChanged, StageID: c.StageID, Data: map[string]string{"message": c.Text}})
		if err != nil {
			return err
		}
		lines = append(append(lines, line...), '\n')
	}
	f, err := os.OpenFile(filepath.Join(runDir, "notices.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(lines)
	return errors.Join(err, f.Close())
}

// notice is one line of a run's notices.jsonl.
type notice struct {
	Time    time.Time `json:"time"`
	Type    string    `json:"type"`
	StageID string    `json:"stage_id"`
	Data    any       `json:"data,omitempty"`
}
