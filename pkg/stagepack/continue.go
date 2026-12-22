package stagepack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/pkg/pipeline"
)

// ProvenanceFile is where a run directory keeps the stage packs its flow was expanded with.
const ProvenanceFile = "stage-packs.json"

const provenanceVersion = 1

// provenance is what a run keeps to continue on its stage packs: the packs and every stage as the flow wrote it.
type provenance struct {
	Version int           `json:"version"`
	Packs   []PackRecord  `json:"packs"`
	Stages  []StageRecord `json:"stages"`
}

// newRunHint is how a user starts a run on the current pack versions instead of continuing one.
const newRunHint = "start a new run on the current version instead (afm run --worktree <new name> beside this run, --worktree-clear in place of it)"

// Continue expands the flow file for the continued run in runDir on its recorded packs, each pack stage as recorded but
// with today's depends_on, inputs and budget; refs are not resolved again. A run without a record resolves as new.
func Continue(ctx context.Context, flowPath, runDir string, opts Options) (Resolved, error) {
	rec, found, err := readProvenance(runDir)
	switch {
	case err != nil:
		return Resolved{}, err
	case !found:
		return Resolve(ctx, flowPath, opts)
	case opts.CacheRoot == "":
		return Resolved{}, errors.New("no cache directory for stage pack snapshots")
	}
	c := &continuation{runDir: runDir, records: slices.Clone(rec.Packs), sites: newRecordedSites(rec.Stages)}
	for i, r := range c.records {
		p, err := recordedPack(ctx, r, opts.CacheRoot)
		if err != nil {
			return Resolved{}, err
		}
		c.packs = append(c.packs, p)
		c.records[i].Snapshot = p.Snapshot
	}
	data, err := os.ReadFile(flowPath)
	if err != nil {
		// The flow parser reports an unreadable file the way it always has.
		return c.finish(Resolved{FlowPath: flowPath})
	}
	return c.expand(flowPath, data)
}

// continuation is a run the flow was expanded to continue.
type continuation struct {
	runDir string
	// records are the packs the run recorded, their snapshots in this process's cache, and packs what they hold.
	records []PackRecord
	packs   []Pack
	sites   *recordedSites
}

// expand expands data, the flow file at flowPath, for the run c continues.
func (c *continuation) expand(flowPath string, data []byte) (Resolved, error) {
	r, err := expandFlow(flowPath, data, c.load, c.sites)
	if err != nil {
		return Resolved{}, err
	}
	return c.finish(r)
}

// again is the same continuation for one more expansion: every recorded stage is free to be taken again.
func (c *continuation) again() *continuation {
	return &continuation{runDir: c.runDir, records: c.records, packs: c.packs, sites: newRecordedSites(c.sites.stages)}
}

func (c *continuation) load(src pipeline.Source) (Pack, error) {
	i := slices.IndexFunc(c.records, func(r PackRecord) bool { return r.Source == src })
	if i < 0 {
		return Pack{}, errors.New("the run afm continues did not use this pack; a new pack applies to a new run: remove the stage until this run ends, or " + newRunHint)
	}
	return c.packs[i], nil
}

