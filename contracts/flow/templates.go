package flow

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/skills"
)

// DefaultMaxStages is how many stages one insertion point adds at most when it sets no max_stages.
const DefaultMaxStages = 20

const (
	keyTemplates        = "templates"
	keyStagesFrom       = "stages_from"
	keyMaxStages        = "max_stages"
	keyDependsOn        = "depends_on"
	keyMaxParallelTotal = "max_parallel_total"
)

// pointKeys are the only fields of an insertion point.
var pointKeys = []string{"id", "name", keyDependsOn, keyStagesFrom, keyMaxStages}

// notTemplateKeys are the fields a template cannot set: each stage made from it gets its own id and links.
var notTemplateKeys = []string{"id", keyDependsOn, "inputs", "plan", "eager_planning", keyStagesFrom, keyMaxStages}

var errTemplatesNotObject = errors.New("templates must be an object of name: stage")

// IsInsertionPoint reports whether the stage runs nothing itself and only adds the stages of a stage plan file.
func (s *Stage) IsInsertionPoint() bool {
	return s.StagesFrom != ""
}

// StagePlanFile returns the stage that writes the insertion point's plan file and the file's path in its directory.
func (s *Stage) StagePlanFile() (stageID, file string) {
	stageID, file, _ = strings.Cut(s.StagesFrom, "/")
	return stageID, file
}

// StagePlanLimit is how many stages the insertion point adds at most.
func (s *Stage) StagePlanLimit() int {
	if s.MaxStages == 0 {
		return DefaultMaxStages
	}
	return s.MaxStages
}

// Definitions returns the stages, then the templates by name: whatever a run must have ready before it starts is
// collected over them. A template's ID is its TemplateID.
func (f *Flow) Definitions() []Stage {
	defs := slices.Clip(f.Stages)
	for _, name := range slices.Sorted(maps.Keys(f.Templates)) {
		t := f.Templates[name]
		t.ID = TemplateID(name)
		defs = append(defs, t)
	}
	return defs
}

// TotalLimit returns max_parallel_total and whether the flow sets it.
func (f *Flow) TotalLimit() (limit int, isSet bool) {
	return f.MaxParallelTotal, f.writesTotalLimit || f.MaxParallelTotal != 0
}

// TemplateID names a template among the stages, in Definitions and in errors: no stage can have such an ID.
func TemplateID(name string) string { return keyTemplates + "/" + name }

