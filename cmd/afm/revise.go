package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/akopichin/afm-engine/engine"
)

const feedbackFlag = "feedback"

func newReviseCmd() *cobra.Command {
	var feedback, runID string

	cmd := &cobra.Command{
		Use:   "revise <stage-id>",
		Short: "Send feedback for plan revision",
		Long: "Send feedback for plan revision. Without --feedback the feedback is read from stdin.\n\n" +
			offlineRunChoice,
		Example: "  afm revise backend-auth --feedback \"Need to add Redis for the token blacklist\"\n" +
			"  afm revise --run-id jwt-auth-20260416-152543-a3f9 backend-auth < feedback.md",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			stageID := args[0]

			text := feedback
			if text == "" {
				data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
				if err != nil {
					return fmt.Errorf("read stdin: %w", err)
				}
				text = strings.TrimSpace(string(data))
			}
			if text == "" {
				return errors.New("feedback is required (use --feedback or stdin)")
			}

			var err error
			if runIDGiven(cmd) {
				err = engine.ReviseOfflineInRun(runsDir(), runID, stageID, text)
			} else {
				err = engine.ReviseOffline(runsDir(), stageID, text)
			}
			if err != nil {
				return offlineCLIError(cmd, err)
			}

			fmt.Printf("feedback saved for stage %q -- orchestrator will re-plan\n", stageID)
			return nil
		},
	}
	cmd.Flags().StringVar(&feedback, feedbackFlag, "", "feedback text for plan revision")
	addRunIDFlag(cmd, &runID)
	return cmd
}
