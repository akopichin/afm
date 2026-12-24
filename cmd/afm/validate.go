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
// without running agents or reading a run journal. A non-nil show gets the verdict comment and the flow afm parses.
func validateFlowFile(ctx context.Context, path string, show io.Writer) (string, error) {
	f, packs, err := loadFlow(ctx, path, "")
	warnTokens(os.Stderr, packs)
	warnUndescribedTemplates(os.Stderr, f)
	msg, err := checkLoadedFlow(f, packs, err)
	// A flow whose packs could not be resolved has no expanded form to show.
	if show != nil && packs.FlowPath != "" {
		// The verdict goes first: a line after the flow could change its last value.
		if err == nil {
			_, _ = fmt.Fprintf(show, "# %s\n", msg)
		}
		stagepack.Show(show, packs)
	}
	return msg, err
}

// warnTokens prints a warning for every pack stage whose parameters or overrides look like an access token.
func warnTokens(w io.Writer, packs stagepack.Resolved) {
	for _, text := range stagepack.TokenWarnings(packs) {
		_, _ = fmt.Fprintf(w, "warning: %s\n", text)
	}
}

// warnUndescribedTemplates prints a warning for every template without a description. f is nil for a flow that does not
// load.
func warnUndescribedTemplates(w io.Writer, f *flow.Flow) {
	if f == nil {
		return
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
	return fmt.Sprintf("OK: %q — %d stage(s), valid", f.Name, len(f.Stages)), nil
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
	for _, s := range doc.Stages {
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
	return len(f.Team) > 0 || slices.ContainsFunc(f.Stages, func(s flow.Stage) bool { return len(s.Assistants) > 0 })
}

// teamOperationPrefix is the engine's request-id namespace of the agent a team member creates; its presence in a
// run's journal index means the member's agent already exists with its own saved profile snapshot.
const teamOperationPrefix = "team/"

// checkHelperProfiles is validateHelperProfiles against an already assembled config. The assembled registry is
// checked whenever collaboration is on, because the engine turns collaboration off for an invalid one after it
// created the run. runDir is the run being continued, or "" for a new one: members it already created need no profile.
func checkHelperProfiles(f *flow.Flow, cfg config.Config, runDir string) error {
	if !cfg.Collaboration.IsEnabled() {
		engine.WarnAssistantsWithoutCollaboration(f.Stages)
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
// its verify agent steps. A script stage runs no agent.
func stageAgentCommands(stage flow.Stage, cfg config.Config) []string {
	var commands []string
	if !stage.IsScript() {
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
	cmd := &cobra.Command{
		Use:   "validate <flow.yaml>",
		Short: "Validate a flow.yaml for a fresh run without running it",
		Long: "Validate a flow.yaml without running it: the flow itself with its stage packs expanded and, for stage\n" +
			"assistants: and a team:, that every helper's profile exists — the checks a fresh afm run does at startup.\n" +
			"It reads no run journal, so it does not know which team agents an existing run already added.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var show io.Writer
			if showResolved {
				show = cmd.OutOrStdout()
			}
			msg, err := validateFlowFile(commandContext(cmd), args[0], show)
			if err != nil {
				return err
			}
			// With the flow shown, the verdict already leads it as a comment.
			if !showResolved {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), msg)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&showResolved, "show-resolved", false, "print the flow as afm runs it: stage packs expanded, with each pack's source, parameters and overridden fields")
	return cmd
}