// finish makes r the expansion of the continued run: every pack it recorded with its recipes, the stages it no
// longer uses included, since its frozen stages still run them.
func (c *continuation) finish(r Resolved) (Resolved, error) {
	layer, err := joinLayers(c.packs)
	if err != nil {
		return Resolved{}, err
	}
	r.Packs, r.layer, r.continued = c.records, layer, c
	return r, nil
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
// and, for MergeRecipes, their recipes from the recorded snapshots. A pack whose snapshot cannot be read is left out.
func Recorded(runDir string) Resolved {
	rec, found, err := readProvenance(runDir)
	if err != nil || !found {
		return Resolved{}
	}
	var packs []Pack
	for _, r := range rec.Packs {
		if p, err := loadSnapshot(r.Snapshot.Dir); err == nil && p.Snapshot.SHA256 == r.Snapshot.SHA256 {
			packs = append(packs, p)
		}
	}
	layer, _ := joinLayers(packs)
	return Resolved{Packs: rec.Packs, layer: layer}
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

// writeProvenance records the stage packs of r in the run directory dir.
func writeProvenance(dir string, r Resolved) error {
	data, err := json.MarshalIndent(provenance{Version: provenanceVersion, Packs: r.Packs, Stages: r.Stages}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ProvenanceFile), append(data, '\n'), 0o644)
}

var snapshotHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// recordedPack reads the snapshot rec names from the cache at cacheRoot. A missing one is rebuilt from the same
// content: a Git pack from its recorded commit, a local pack from its folder if the folder still holds that content.
func recordedPack(ctx context.Context, rec PackRecord, cacheRoot string) (Pack, error) {
	if !snapshotHash.MatchString(rec.Snapshot.SHA256) {
		return Pack{}, fmt.Errorf("stage pack %s: the run recorded no valid snapshot hash", rec.Name)
	}
	p, err := loadSnapshot(filepath.Join(pipeline.SnapshotsRoot(cacheRoot), rec.Snapshot.SHA256))
	if errors.Is(err, fs.ErrNotExist) {
		if p, err = rebuildSnapshot(ctx, rec, cacheRoot); err != nil {
			return Pack{}, missingSnapshot(rec, err)
		}
	}
	if err != nil {
		return Pack{}, fmt.Errorf("stage pack %s: %w", describePack(rec), err)
	}
	p.Commit = rec.Commit
	return p, nil
}

func rebuildSnapshot(ctx context.Context, rec PackRecord, cacheRoot string) (Pack, error) {
	src := rec.Source
	if src.Kind == pipeline.SourceGit {
		if rec.Commit == "" {
			return Pack{}, errors.New("the run recorded no commit")
		}
		// The recorded commit, never the ref, which may have moved; it is fetched only when the cache lacks it.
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
		how = fmt.Sprintf("make the repository reachable, so that commit %.12s is fetched again,", rec.Commit)
	}
	return fmt.Errorf("stage pack %s: the snapshot this run started on is missing and cannot be rebuilt: %w; %s and run afm run again, or %s",
		describePack(rec), cause, how, newRunHint)
}

// siteState is what became of a recorded stage in the flow file now.
type siteState int

const (
	siteGone   siteState = iota // no stage of the flow has its id
	siteKept                    // written as the run recorded it
	siteEdited                  // its use, with or a field next to use changed
)

// flowSiteKeys are the fields a continued run takes from the flow as it is now, not from its record: the links to
// other stages and the budget, which the engine itself reads from the flow file when a run continues.
var flowSiteKeys = []string{"depends_on", "inputs", "budget"}

// recordedSites hand a continued run the stages it recorded, each to the stage of the flow with its id as written.
type recordedSites struct {
	stages []StageRecord
	state  []siteState
	// added are the ids of flow stages that use a pack but are not among the recorded ones.
	added []string
}

func newRecordedSites(stages []StageRecord) *recordedSites {
	return &recordedSites{stages: stages, state: make([]siteState, len(stages))}
}

// take is the stage to expand for the flow's stage written and the text the run records for it: for a continued run
// the stage it recorded under that id, with the fields the flow keeps; for any other stage, written itself.
func (s *recordedSites) take(written *yaml.Node) (*yaml.Node, string, bool, error) {
	j := -1
	if s != nil {
		id := writtenID(written)
		// A stage not taken yet is still siteGone; stages of one id template are taken in the order recorded.
		for i, r := range s.stages {
			if r.SiteID == id && s.state[i] == siteGone {
				j = i
				break
			}
		}
	}
	if j < 0 {
		text, err := siteText(written)
		return written, text, false, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(s.stages[j].Site), &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, "", false, fmt.Errorf("the run's record of stage %q cannot be read", s.stages[j].ID)
	}
	recorded := doc.Content[0]
	s.state[j] = siteKept
	if !sameUse(recorded, written) {
		s.state[j] = siteEdited
	}
	return continuedSite(recorded, written), s.stages[j].Site, true, nil
}

// writtenID is the id a stage declares as written, before parameters.
func writtenID(m *yaml.Node) string {
	for j := 0; j+1 < len(m.Content); j += 2 {
		if v := resolveAlias(m.Content[j+1]); m.Content[j].Value == keyID && v.Kind == yaml.ScalarNode {
			return v.Value
		}
	}
	return ""
}

// continuedSite is the recorded stage with the fields the flow keeps taken from the stage written now.
func continuedSite(recorded, written *yaml.Node) *yaml.Node {
	site := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: written.HeadComment, LineComment: written.LineComment, FootComment: written.FootComment}
	for j := 0; j+1 < len(recorded.Content); j += 2 {
		if !slices.Contains(flowSiteKeys, recorded.Content[j].Value) {
			site.Content = append(site.Content, recorded.Content[j], recorded.Content[j+1])
		}
	}
	for j := 0; j+1 < len(written.Content); j += 2 {
		if slices.Contains(flowSiteKeys, written.Content[j].Value) {
			site.Content = append(site.Content, written.Content[j], written.Content[j+1])
		}
	}
	return site
}

