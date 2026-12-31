package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm-engine/engine"
	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/stagepack"
)

// As a fresh afm run would, without running agents or reading a journal. A non-nil show gets verdict and flow.
func validateFlowFile(ctx context.Context, path string, show io.Writer) (*flow.Flow, string, error) {
	f, packs, err := loadFlow(ctx, path, "")
	warnTokens(os.Stderr, packs)
	warnTemplates(os.Stderr, f)
	msg, err := checkLoadedFlow(f, packs, err)
	// Unresolved packs have no expanded form to show.
	if show != nil && packs.FlowPath != "" {
		// The verdict goes first: a line after the flow could change its last value.
		if err == nil {
			_, _ = fmt.Fprintf(show, "# %s\n", msg)
		}
		stagepack.Show(show, packs)
	}
	return f, msg, err
}

func warnTokens(w io.Writer, packs stagepack.Resolved) {
	for _, text := range stagepack.TokenWarnings(packs) {
		_, _ = fmt.Fprintf(w, "warning: %s\n", text)
	}
}

// f is nil for a flow that does not load.
func warnTemplates(w io.Writer, f *flow.Flow) {
	if f == nil {
		return
	}
	if len(f.Templates) == 0 {
		for _, point := range insertionPoints(f) {
			_, _ = fmt.Fprintf(w, "warning: insertion point %q can add nothing: the flow has no templates, so only an empty stage plan passes\n", point.ID)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Templates)) {
		if strings.TrimSpace(f.Templates[name].Description) == "" {
			_, _ = fmt.Fprintf(w, "warning: template %q has no description: the stage that writes a stage plan chooses templates by it\n", name)
		}
	}
}

func checkLoadedFlow(f *flow.Flow, packs stagepack.Resolved, loadErr error) (string, error) {
	if loadErr != nil {
		return "", fmt.Errorf("invalid flow.yaml: %w", nameMisplacedPreCompletion(packs.Bytes(), loadErr))
	}
	if err := validateHelperProfiles(f, packs); err != nil {
		return "", fmt.Errorf("invalid flow.yaml: %w", err)
	}
	if err := validateMoneyBudgetRates(f, packs); err != nil {
		return "", fmt.Errorf("invalid flow.yaml: %w", err)
	}
	if err := validateTemplates(f, packs); err != nil {
		return "", fmt.Errorf("invalid flow.yaml: %w", err)
	}
	size := fmt.Sprintf("%d stage(s)", len(f.Stages))
	if len(f.Templates) > 0 {
		size += fmt.Sprintf(", %d template(s)", len(f.Templates))
	}
	return fmt.Sprintf("OK: %q — %s, valid", f.Name, size), nil
}

// What afm run and engine Open refuse before a run exists.
func validateTemplates(f *flow.Flow, packs stagepack.Resolved) error {
	if len(f.Templates) == 0 {
		return nil
	}
	cfg, err := loadValidateConfig(packs)
	if err != nil {
		return err
	}
	// Verify commands of stages are left to the run.
	if err := config.ValidateVerifySpecs(&flow.Flow{Templates: f.Templates}, cfg); err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	return engine.CheckTemplates(f, cfg)
}

func insertionPoints(f *flow.Flow) []flow.Stage {
	return slices.DeleteFunc(slices.Clone(f.Stages), func(s flow.Stage) bool { return !s.IsInsertionPoint() })
}

// In a run of f that has added no stage yet.
func validateStagePlan(f *flow.Flow, path string) (string, error) {
	points := insertionPoints(f)
	if len(points) == 0 {
		return "", fmt.Errorf("stage plan %s: the flow has no insertion point (a stage with stages_from) to read it", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("stage plan: %w", err)
	}
	defer file.Close() //nolint:errcheck
	data, err := readStagePlan(file)
	if err != nil {
		return "", fmt.Errorf("stage plan %s: %w", path, err)
	}
	point := pointOfPlan(points, path)
	ids := make([]string, len(f.Stages))
	for i, s := range f.Stages {
		ids[i] = s.ID
	}
	plan, err := flow.CheckStagePlan(data, f.Templates, ids, point.StagePlanLimit())
	if err != nil {
		return "", fmt.Errorf("stage plan %s is not valid for insertion point %q:\n%w", path, point.ID, err)
	}
	return fmt.Sprintf("OK: stage plan %s — %d stage(s) for insertion point %q, valid", path, len(plan.Stages), point.ID), nil
}

// Reads only enough to tell it is over the limit.
func readStagePlan(file io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(file, flow.MaxStagePlanBytes+1))
	if err == nil && len(data) > flow.MaxStagePlanBytes {
		err = fmt.Errorf("the file is larger than %d bytes", flow.MaxStagePlanBytes)
	}
	return data, err
}

