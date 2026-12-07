package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/akopichin/afm-engine/engine"
)

func newRetryCmd() *cobra.Command {
	var runID string
	cmd := &cobra.Command{
		Use:   "retry [stage-id]",
		Short: "Retry a failed stage (transitions failed -> pending)",
		Long:  "Retry a failed stage (transitions failed -> pending).\n\n" + offlineRunChoice,
		Example: "  afm retry backend-auth\n" +
			"  afm retry --run-id jwt-auth-20260416-152543-a3f9 backend-auth",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			stageID := args[0]
			var err error
			if runIDGiven(cmd) {
				err = engine.RetryOfflineInRun(runsDir(), runID, stageID)
			} else {
				err = engine.RetryOffline(runsDir(), stageID)
			}
			if err != nil {
				return offlineCLIError(cmd, err)
			}
			fmt.Printf("stage %q retried: run 'afm run' to restart\n", stageID)
			return nil
		},
	}
	addRunIDFlag(cmd, &runID)
	return cmd
}
