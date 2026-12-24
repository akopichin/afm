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

// validateFlowFile checks a flow.yaml as a fresh afm run would, packs expanded and every helper's profile present,
// without running agents or reading a run journal, and returns the flow with the verdict on it. A non-nil show gets the
// verdict comment and the flow afm parses.
func validateFlowFile(ctx context.Context, path string, show io.Writer) (*flow.Flow, string, error) {
	f, packs, err := loadFlow(ctx, path, "")
	warnTokens(os.Stderr, packs)
	warnTemplates(os.Stderr, f)
	msg, err := checkLoadedFlow(f, packs, err)
	// A flow whose packs could not be resolved has no expanded form to show.
	if show != nil && packs.FlowPath != "" {
		// The verdict goes first: a line after the flow could change its last value.
		if err == nil {
			_, _ = fmt.Fprintf(show, "# %s\n", msg)
		}
		stagepack.Show(show, packs)
	}
	return f, msg, err
}

// warnTokens prints a warning for every pack stage whose parameters or overrides look like an access token.
func warnTokens(w io.Writer, packs stagepack.Resolved) {
	for _, text := range stagepack.TokenWarnings(packs) {
		_, _ = fmt.Fprintf(w, "warning: %s\n", text)
	}
}

// warnTemplates prints a warning for every template without a description and for every insertion point that has no
// template to make a stage from. f is nil for a flow that does not load.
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

// checkLoadedFlow is the verdict on a flow loadFlow returned with loadErr.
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

// validateTemplates refuses the templates afm run and engine Open refuse before a run exists.
func validateTemplates(f *flow.Flow, packs stagepack.Resolved) error {
	if len(f.Templates) == 0 {
		return nil
	}
	cfg, err := loadValidateConfig(packs)
	if err != nil {
		return err
	}
	// The templates alone: validate leaves the verify commands of the stages to the run.
	if err := config.ValidateVerifySpecs(&flow.Flow{Templates: f.Templates}, cfg); err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	return engine.CheckTemplates(f, cfg)
}

func insertionPoints(f *flow.Flow) []flow.Stage {
	return slices.DeleteFunc(slices.Clone(f.Stages), func(s flow.Stage) bool { return !s.IsInsertionPoint() })
}

// validateStagePlan checks the stage plan file at path as its insertion point would, in a run of f that has added no
// stage yet.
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

// readStagePlan reads no more of the file than tells that it is over the limit.
func readStagePlan(file io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(file, flow.MaxStagePlanBytes+1))
	if err == nil && len(data) > flow.MaxStagePlanBytes {
		err = fmt.Errorf("the file is larger than %d bytes", flow.MaxStagePlanBytes)
	}
	return data, err
}

// pointOfPlan returns the point whose stages_from ends path, as in a run's directory: the longest one, since a/b.json
// ends the path of c/a/b.json too. For any other file it is the point that takes the fewest stages: a plan it accepts
// fits every point.
func pointOfPlan(points []flow.Stage, path string) flow.Stage {
	file := filepath.ToSlash(absPath(path))
	readers := slices.DeleteFunc(slices.Clone(points), func(p flow.Stage) bool { return !strings.HasSuffix(file, "/"+p.StagesFrom) })
	if len(readers) > 0 {
		return slices.MaxFunc(readers, func(a, b flow.Stage) int { return cmp.Compare(len(a.StagesFrom), len(b.StagesFrom)) })
	}
	return slices.MinFunc(points, func(a, b flow.Stage) int { return cmp.Compare(a.StagePlanLimit(), b.StagePlanLimit()) })
}

// planningOnlyAssistantsError is the contracts message for helpers on a stage that never reaches completion.
const planningOnlyAssistantsError = "assistants requires an execution stage"

// nameMisplacedPreCompletion names the pre_completion trigger the generic planning-only error omits in the parsed raw
// flow; other errors pass through. Decoding into flow.Flow reads every assistants: form, so no helper is missed.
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

// validateHelperProfiles checks the helpers against the profiles afm run would have, packs' included; config is read
// only for a flow with helpers. Whether an executor exists here is not checked: PATH differs in the container.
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

// loadValidateConfig is the configuration afm run would use for the flow: config files, then the packs' recipes.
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

// teamOperationPrefix is the engine's request-id namespace of the agent a team member creates; its presence in a
// run's journal index means the member's agent already exists with its own saved profile snapshot.
const teamOperationPrefix = "team/"

// checkHelperProfiles is validateHelperProfiles against an already assembled config. The assembled registry is
// checked whenever collaboration is on, because the engine turns collaboration off for an invalid one after it
// created the run. runDir is the run being continued, or "" for a new one: members it already created need no profile.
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

// teamToCreate drops the members whose agent the run in runDir already created. An unreadable run keeps every
// member, which is the strict check a new run gets.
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

// validateMoneyBudgetRates refuses what engine Open refuses: a money budget over an agent command whose model has
// no explicit rates. The scope is Open's: agent stages and verify agent steps under a money limit.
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

// checkMoneyBudgetRates is validateMoneyBudgetRates against an already assembled config.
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

// moneyBudgetScope is the nearest scope above the stage with a money limit: the stage first, then the run.
func moneyBudgetScope(f *flow.Flow, stage flow.Stage) budget.ScopeID {
	switch {
	case hasMoneyLimit(stage.Budget):
		return budget.StageScope(stage.ID)
	case hasMoneyLimit(f.Budget):
		return budget.RunScope()
	}
	return ""
}

// stageAgentCommands lists the agent commands a stage runs: its own or the default client, and the commands of
// its verify agent steps.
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
	cmd.MarkFlagsMutuallyExclusive("show-resolved", "stage-plan") // the verdict on the plan would end the shown flow
	return cmd
}
