package flow

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/skills"
)

// DefaultMaxStages is how many stages one insertion point adds at most when it sets no max_stages.
const DefaultMaxStages = 20

const (
	keyTemplates  = "templates"
	keyStagesFrom = "stages_from"
	keyMaxStages  = "max_stages"
	keyDependsOn  = "depends_on"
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
// collected over them. A template's ID is "templates/<name>", which no stage can have.
func (f *Flow) Definitions() []Stage {
	defs := slices.Clip(f.Stages)
	for _, name := range slices.Sorted(maps.Keys(f.Templates)) {
		t := f.Templates[name]
		t.ID = templateID(name)
		defs = append(defs, t)
	}
	return defs
}

func templateID(name string) string { return keyTemplates + "/" + name }

// setKeys lists the YAML keys of the fields s sets, in the order Stage declares them.
func setKeys(s Stage) []string {
	var keys []string
	v := reflect.ValueOf(s)
	for i := range v.NumField() {
		if !v.Field(i).IsZero() {
			key, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("yaml"), ",")
			keys = append(keys, key)
		}
	}
	return keys
}

// validateTemplates checks what only a template must not have; the rules shared with stages run over Definitions.
func (f *Flow) validateTemplates() error {
	for _, name := range slices.Sorted(maps.Keys(f.Templates)) {
		if strings.TrimSpace(name) == "" {
			return errors.New("templates: a template name must not be empty")
		}
		extra := slices.DeleteFunc(setKeys(f.Templates[name]), func(key string) bool { return !slices.Contains(notTemplateKeys, key) })
		if len(extra) > 0 {
			return fmt.Errorf("stage %q: a template cannot set %s", templateID(name), strings.Join(extra, ", "))
		}
	}
	return nil
}

// validateInsertionPoints runs after the depends_on check, so every stage a point depends on exists.
func (f *Flow) validateInsertionPoints() error {
	readBy := map[string]string{} // stages_from → the point that reads it
	for _, s := range f.Stages {
		if !s.IsInsertionPoint() {
			if s.MaxStages != 0 {
				return fmt.Errorf("stage %q: max_stages needs stages_from", s.ID)
			}
			continue
		}
		extra := slices.DeleteFunc(setKeys(s), func(key string) bool { return slices.Contains(pointKeys, key) })
		if len(extra) > 0 {
			return fmt.Errorf("stage %q: stages_from cannot be combined with %s: an insertion point runs nothing itself", s.ID, strings.Join(extra, ", "))
		}
		if s.MaxStages < 0 {
			return fmt.Errorf("stage %q: max_stages must not be negative", s.ID)
		}
		author, file := s.StagePlanFile()
		if !StageIDSafe(author) || !fs.ValidPath(file) || file == "." || !filepath.IsLocal(file) {
			return fmt.Errorf("stage %q: stages_from %q must be <stage id>/<file in that stage's directory>", s.ID, s.StagesFrom)
		}
		if !slices.Contains(s.DependsOn, author) {
			return fmt.Errorf("stage %q: stages_from %q needs stage %q in depends_on", s.ID, s.StagesFrom, author)
		}
		if f.isInsertionPoint(author) {
			return fmt.Errorf("stage %q: stages_from %q names insertion point %q, which writes no files", s.ID, s.StagesFrom, author)
		}
		if other, ok := readBy[s.StagesFrom]; ok {
			return fmt.Errorf("stage %q: stages_from %q is already read by stage %q; each insertion point needs its own file", s.ID, s.StagesFrom, other)
		}
		readBy[s.StagesFrom] = s.ID
	}
	return nil
}

func (f *Flow) isInsertionPoint(stageID string) bool {
	return slices.ContainsFunc(f.Stages, func(s Stage) bool { return s.ID == stageID && s.IsInsertionPoint() })
}

// rejectNullTemplateKeys is rejectNullSkillKeys and rejectNullBudgetKeys for templates.
func rejectNullTemplateKeys(doc *yaml.Node) error {
	var probe struct {
		Templates map[string]yaml.Node `yaml:"templates"`
	}
	if err := doc.Decode(&probe); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(probe.Templates)) {
		node := probe.Templates[name]
		template := resolveAlias(&node)
		if err := skills.RejectNullKeys(template, keySkills, keySkillsDir); err != nil {
			return fmt.Errorf("stage %q: %w", templateID(name), err)
		}
		if err := rejectNullBudget(template); err != nil {
			return fmt.Errorf("stage %q: %w", templateID(name), err)
		}
	}
	return nil
}

// warnUnusedTemplates tells the author that no stage of the flow can use its templates.
func warnUnusedTemplates(f *Flow, path string) {
	if len(f.Templates) == 0 || slices.ContainsFunc(f.Stages, func(s Stage) bool { return s.IsInsertionPoint() }) {
		return
	}
	fmt.Fprintf(os.Stderr, "WARN: %s: templates are never used: no stage has stages_from\n", path)
}
