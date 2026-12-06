package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/akopichin/afm-engine/engine"
)

const runIDFlag = "run-id"

// offlineRunChoice is the part of the help of approve, retry and revise that tells which run they change.
const offlineRunChoice = `The command changes a stopped run. Without --run-id it changes the newest run that holds
the stage, when the runs that hold it are of one flow. When runs of several flows hold the
stage, or runs of one flow started in the same second, or a run that may hold it cannot be
read, it changes nothing and prints the command to repeat with --run-id. With --run-id it
changes only that run: the run ID is the name of the run's directory in .afm/runs.`

func addRunIDFlag(cmd *cobra.Command, runID *string) {
	cmd.Flags().StringVar(runID, runIDFlag, "", "change only this run: the name of its directory in .afm/runs")
}

// runIDGiven tells the two ways of addressing apart: an empty --run-id is an invalid run ID, not the stage alone.
func runIDGiven(cmd *cobra.Command) bool {
	return cmd.Flags().Changed(runIDFlag)
}

// offlineCLIError words the errors of an offline command for the CLI. When the stage alone does not tell which run
// is meant, it prints why and the commands that name the run, and exits without the usage text.
func offlineCLIError(cmd *cobra.Command, err error) error {
	if errors.Is(err, engine.ErrRunActive) {
		return fmt.Errorf("run is active — %s via the dashboard, or stop `afm run` first", cmd.Name())
	}
	var lookup *engine.RunLookupError
	if !errors.As(err, &lookup) || errors.Is(err, engine.ErrNoRunForStage) {
		return err
	}
	cmd.PrintErrln(cmd.ErrPrefix(), runChoiceMessage(cmd, lookup))
	return &ExitError{Code: 1, Silent: true}
}

func runChoiceMessage(cmd *cobra.Command, lookup *engine.RunLookupError) string {
	var lines []string
	if errors.Is(lookup, engine.ErrAmbiguousRun) {
		lines = append(lines, fmt.Sprintf("stage %q is in more than one run (runs of different flows, or runs of one "+
			"flow started in the same second), so afm changed nothing. Repeat the command with the run you mean:",
			lookup.StageID))
		for _, runID := range lookup.RunIDs {
			lines = append(lines, "  "+commandForRun(cmd, shellQuote(runID), lookup.StageID))
		}
	} else {
		lines = append(lines, fmt.Sprintf("cannot tell which run holds stage %q: run %s cannot be read (%v), and afm "+
			"does not fall back to an older run, so it changed nothing. To change another run, name it "+
			"(the run IDs are the directory names in %s):",
			lookup.StageID, strings.Join(lookup.RunIDs, ", "), lookup.Err, runsDir()))
		lines = append(lines, "  "+commandForRun(cmd, "<run-id>", lookup.StageID))
	}
	if readsFeedbackFromStdin(cmd) {
		lines = append(lines, "Pass the feedback on stdin again, as before.")
	}
	return strings.Join(lines, "\n")
}

// commandForRun is the command line that repeats cmd for one run: the flags given, --run-id and the stage. runID is
// already a shell word: a quoted run ID or a placeholder.
func commandForRun(cmd *cobra.Command, runID, stageID string) string {
	words := []string{"afm", cmd.Name()}
	cmd.Flags().Visit(func(flag *pflag.Flag) {
		words = append(words, "--"+flag.Name+"="+shellQuote(flag.Value.String()))
	})
	words = append(words, "--"+runIDFlag+"="+runID)
	if strings.HasPrefix(stageID, "-") {
		words = append(words, "--") // a stage ID may start with a dash
	}
	return strings.Join(append(words, shellQuote(stageID)), " ")
}

// readsFeedbackFromStdin: revise with an empty or no --feedback read the feedback from stdin, and so does its repeat.
func readsFeedbackFromStdin(cmd *cobra.Command) bool {
	flag := cmd.Flags().Lookup(feedbackFlag)
	return flag != nil && flag.Value.String() == ""
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shellQuote quotes s for a POSIX shell, unless a shell takes it as one word as it is.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
