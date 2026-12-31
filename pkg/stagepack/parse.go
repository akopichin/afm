package stagepack

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/fsutil"
	"github.com/akopichin/afm/pkg/pipeline"
)

// Parses the bytes the packs were looked for in: a pipe such as /dev/stdin cannot be read twice.
func Parse(r Resolved) (*flow.Flow, error) {
	if r.data == nil {
		return flow.ParseFile(r.FlowPath)
	}
	f, err := flow.Parse(r.data, r.FlowPath)
	if err != nil && r.expanded {
		return nil, r.attribute(err)
	}
	return f, err
}

// The parser would skip use and templates_from and run the flow without its packs.
func ParseWithoutPacks(path string) (*flow.Flow, error) {
	if data, err := os.ReadFile(path); err == nil {
		if doc, ok := parseDoc(data); ok {
			if used := usedPack(doc); used != "" {
				return nil, fmt.Errorf("%s, which is not expanded here", used)
			}
		}
	}
	return flow.ParseFile(path)
}

// "" when nothing takes a stage pack.
func usedPack(doc *yaml.Node) string {
	f, _ := decodeFlow(doc)
	for i, stage := range f.Stages {
		if usesPack(stage) {
			label := fmt.Sprintf("stages[%d]", i)
			if id := stage[keyID]; id.Value != "" {
				label = fmt.Sprintf("stage %q", id.Value)
			}
			return label + " uses a stage pack (use, with)"
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Templates)) {
		if usesPack(f.Templates[name]) {
			return fmt.Sprintf("stage %q uses a stage pack (use, with)", flow.TemplateID(name))
		}
	}
	if f.libraries() != nil {
		return "templates_from takes templates from a stage pack library"
	}
	return ""
}

// Each file replaced whole. A run other than the one r was expanded for gets nothing.
func Record(dir string, r Resolved, changes []Change) error {
	if c := r.continued; c != nil {
		return c.record(dir, r, changes)
	}
	if _, err := os.Stat(filepath.Join(dir, ProvenanceFile)); err == nil {
		return fmt.Errorf("run %s recorded its stage packs, but afm expanded the flow for a new run; nothing was started, run the command again", filepath.Base(dir))
	}
	return recordRun(dir, r)
}

// Nothing for a run without stage packs.
func recordRun(dir string, r Resolved) error {
	if len(r.Packs) == 0 {
		return nil
	}
	if err := fsutil.AtomicWriteFile(filepath.Join(dir, ResolvedFile), r.data, 0o644); err != nil {
		return fmt.Errorf("record the expanded flow: %w", err)
	}
	if err := writeProvenance(dir, r); err != nil {
		return fmt.Errorf("record the stage packs of the run: %w", err)
	}
	return nil
}

func Show(w io.Writer, r Resolved) {
	if !r.expanded {
		comment(w, r.FlowPath+" uses no stage packs; afm parses it as written.")
	}
	for _, s := range r.Stages {
		comment(w, fmt.Sprintf("stage %q: %s", s.ID, describePack(r.packOf(s))))
		if len(s.Params) > 0 {
			params := make([]string, len(s.Params))
			for i, p := range s.Params {
				origin := "flow"
				if p.Default {
					origin = "default"
				}
				params[i] = fmt.Sprintf("%s=%s (%s)", p.Name, p.Value, origin)
			}
			comment(w, "  params: "+strings.Join(params, ", "))
		}
		comment(w, "  from the pack: "+fieldList(s.FromPack)+"\n  from the flow: "+fieldList(s.FromFlow))
	}
	// A line break added after a block scalar would become part of its value.
	_, _ = w.Write(r.data)
}

// A value with any YAML line break cannot end a comment line early.
var yamlLineBreak = regexp.MustCompile(`\r\n|\r|\n`)

func comment(w io.Writer, text string) {
	for _, line := range yamlLineBreak.Split(text, -1) {
		_, _ = fmt.Fprintf(w, "# %s\n", line)
	}
}

// The flow's side wins. Snapshots are mounted so a container reads ${pack.dir} at the host's path.
func MergeConfig(cfg config.Config, r Resolved) config.Config {
	cfg.Docker.Agents = addMissing(cfg.Docker.Agents, r.layer.Agents)
	cfg.Collaboration.Profiles = addMissing(cfg.Collaboration.Profiles, r.layer.Profiles)
	for _, p := range r.Packs {
		cfg.Docker.ExtraMounts = pipeline.MountSnapshot(cfg.Docker.ExtraMounts, p.Snapshot.Dir)
	}
	return cfg
}

// base is never written.
func addMissing[V any](base, add map[string]V) map[string]V {
	if len(add) == 0 {
		return base
	}
	out := maps.Clone(base)
	if out == nil {
		out = make(map[string]V, len(add))
	}
	for name, v := range add {
		if _, ok := out[name]; !ok {
			out[name] = v
		}
	}
	return out
}

func (r Resolved) packOf(s StageRecord) PackRecord {
	i := slices.IndexFunc(r.Packs, func(p PackRecord) bool { return p.Source == s.Source })
	return r.Packs[i]
}

var errLinePattern = regexp.MustCompile(`line (\d+)`)