// sameUse tells whether two use sites name the same pack with the same parameters and overrides.
func sameUse(a, b *yaml.Node) bool {
	var av, bv map[string]any
	if a.Decode(&av) != nil || b.Decode(&bv) != nil {
		return false
	}
	for _, k := range append([]string{keyID}, flowSiteKeys...) {
		delete(av, k)
		delete(bv, k)
	}
	return reflect.DeepEqual(av, bv)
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

// Change is a stage of a continued run whose pack or use changed since the run started.
type Change struct {
	StageID string
	// Text says what changed and that the run keeps its recorded version.
	Text string
}

// changeCheckWait bounds the look at the packs' sources: a source that does not answer in time is not reported.
const changeCheckWait = 30 * time.Second

// Changes lists the pack stages of a continued run that changed since it started: their use in the flow file, or what
// their source holds now (an edited folder, a moved tag); a source that cannot be read is not reported.
func Changes(ctx context.Context, r Resolved, opts Options) []Change {
	c := r.continued
	if c == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, changeCheckWait)
	defer cancel()
	current := map[pipeline.Source]*Pack{} // what each source holds now; nil when it cannot be read
	var out []Change
	for i, s := range c.sites.stages {
		rec := r.packOf(s)
		var what string
		switch c.sites.state[i] {
		case siteGone:
			what = "the stage is no longer in the flow file; this run keeps it"
		case siteEdited:
			what = "its use in the flow file changed (use, with or a field next to use)"
		default:
			now, seen := current[rec.Source]
			if !seen {
				if p, err := Load(ctx, rec.Source, opts.CacheRoot, ""); err == nil {
					now = &p
				}
				current[rec.Source] = now
			}
			if now == nil || now.Snapshot.SHA256 == rec.Snapshot.SHA256 {
				continue
			}
			what = "its source now has other content: " + describeContent(now.Manifest.Version, now.Commit, now.Snapshot.SHA256)
		}
		out = append(out, Change{StageID: s.ID, Text: fmt.Sprintf("%s; this run continues on stage pack %s, the change applies to a new run", what, describePack(rec))})
	}
	for _, id := range c.sites.added {
		out = append(out, Change{StageID: id, Text: "the stage is new in the flow file and not part of this run; it applies to a new run"})
	}
	return out
}

// NoticeChanged is the type of the feed notice of a Change.
const NoticeChanged = "stage_pack_changed"

// RecordChanges adds every change to the feed of the run in runDir: notices.jsonl, which the dashboard replays to each
// client that connects. The engine publishes no notice for afm, so it is written before the run opens.
func RecordChanges(runDir string, changes []Change) error {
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

// ContinuedRun is the run directory r was expanded to continue, "" for an expansion of a new run.
func (r Resolved) ContinuedRun() string {
	if r.continued == nil {
		return ""
	}
	return r.continued.runDir
}

// describeContent names what a pack's source holds: its version, commit and snapshot hash.
func describeContent(version, commit, sha string) string {
	text := "version " + version
	if commit != "" {
		text += fmt.Sprintf(", commit %.12s", commit)
	}
	return text + fmt.Sprintf(", sha256:%.12s", sha)
}
