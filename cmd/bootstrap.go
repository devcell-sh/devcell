package main

import (
	"os"

	"github.com/devcell-sh/devcell/internal/bootstrap"
	"github.com/devcell-sh/devcell/internal/cfg"
	"github.com/devcell-sh/devcell/internal/experiments"
	"github.com/devcell-sh/devcell/internal/nixhome"
	"github.com/devcell-sh/devcell/internal/scan"
	"github.com/devcell-sh/devcell/internal/version"
	"github.com/spf13/cobra"
)

var bootstrapCmd = &cobra.Command{
	Use:   "bootstrap",
	Short: "Install the devcell nix environment into this container",
	Long: `Installs nix, home-manager, system tools, and s6 services into an
existing Linux container. Reads stack and modules from devcell.toml.

Requires root. Safe to re-run (idempotent).

Requires the engine-bootstrap experimental feature.`,
	RunE: runBootstrap,
}

func init() {
	rootCmd.AddCommand(bootstrapCmd)
}

func runBootstrap(cmd *cobra.Command, _ []string) error {
	applyOutputFlags()

	cwd := scan.MustCwd()
	cellCfg := cfg.LoadFromOS("", cwd)
	exp, err := experimental(cellCfg.Cell)
	if err != nil {
		return err
	}
	if err := experiments.Require(exp, experiments.Bootstrap, "devcell bootstrap"); err != nil {
		return err
	}

	stack := cellCfg.Cell.ResolvedStack()
	modules := cellCfg.Cell.Modules

	nixhomeRef := nixhome.ResolveNixhomeRef(version.Version)

	w := os.Stderr
	return bootstrap.Run(cmd.Context(), bootstrap.Options{
		Stack:      stack,
		Modules:    modules,
		McpEnabled: cellCfg.Mcp.Enabled,
		NixhomeRef: nixhomeRef,
		Debug:      scanFlag("--debug"),
		Writer:     w,
	})
}
