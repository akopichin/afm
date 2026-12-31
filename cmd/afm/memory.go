package main

import "github.com/spf13/cobra"

func newMemoryCmd() *cobra.Command {
	c := &cobra.Command{Use: "memory", Short: "Agent-memory maintenance commands"}
	c.AddCommand(newMemoryRebuildCmd())
	return c
}
