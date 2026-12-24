package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxStagePlanBytes is the largest stage plan file. Read one byte more: a file cut at the limit could pass as whole.
const MaxStagePlanBytes = 256 << 10

const (
	stagePlanVersion = 1
	// maxPlannedIDBytes keeps an id, which an agent makes up, within what file systems take as a directory name.
	maxPlannedIDBytes = 100
)

var (
	stagePlanKeys    = []string{"version", keyStages}
	plannedStageKeys = []string{"id", "template", "name", "task", keyDependsOn}
)

// StagePlan is the file an insertion point reads: the stages a stage of the run decided to add there.
type StagePlan struct {
	Stages []PlannedStage `json:"stages"`
}

// PlannedStage is one stage to add. It picks a template and gives it a task; what runs and how it is checked is the
// template's alone.
type PlannedStage struct {
	ID       string `json:"id"`
	Template string `json:"template"`
	Name     string `json:"name,omitempty"`
	Task     string `json:"task,omitempty"`
	// DependsOn names stages of the same plan; empty means the dependencies of the insertion point.
	DependsOn []string `json:"depends_on,omitempty"`
}

// CheckStagePlan reads a stage plan file and validates it against the run (see Validate). The error names, one per
// line, everything the file must change; a plan is returned only without one.
func CheckStagePlan(data []byte, templates map[string]Stage, taken []string, limit int) (StagePlan, error) {
	plan, readErr := ParseStagePlan(data)
	if err := errors.Join(readErr, plan.Validate(templates, taken, limit)); err != nil {
		return StagePlan{}, err
	}
	return plan, nil
}

// ParseStagePlan reads the format of a stage plan file and names everything wrong with it. The plan holds what could
// be read next to an error, so that Validate can go on from there.
func ParseStagePlan(data []byte) (StagePlan, error) {
	if len(data) > MaxStagePlanBytes {
		return StagePlan{}, fmt.Errorf("the file is %d bytes, the limit is %d", len(data), MaxStagePlanBytes)
	}
	var errs []error
	if valid := validUTF8Len(data); valid < len(data) { // encoding/json would replace the bad bytes silently
		errs = append(errs, fmt.Errorf("line %d: not valid UTF-8", lineAt(data, valid)))
	}
	var syntax *json.SyntaxError
	if err := json.Unmarshal(data, new(json.RawMessage)); errors.As(err, &syntax) {
		errs = append(errs, fmt.Errorf("line %d: not valid JSON: %w", lineAt(data, int(syntax.Offset)), err))
		return StagePlan{}, errors.Join(errs...)
	}
	fields, repeated, ok := jsonFields(data)
	if !ok {
		errs = append(errs, errors.New("the plan must be an object with version and stages"))
		return StagePlan{}, errors.Join(errs...)
	}
	errs = append(errs, checkFieldNames("", "a plan", fields, repeated, stagePlanKeys)...)
	var version int
	if json.Unmarshal(fields["version"], &version) != nil || version != stagePlanVersion {
		errs = append(errs, fmt.Errorf("version must be %d", stagePlanVersion))
	}
	var items []json.RawMessage
	if json.Unmarshal(fields[keyStages], &items) != nil || items == nil {
		errs = append(errs, errors.New("stages must be a list; [] adds nothing"))
	}
	plan := StagePlan{Stages: make([]PlannedStage, len(items))}
	for i, item := range items {
		s, stageErrs := parsePlannedStage(i, item)
		plan.Stages[i] = s
		errs = append(errs, stageErrs...)
	}
	return plan, errors.Join(errs...)
}

// validUTF8Len returns how many bytes at the start of data are valid UTF-8.
func validUTF8Len(data []byte) int {
	n := 0
	for n < len(data) {
		r, size := utf8.DecodeRune(data[n:])
		if r == utf8.RuneError && size == 1 {
			break
		}
		n += size
	}
	return n
}

func lineAt(data []byte, offset int) int { return 1 + bytes.Count(data[:offset], []byte("\n")) }

func parsePlannedStage(index int, data []byte) (PlannedStage, []error) {
	fields, repeated, ok := jsonFields(data)
	if !ok {
		return PlannedStage{}, []error{fmt.Errorf("stages[%d] must be an object", index)}
	}
	var s PlannedStage
	idErr := decodeText(fields, "id", &s.ID)
	at := s.at(index) + ": "
	errs := checkFieldNames(at, "a stage", fields, repeated, plannedStageKeys)
	fieldErrs := []error{
		idErr,
		decodeText(fields, "template", &s.Template),
		decodeText(fields, "name", &s.Name),
		decodeText(fields, "task", &s.Task),
	}
	fieldErrs = append(fieldErrs, decodeDependsOn(fields, &s.DependsOn)...)
	for _, err := range fieldErrs {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s%w", at, err))
		}
	}
	return s, errs
}

