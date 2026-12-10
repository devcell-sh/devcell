package main

import (
	"fmt"
	"os"

	"github.com/devcell-sh/devcell/internal/cfg"
	"github.com/spf13/cobra"
)

func runConfigSchema(cmd *cobra.Command, args []string) error {
	_, err := fmt.Fprint(os.Stdout, string(cfg.EmbeddedSchema))
	return err
}

// configSchemaCmd is the primary path: `devcell config schema`.
var configSchemaCmd = &cobra.Command{
	Use:   "schema",
	Short: "Print the JSON Schema for devcell.toml",
	Long:  "Prints the JSON Schema (draft 2020-12) describing the devcell.toml config format. The schema is embedded at build time and matches the running binary's config surface.",
	Args:  cobra.NoArgs,
	RunE:  runConfigSchema,
}

// openapiCmd is the deprecated top-level alias: `devcell openapi`.
var openapiCmd = &cobra.Command{
	Use:        "openapi",
	Short:      "Print the JSON Schema for devcell.toml (use `devcell config schema` instead)",
	Hidden:     true,
	Deprecated: "use `devcell config schema` instead",
	Args:       cobra.NoArgs,
	RunE:       runConfigSchema,
}

func init() {
	configCmd.AddCommand(configSchemaCmd)
}
