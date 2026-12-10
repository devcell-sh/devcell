package main

import (
	"strings"

	"github.com/spf13/cobra"
)

// listCmd is the deprecated top-level alias: `devcell list` → `devcell ps --all`.
var listCmd = &cobra.Command{
	Use:        "list",
	Short:      "List all cells (use `devcell ps --all` instead)",
	Hidden:     true,
	Deprecated: "use `devcell ps --all` instead",
	RunE: func(cmd *cobra.Command, args []string) error {
		psAll = true
		return runPS(cmd, args)
	},
}

func init() {
	rootCmd.AddCommand(listCmd)
}

// friendlyCellName strips the "devcell-" prefix from container names.
func friendlyCellName(name string) string {
	return strings.TrimPrefix(name, "devcell-")
}