// Longest matching stages_from suffix wins (a/b.json also ends c/a/b.json).
// Otherwise the point taking the fewest stages: a plan it accepts fits every point.
func pointOfPlan(points []flow.Stage, path string) flow.Stage {
	file := filepath.ToSlash(absPath(path))
	readers := slices.DeleteFunc(slices.Clone(points), func(p flow.Stage) bool { return !strings.HasSuffix(file, "/"+p.StagesFrom) })
	if len(readers) > 0 {
		return slices.MaxFunc(readers, func(a, b flow.Stage) int { return cmp.Compare(len(a.StagesFrom), len(b.StagesFrom)) })
	}
	return slices.MinFunc(points, func(a, b flow.Stage) int { return cmp.Compare(a.StagePlanLimit(), b.StagePlanLimit()) })
}

const planningOnlyAssistantsError = "assistants requires an execution stage"

// Adds the pre_completion trigger the generic error omits; decoding flow.Flow reads every assistants: form.
func nameMisplacedPreCompletion(raw []byte, err error) error {
	if !strings.Contains(err.Error(), planningOnlyAssistantsError) {
		return err
	}
	var doc flow.Flow
	if yaml.Unmarshal(raw, &doc) != nil {
		return err
	}
	isPreCompletion := func(a flow.StageAssistant) bool { return a.Trigger == assistants.TriggerPreCompletion }
	for _, s := range doc.Definitions() {
		if !strings.Contains(err.Error(), fmt.Sprintf("stage %q:", s.ID)) {
			continue
		}
		if slices.ContainsFunc(s.Assistants, isPreCompletion) {
			return fmt.Errorf("%w (helper trigger %q is declared on it)", err, assistants.TriggerPreCompletion)
		}
	}
	return err
}

// Config is read only for a flow with helpers. Executors are not checked: PATH differs in the container.
func validateHelperProfiles(f *flow.Flow, packs stagepack.Resolved) error {
	if !declaresHelpers(f) {
		return nil
	}
	cfg, err := loadValidateConfig(packs)
	if err != nil {
		return err
	}
	return checkHelperProfiles(f, cfg, "")
}

// Config files, then the packs' recipes.
func loadValidateConfig(packs stagepack.Resolved) (config.Config, error) {
	home, _ := os.UserHomeDir()
	cfg, err := loadProductConfig(filepath.Join(home, config.AfmDir), fmDir())
	if err != nil {
		return config.Config{}, err
	}
	return stagepack.MergeConfig(cfg, packs), nil
}

func declaresHelpers(f *flow.Flow) bool {
	return len(f.Team) > 0 || slices.ContainsFunc(f.Definitions(), func(s flow.Stage) bool { return len(s.Assistants) > 0 })
}

// Engine's request-id namespace of team-created agents: in the journal index means it already exists.
const teamOperationPrefix = "team/"

// Checked whenever collaboration is on: the engine turns it off for an invalid registry after creating the run.
// runDir "" is a new run; members already created need no profile.
func checkHelperProfiles(f *flow.Flow, cfg config.Config, runDir string) error {
	if !cfg.Collaboration.IsEnabled() {
		engine.WarnAssistantsWithoutCollaboration(f.Definitions())
		engine.WarnTeamWithoutCollaboration(f.Team)
		return nil
	}
	reg, err := engine.BuildProfileRegistry(cfg)
	if err != nil {
		return fmt.Errorf("collaboration.profiles: %w (afm run would turn collaboration off)", err)
	}
	if err := engine.CheckStageAssistants(f.Stages, reg); err != nil {
		return err
	}
	return engine.CheckTeamProfiles(teamToCreate(f.Team, runDir), reg)
}

