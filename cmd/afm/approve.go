package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/akopichin/afm-engine/engine"
)

func newApproveCmd() *cobra.Command {
	var runID string
	cmd := &cobra.Command{
		Use:   "approve [stage-id]",
		Short: "Approve a stage plan (transitions awaiting_approval → ready)",
		Long:  "Approve a stage plan (transitions awaiting_approval → ready).\n\n" + offlineRunChoice,
		Example: "  afm approve backend-auth\n" +
			"  afm approve --run-id jwt-auth-20260416-152543-a3f9 backend-auth",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			stageID := args[0]
			var err error
			if runIDGiven(cmd) {
				err = engine.ApproveOfflineInRun(runsDir(), runID, stageID)
			} else {
				err = engine.ApproveOffline(runsDir(), stageID)
			}
			if err != nil {
				return offlineCLIError(cmd, err)
			}
			fmt.Printf("approved stage %q: ready to run\n", stageID)
			return nil
		},
	}
	addRunIDFlag(cmd, &runID)
	return cmd
}
