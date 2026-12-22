package stagepack

import (
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
)

// Parse validates the resolved flow with the flow parser. A flow that uses no pack is parsed straight from its file;
// an error in an expanded flow names the pack each failing stage came from and the fields the flow set.
func Parse(r Resolved) (*flow.Flow, error) {
	if !r.usesPacks() {
		return flow.ParseFile(r.FlowPath)
	}
	tmp, err := os.CreateTemp("", "afm-*-"+ResolvedFile)
	if err != nil {
		return nil, fmt.Errorf("write the expanded flow: %w", err)
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck
	_, err = tmp.Write(r.data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, fmt.Errorf("write the expanded flow: %w", err)
	}
	f, err := flow.ParseFile(tmp.Name())
	if err != nil {
		return nil, r.attribute(err)
	}
	return f, nil
}

// ParseWithoutPacks is flow.ParseFile for a place that cannot expand stage packs: a flow that uses one is refused,
// since the parser would skip use and run the stage without its pack.
func ParseWithoutPacks(path string) (*flow.Flow, error) {
	if data, err := os.ReadFile(path); err == nil {
		var doc yaml.Node
		if yaml.Unmarshal(data, &doc) == nil {
			for i, stage := range decodeStages(&doc) {
				if usesPack(stage) {
					label := fmt.Sprintf("stages[%d]", i)
					if id := stage[keyID]; id.Value != "" {
						label = fmt.Sprintf("stage %q", id.Value)
					}
					return nil, fmt.Errorf("%s uses a stage pack (use, with), which is not expanded here", label)
				}
			}
		}
	}
	return flow.ParseFile(path)
}

// Record writes the expanded flow into dir, a run directory, as flow.resolved.yaml. A flow that uses no pack has none.
func Record(dir string, r Resolved) error {
	if !r.usesPacks() {
		return nil
	}
	if err := os.WriteFile(filepath.Join(dir, ResolvedFile), r.data, 0o644); err != nil {
		return fmt.Errorf("record the expanded flow: %w", err)
	}
	return nil
}

// Show prints the flow as afm parses it, after a comment per stage that uses a pack: the pack version, the
// parameters the stage gave it and which fields the pack and the flow set.
func Show(w io.Writer, r Resolved) {
	if !r.usesPacks() {
		_, _ = fmt.Fprintf(w, "# %s uses no stage packs; afm parses it as written.\n", r.FlowPath)
	}
	for _, s := range r.Stages {
		_, _ = fmt.Fprintf(w, "# stage %q: %s\n", s.ID, describePack(r.packOf(s)))
		if len(s.Params) > 0 {
			params := make([]string, len(s.Params))
			for i, p := range s.Params {
				origin := "flow"
				if p.Default {
					origin = "default"
				}
				params[i] = fmt.Sprintf("%s=%s (%s)", p.Name, p.Value, origin)
			}
			_, _ = fmt.Fprintf(w, "#   params: %s\n", strings.Join(params, ", "))
		}
		_, _ = fmt.Fprintf(w, "#   from the pack: %s\n#   from the flow: %s\n", fieldList(s.FromPack), fieldList(s.FromFlow))
	}
	_, _ = w.Write(r.data)
}

// MergeRecipes adds the packs' agent recipes and helper profiles to cfg where cfg has none of that name, so the
// flow's own configuration (config files, a pipeline and its options) wins over a pack. cfg is not modified.
func MergeRecipes(cfg config.Config, r Resolved) config.Config {
	cfg.Docker.Agents = addMissing(cfg.Docker.Agents, r.layer.Agents)
	cfg.Collaboration.Profiles = addMissing(cfg.Collaboration.Profiles, r.layer.Profiles)
	return cfg
}

// addMissing returns base with the entries of add it lacks; base itself is never written.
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

// attribute adds to a parser error the origin of every stage from a pack that it names, by id or by a line of the
// expanded flow.
func (r Resolved) attribute(err error) error {
	msg := err.Error()
	var lines []int
	for _, m := range errLinePattern.FindAllStringSubmatch(msg, -1) {
		if n, convErr := strconv.Atoi(m[1]); convErr == nil {
			lines = append(lines, n)
		}
	}
	spans := r.stageSpans()
	var notes []string
	byLine := false
	for _, s := range r.Stages {
		named := strings.Contains(msg, strconv.Quote(s.ID))
		if span := spans[s.ID]; !named && slices.ContainsFunc(lines, func(n int) bool { return n >= span[0] && n <= span[1] }) {
			named, byLine = true, true
		}
		if named {
			notes = append(notes, fmt.Sprintf("  stage %q comes from stage pack %s; from the pack: %s; from the flow: %s",
				s.ID, describePack(r.packOf(s)), fieldList(s.FromPack), fieldList(s.FromFlow)))
		}
	}
	if len(notes) == 0 {
		return err
	}
	if byLine {
		notes = append(notes, "  line numbers are those of the expanded flow: afm validate --show-resolved prints it")
	}
	return fmt.Errorf("%w\n%s", err, strings.Join(notes, "\n"))
}

// stageSpans maps each stage id to the first and last line its stage takes in the expanded flow.
func (r Resolved) stageSpans() map[string][2]int {
	spans := map[string][2]int{}
	var doc yaml.Node
	if yaml.Unmarshal(r.data, &doc) != nil {
		return spans
	}
	list := stageList(&doc)
	if list == nil {
		return spans
	}
	for i, item := range list.Content {
		end := math.MaxInt
		if i+1 < len(list.Content) {
			end = list.Content[i+1].Line - 1
		}
		m := resolveAlias(item)
		for j := 0; j+1 < len(m.Content); j += 2 {
			if m.Content[j].Value == keyID {
				spans[m.Content[j+1].Value] = [2]int{item.Line, end}
			}
		}
	}
	return spans
}

func fieldList(fields []string) string {
	if len(fields) == 0 {
		return "nothing"
	}
	return strings.Join(fields, ", ")
}
