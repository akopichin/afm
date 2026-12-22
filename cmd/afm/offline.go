package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm-engine/host"
)

const runIDFlag = "run-id"

// offlineRunChoice is the part of the help of approve, retry and revise that tells which run they change.
const offlineRunChoice = `The command changes a stopped run. Without --run-id the stage picks it: the newest run that
holds the stage, when all the runs that hold it have one run name and the newest two of them
did not start in the same second. The run name is the part of the run ID before its start
time: the --worktree name the run was started with, otherwise the flow name. Otherwise, and
when a run that may hold the stage cannot be read, the command changes nothing and prints
how to repeat it with --run-id. With --run-id it changes only that run: the run ID is the
name of the run's directory in .afm/runs.`

func addRunIDFlag(cmd *cobra.Command, runID *string) {
	cmd.Flags().StringVar(runID, runIDFlag, "", "change only this run: the name of its directory in .afm/runs")
}

// runIDGiven tells the two ways of addressing apart: an empty --run-id is an invalid run ID, not the stage alone.
func runIDGiven(cmd *cobra.Command) bool {
	return cmd.Flags().Changed(runIDFlag)
}

// offlineCLIError words the errors of an offline command for the CLI. A refusal, and a stage that does not tell
// which run is meant (with the commands that name it), print why and exit without the usage text.
func offlineCLIError(cmd *cobra.Command, err error) error {
	var status *engine.StatusError
	switch {
	case errors.Is(err, engine.ErrRunActive):
		return refuseOffline(cmd, activeRunMessage(cmd, err))
	case errors.As(err, &status), errors.Is(err, engine.ErrNoRunForStage), errors.Is(err, engine.ErrNotApplied),
		invalidRunIDGiven(cmd):
		return refuseOffline(cmd, err.Error())
	}
	var lookup *engine.RunLookupError
	if !errors.As(err, &lookup) {
		return err
	}
	var lines []string
	switch {
	case errors.Is(err, engine.ErrAmbiguousRun):
		lines = append(lines, fmt.Sprintf("stage %q is in more than one run, so afm changed nothing: the runs that "+
			"hold it have different run names (the part of a run ID before its start time: the --worktree name of "+
			"the run, otherwise its flow name), or the newest two of them started in the same second. Repeat the "+
			"command with the run you mean:", lookup.StageID))
		for _, runID := range lookup.RunIDs {
			lines = append(lines, "  "+commandForRun(cmd, shellQuote(runID), lookup.StageID))
		}
	case errors.Is(err, engine.ErrRunUnreadable):
		lines = append(lines, fmt.Sprintf("cannot tell which run holds stage %q: run %s cannot be read (%v), and afm "+
			"does not fall back to another run, so it changed nothing. To change another run, name it "+
			"(the run IDs are the directory names in %s):",
			lookup.StageID, strings.Join(lookup.RunIDs, ", "), lookup.Err, runsDir()))
		lines = append(lines, "  "+commandForRun(cmd, runIDPlaceholder, lookup.StageID))
	default:
		return err
	}
	return refuseOffline(cmd, strings.Join(withStdinNote(cmd, lines), "\n"))
}

// activeRunMessage names the run another process holds. Without --run-id the stage picked that run, so the message
// also prints the command that changes a stopped run instead.
func activeRunMessage(cmd *cobra.Command, err error) string {
	subject := "run"
	var active *engine.RunActiveError
	if errors.As(err, &active) {
		subject = "run " + active.RunID
	}
	msg := fmt.Sprintf("%s is active — %s via the dashboard, or stop `afm run` first", subject, cmd.Name())
	if runIDGiven(cmd) {
		return msg
	}
	msg += fmt.Sprintf(". To change a stopped run instead, name it with --%s (the run IDs are the directory names "+
		"in %s):", runIDFlag, runsDir())
	lines := []string{msg, "  " + commandForRun(cmd, runIDPlaceholder, cmd.Flags().Arg(0))}
	return strings.Join(withStdinNote(cmd, lines), "\n")
}

// withStdinNote adds the last line of a printed repeat: revise read its feedback from stdin, and the repeat does too.
func withStdinNote(cmd *cobra.Command, lines []string) []string {
	if readsFeedbackFromStdin(cmd) {
		lines = append(lines, "Pass the feedback on stdin again, as before.")
	}
	return lines
}

// refuseOffline prints the reason the command changed nothing and exits without the usage text.
func refuseOffline(cmd *cobra.Command, reason string) error {
	cmd.PrintErrln(cmd.ErrPrefix(), reason)
	return &host.ExitError{Code: 1, Silent: true}
}

// invalidRunIDGiven: --run-id was given and cannot name a run directory, so the engine refused it.
func invalidRunIDGiven(cmd *cobra.Command) bool {
	id, _ := cmd.Flags().GetString(runIDFlag)
	_, ok := runStartTime(id)
	return runIDGiven(cmd) && !ok
}

// runIDPlaceholder stands for a run ID in a printed command. It is quoted, so an ID with a space replaces the text
// between the quotes and stays one argument.
const runIDPlaceholder = "'<run-id>'"

// commandForRun is the command line that repeats cmd for one run: the afm root, the other flags given, --run-id and
// the stage. runID is already a shell word: a quoted run ID or a placeholder.
func commandForRun(cmd *cobra.Command, runID, stageID string) string {
	words := append(commandWords(cmd), "--"+runIDFlag+"="+runID)
	if strings.HasPrefix(stageID, "-") {
		words = append(words, "--") // a stage ID may start with a dash
	}
	return strings.Join(append(words, shellQuote(stageID)), " ")
}

// commandWords begins the command line that repeats cmd: afm, the command, the afm root and the other flags given,
// internal (hidden) ones left out.
func commandWords(cmd *cobra.Command) []string {
	words := []string{"afm", cmd.Name()}
	if cmd.Flags().Changed(rootDirFlag) || os.Getenv(rootDirEnv) != "" {
		// A root given by AFM_DIR is written out too: the repeat may run without the variable.
		words = append(words, "--"+rootDirFlag+"="+shellQuote(rootDir))
	}
	cmd.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Name != rootDirFlag && !flag.Hidden {
			words = append(words, "--"+flag.Name+"="+shellQuote(flag.Value.String()))
		}
	})
	return words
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