// Validate checks the plan against the run it is added to. templates are the flow's, taken holds the id of every stage
// of the run, the insertion point included, and limit is StagePlanLimit of that point.
func (p StagePlan) Validate(templates map[string]Stage, taken []string, limit int) error {
	var errs []error
	if len(p.Stages) > limit {
		errs = append(errs, fmt.Errorf("the plan has %d stages, the limit is %d", len(p.Stages), limit))
	}
	owners := make(map[string]string, len(taken)+len(p.Stages)) // id in lower case → who has it
	for _, id := range taken {
		owners[strings.ToLower(id)] = fmt.Sprintf("stage %q of the run", id)
	}
	ids := make([]string, len(p.Stages))
	deps := make(map[string][]string, len(p.Stages))
	for i, s := range p.Stages {
		ids[i] = s.ID
		if s.ID != "" { // nothing can depend on a stage without an id
			deps[s.ID] = append(deps[s.ID], s.DependsOn...) // a repeated id must not hide a cycle
		}
	}
	for i, s := range p.Stages {
		at := s.at(i)
		if s.ID == "" {
			errs = append(errs, fmt.Errorf("%s: id is required", at))
		} else {
			if !StageIDSafe(s.ID) || len(s.ID) > maxPlannedIDBytes {
				errs = append(errs, fmt.Errorf("%s: id must match [A-Za-z0-9._-] (not \".\" or \"..\"), at most %d characters", at, maxPlannedIDBytes))
			}
			fold := strings.ToLower(s.ID)
			if owner, isTaken := owners[fold]; isTaken {
				errs = append(errs, fmt.Errorf("%s: id is taken by %s; letter case does not count", at, owner))
			} else {
				owners[fold] = at
			}
		}
		if s.Template == "" {
			errs = append(errs, fmt.Errorf("%s: template is required", at))
		} else if _, ok := templates[s.Template]; !ok {
			errs = append(errs, fmt.Errorf("%s: unknown template %s; the flow has %s", at, quoted(s.Template), templateNames(templates)))
		}
		for _, dep := range s.DependsOn {
			if _, ok := deps[dep]; !ok {
				errs = append(errs, fmt.Errorf("%s: depends_on %s is not a stage of this plan", at, quoted(dep)))
			}
		}
	}
	for _, id := range cycles(ids, deps) {
		errs = append(errs, fmt.Errorf("depends_on has a cycle through %s", quoted(id)))
	}
	return errors.Join(errs...)
}

// at names the stage in an error: its place in the plan and its id, when it has one.
func (s PlannedStage) at(index int) string {
	if s.ID == "" {
		return fmt.Sprintf("stages[%d]", index)
	}
	return fmt.Sprintf("stages[%d] (%s)", index, quoted(s.ID))
}

func templateNames(templates map[string]Stage) string {
	if len(templates) == 0 {
		return "no templates"
	}
	names := slices.Sorted(maps.Keys(templates))
	for i, name := range names {
		names[i] = strconv.Quote(name)
	}
	return strings.Join(names, ", ")
}

// quoted cuts long text of the file short: many errors may repeat it.
func quoted(s string) string {
	if len(s) > maxPlannedIDBytes {
		s = s[:maxPlannedIDBytes] + "..."
	}
	return strconv.Quote(s)
}

// jsonFields splits a JSON object into its fields and lists the repeated keys; ok is false for any other value.
// Decoding into a struct would accept a key in any letter case and drop the first of two equal keys silently.
func jsonFields(data []byte) (fields map[string]json.RawMessage, repeated []string, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return nil, nil, false
	}
	fields = map[string]json.RawMessage{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, nil, false
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, nil, false
		}
		if _, seen := fields[key]; seen {
			repeated = append(repeated, key)
		}
		fields[key] = value
	}
	return fields, repeated, true
}

func checkFieldNames(at, what string, fields map[string]json.RawMessage, repeated, known []string) []error {
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if !slices.Contains(known, key) {
			errs = append(errs, fmt.Errorf("%sunknown key %s; %s takes %s", at, quoted(key), what, strings.Join(known, ", ")))
		}
	}
	for _, key := range repeated {
		errs = append(errs, fmt.Errorf("%skey %s is repeated", at, quoted(key)))
	}
	return errs
}

// decodeText reads an optional string field.
func decodeText(fields map[string]json.RawMessage, key string, dst *string) error {
	raw, ok := fields[key]
	if !ok {
		return nil
	}
	return decodeString(raw, key, dst)
}

// decodeString refuses null: it says nothing an absent value does not.
func decodeString(raw []byte, what string, dst *string) error {
	var text *string
	if json.Unmarshal(raw, &text) != nil || text == nil {
		return fmt.Errorf("%s must be a string", what)
	}
	*dst = *text
	return nil
}

// decodeDependsOn keeps every id it can read, so that a wrong one does not hide what is wrong with the others.
func decodeDependsOn(fields map[string]json.RawMessage, dst *[]string) []error {
	raw, ok := fields[keyDependsOn]
	if !ok {
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return []error{errors.New("depends_on must be a list of stage ids")}
	}
	var errs []error
	for i, item := range items {
		var id string
		if err := decodeString(item, fmt.Sprintf("depends_on[%d]", i), &id); err != nil {
			errs = append(errs, err)
			continue
		}
		*dst = append(*dst, id)
	}
	return errs
}