// checkWrittenKeys checks what decoding into Flow loses: an empty or false value looks like an absent key, an unknown key
// is dropped and a fraction is cut to an integer.
func (f *Flow) checkWrittenKeys(doc *yaml.Node) error {
	var written struct {
		MaxParallelTotal yaml.Node              `yaml:"max_parallel_total"`
		Templates        map[string]yaml.Node   `yaml:"templates"`
		Stages           []map[string]yaml.Node `yaml:"stages"`
	}
	if err := doc.Decode(&written); err != nil {
		return err
	}
	if !written.MaxParallelTotal.IsZero() {
		if _, err := ReadLimit(keyMaxParallelTotal, &written.MaxParallelTotal); err != nil {
			return err
		}
		f.writesTotalLimit = true
	}
	for _, fields := range written.Stages {
		if err := checkStageKeys(fields); err != nil {
			id := fields["id"]
			return fmt.Errorf("stage %q: %w", resolveAlias(&id).Value, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(written.Templates)) {
		if strings.TrimSpace(name) == "" {
			return errors.New("templates: a template name must not be empty")
		}
		template := written.Templates[name]
		if err := checkTemplateKeys(resolveAlias(&template)); err != nil {
			return fmt.Errorf("stage %q: %w", TemplateID(name), err)
		}
	}
	return nil
}

// checkStageKeys checks an insertion point, and that no other stage has a key of one.
func checkStageKeys(fields map[string]yaml.Node) error {
	from, isPoint := fields[keyStagesFrom]
	limit, isLimited := fields[keyMaxStages]
	if !isPoint {
		if isLimited {
			return errors.New("max_stages needs stages_from")
		}
		return nil
	}
	extra := slices.DeleteFunc(slices.Sorted(maps.Keys(fields)), func(key string) bool { return slices.Contains(pointKeys, key) })
	if len(extra) > 0 {
		return fmt.Errorf("stages_from cannot be combined with %s: an insertion point runs nothing itself", strings.Join(extra, ", "))
	}
	if isLimited {
		if _, err := ReadLimit(keyMaxStages, &limit); err != nil {
			return err
		}
	}
	var point Stage
	if err := from.Decode(&point.StagesFrom); err != nil {
		return err
	}
	author, file := point.StagePlanFile()
	if !StageIDSafe(author) || !fs.ValidPath(file) || file == "." || !filepath.IsLocal(file) {
		return fmt.Errorf("stages_from %q must be <stage id>/<file in that stage's directory>", point.StagesFrom)
	}
	return nil
}

// checkTemplateKeys checks what only a template must not have, and its null keys as in a stage (rejectNullSkillKeys,
// rejectNullBudgetKeys). The other rules of a stage run over Definitions.
func checkTemplateKeys(template *yaml.Node) error {
	if err := skills.RejectNullKeys(template, keySkills, keySkillsDir); err != nil {
		return err
	}
	if err := rejectNullBudget(template); err != nil {
		return err
	}
	var fields map[string]yaml.Node
	if err := template.Decode(&fields); err != nil {
		return err
	}
	extra := slices.DeleteFunc(slices.Clone(notTemplateKeys), func(key string) bool {
		_, isSet := fields[key]
		return !isSet
	})
	if len(extra) > 0 {
		return fmt.Errorf("a template cannot set %s", strings.Join(extra, ", "))
	}
	return nil
}

// ReadLimit reads the limit written under key as a whole number of 0 or more. Decoding into an int would lose what is
// wrong with it: a fraction is cut and a null is dropped.
func ReadLimit(key string, value *yaml.Node) (int, error) {
	n, err := decodeInteger(resolveAlias(value))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	if n < 0 {
		return 0, fmt.Errorf("%s must not be negative", key)
	}
	return n, nil
}

// validateInsertionPoints runs after the depends_on check, so every stage a point depends on exists.
func (f *Flow) validateInsertionPoints() error {
	readBy := map[string]string{} // stages_from in lower case → the point that reads it
	for _, s := range f.Stages {
		if !s.IsInsertionPoint() {
			continue
		}
		author, _ := s.StagePlanFile()
		if !slices.Contains(s.DependsOn, author) {
			return fmt.Errorf("stage %q: stages_from %q needs stage %q in depends_on", s.ID, s.StagesFrom, author)
		}
		if f.isInsertionPoint(author) {
			return fmt.Errorf("stage %q: stages_from %q names insertion point %q, which writes no files", s.ID, s.StagesFrom, author)
		}
		file := strings.ToLower(s.StagesFrom) // one file where the file system ignores letter case
		if other, ok := readBy[file]; ok {
			return fmt.Errorf("stage %q: stages_from %q is already read by stage %q; each insertion point needs its own file, letter case does not count", s.ID, s.StagesFrom, other)
		}
		readBy[file] = s.ID
	}
	return nil
}

func (f *Flow) isInsertionPoint(stageID string) bool {
	return slices.ContainsFunc(f.Stages, func(s Stage) bool { return s.ID == stageID && s.IsInsertionPoint() })
}

// warnUnusedTemplates tells the author that no stage of the flow can use its templates.
func warnUnusedTemplates(f *Flow, path string) {
	if len(f.Templates) == 0 || slices.ContainsFunc(f.Stages, func(s Stage) bool { return s.IsInsertionPoint() }) {
		return
	}
	fmt.Fprintf(os.Stderr, "WARN: %s: templates are never used: no stage has stages_from\n", path)
}