// An unreadable run keeps every member, the strict check of a new run.
func teamToCreate(team flow.Team, runDir string) flow.Team {
	if runDir == "" {
		return team
	}
	rs, err := implstate.LoadRunState(runDir)
	if err != nil {
		return team
	}
	return slices.DeleteFunc(slices.Clone(team), func(m flow.TeamMember) bool {
		_, created := rs.Assistants.OperationIndex[teamOperationPrefix+m.ID]
		return created
	})
}

// Refuses what engine Open refuses, with Open's scope: agent stages and verify agent steps under a money limit.
func validateMoneyBudgetRates(f *flow.Flow, packs stagepack.Resolved) error {
	if !declaresMoneyBudget(f) {
		return nil
	}
	cfg, err := loadValidateConfig(packs)
	if err != nil {
		return err
	}
	return checkMoneyBudgetRates(f, cfg)
}

func checkMoneyBudgetRates(f *flow.Flow, cfg config.Config) error {
	for _, stage := range f.Stages {
		scope := moneyBudgetScope(f, stage)
		if scope == "" {
			continue
		}
		for _, command := range stageAgentCommands(stage, cfg) {
			check := accounting.CheckExplicitRates(cfg.Pricing, cfg.UsageHint(command))
			if check.Status == accounting.RateCheckMissing {
				return fmt.Errorf("money budget of %s needs explicit rates: command %q, model %q, missing %s",
					scope, command, check.Key, strings.Join(check.Missing, ", "))
			}
		}
	}
	return nil
}

func declaresMoneyBudget(f *flow.Flow) bool {
	return hasMoneyLimit(f.Budget) || slices.ContainsFunc(f.Stages, func(s flow.Stage) bool { return hasMoneyLimit(s.Budget) })
}

func hasMoneyLimit(spec *budget.Spec) bool { return spec != nil && spec.MoneyUSD > 0 }

// Stage first, then run.
func moneyBudgetScope(f *flow.Flow, stage flow.Stage) budget.ScopeID {
	switch {
	case hasMoneyLimit(stage.Budget):
		return budget.StageScope(stage.ID)
	case hasMoneyLimit(f.Budget):
		return budget.RunScope()
	}
	return ""
}

// Includes verify agent steps.
func stageAgentCommands(stage flow.Stage, cfg config.Config) []string {
	var commands []string
	if !stage.RunsNoAgent() {
		commands = append(commands, cmp.Or(stage.Command, cfg.Client.Command))
	}
	for _, step := range stage.Verify.Steps {
		if step.Kind == flow.VerifyAgent && step.Command != "" {
			commands = append(commands, step.Command)
		}
	}
	return commands
}

func newValidateCmd() *cobra.Command {
	var showResolved bool
	var stagePlan string
	cmd := &cobra.Command{
		Use:   "validate <flow.yaml>",
		Short: "Validate a flow.yaml for a fresh run without running it",
		Long: "Validate a flow.yaml without running it: the flow itself with its stage packs expanded and, for stage\n" +
			"assistants: and a team:, that every helper's profile exists — the checks a fresh afm run does at startup.\n" +
			"The templates of its insertion points are checked like stages. --stage-plan checks a stage plan file as well: for\n" +
			"the insertion point whose stages_from ends the file's path, otherwise for the one with the lowest max_stages.\n" +
			"It reads no run journal, so it does not know which team agents an existing run already added.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var show io.Writer
			if showResolved {
				show = cmd.OutOrStdout()
			}
			f, msg, err := validateFlowFile(commandContext(cmd), args[0], show)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("stage-plan") {
				planMsg, err := validateStagePlan(f, stagePlan)
				if err != nil {
					return err
				}
				msg += "\n" + planMsg
			}
			// With the flow shown, the verdict already leads it as a comment.
			if !showResolved {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), msg)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&showResolved, "show-resolved", false, "print the flow as afm runs it: stage packs expanded, with each pack's source, parameters and overridden fields")
	cmd.Flags().StringVar(&stagePlan, "stage-plan", "", "also check this stage plan file against the flow, without a run")
	cmd.MarkFlagsMutuallyExclusive("show-resolved", "stage-plan") // the plan verdict would end the shown flow
	return cmd
}