// Matches by id, by line of the expanded flow, else by the stage that fails the same way alone.
func (r Resolved) attribute(err error) error {
	msg := err.Error()
	var lines []int
	for _, m := range errLinePattern.FindAllStringSubmatch(msg, -1) {
		if n, convErr := strconv.Atoi(m[1]); convErr == nil {
			lines = append(lines, n)
		}
	}
	items := r.stageItems()
	var named []StageRecord
	byLine := false
	for _, s := range r.Stages {
		var node *yaml.Node
		if i := slices.IndexFunc(items, func(item stageItem) bool { return item.id == s.ID }); i >= 0 {
			node = items[i].node
		}
		switch {
		case strings.Contains(msg, strconv.Quote(s.ID)):
			named = append(named, s)
		case node != nil && slices.ContainsFunc(lines, func(n int) bool { return n >= node.Line && n <= lastLine(node) }):
			named, byLine = append(named, s), true
		default:
		}
	}
	if len(named) == 0 && len(lines) == 0 {
		if s, ok := r.rejectedAlone(msg, items); ok {
			named = append(named, s)
		}
	}
	if len(named) == 0 {
		return err
	}
	notes := make([]string, len(named))
	for i, s := range named {
		notes[i] = fmt.Sprintf("  stage %q comes from stage pack %s; from the pack: %s; from the flow: %s%s",
			s.ID, describePack(r.packOf(s)), fieldList(s.FromPack), fieldList(s.FromFlow), r.libraryHint(s.ID))
	}
	if byLine {
		notes = append(notes, "  line numbers are those of the expanded flow: afm validate --show-resolved prints it")
	}
	return fmt.Errorf("%w\n%s", err, strings.Join(notes, "\n"))
}

// The parser reports the first failing stage, so the first that fails alone is it; only a pack stage is returned.
func (r Resolved) rejectedAlone(msg string, items []stageItem) (StageRecord, bool) {
	for _, item := range items {
		if parseAlone(item) != msg {
			continue
		}
		i := slices.IndexFunc(r.Stages, func(s StageRecord) bool { return s.ID == item.id })
		if i < 0 {
			return StageRecord{}, false
		}
		return r.Stages[i], true
	}
	return StageRecord{}, false
}

// "" when it parses or the stage is too large to copy.
func parseAlone(item stageItem) string {
	// Their anchors may stand in other stages, which this flow lacks.
	m := withAliasesExpanded(item.node)
	if m == nil {
		return ""
	}
	alone := &yaml.Node{Kind: yaml.MappingNode}
	for j := 0; j+1 < len(m.Content); j += 2 {
		if key := m.Content[j].Value; key == keyID || !slices.Contains(useSiteKeys, key) {
			alone.Content = append(alone.Content, m.Content[j], m.Content[j+1])
		}
	}
	if item.template {
		// Without an id it would fail like a stage that forgot its id.
		setKey(alone, keyID, textNode(keyTemplates))
	}
	data, err := yaml.Marshal(map[string][]*yaml.Node{"stages": {alone}})
	if err != nil {
		return ""
	}
	if _, err := flow.Parse(data, ResolvedFile); err != nil {
		return err.Error()
	}
	return ""
}

// A few nested aliases cannot blow the copy up.
const maxExpandedNodes = 1 << 16

// nil past maxExpandedNodes.
func withAliasesExpanded(n *yaml.Node) *yaml.Node {
	left := maxExpandedNodes
	var copyNode func(n *yaml.Node) *yaml.Node
	copyNode = func(n *yaml.Node) *yaml.Node {
		n = resolveAlias(n)
		if left--; left < 0 {
			return nil
		}
		c := *n
		c.Anchor = ""
		c.Content = make([]*yaml.Node, len(n.Content))
		for i, child := range n.Content {
			if c.Content[i] = copyNode(child); c.Content[i] == nil {
				return nil
			}
		}
		return &c
	}
	return copyNode(n)
}

type stageItem struct {
	id       string
	node     *yaml.Node
	template bool
}

// In the order the parser reads them.
func (r Resolved) stageItems() []stageItem {
	doc, ok := parseDoc(r.data)
	if !ok {
		return nil
	}
	var items []stageItem
	if list := stageList(doc); list != nil {
		for _, node := range list.Content {
			items = append(items, stageItem{id: stageID(node), node: node})
		}
	}
	f, _ := decodeFlow(doc)
	for _, name := range slices.Sorted(maps.Keys(f.Templates)) {
		if slot := templateSlot(doc, name); slot != nil {
			items = append(items, stageItem{id: flow.TemplateID(name), node: *slot, template: true})
		}
	}
	slices.SortStableFunc(items, func(a, b stageItem) int { return cmp.Compare(a.node.Line, b.node.Line) })
	return items
}

func stageID(item *yaml.Node) string {
	m := resolveAlias(item)
	for j := 0; j+1 < len(m.Content); j += 2 {
		if m.Content[j].Value == keyID {
			return m.Content[j+1].Value
		}
	}
	return ""
}

// Aliases are not followed.
func lastLine(n *yaml.Node) int {
	last := n.Line
	for _, c := range n.Content {
		last = max(last, lastLine(c))
	}
	return last
}

func fieldList(fields []string) string {
	if len(fields) == 0 {
		return "nothing"
	}
	return strings.Join(fields, ", ")
}
