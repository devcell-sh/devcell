package main

import (
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// mirrorCmd creates a command that shares the same flags and RunE as src
// but can be registered under a different parent. Flag state is shared:
// both commands read from the same pflag.Value pointers. Required-flag
// annotations are copied so validation works on both paths.
func mirrorCmd(src *cobra.Command) *cobra.Command {
	c := &cobra.Command{
		Use:   src.Use,
		Short: src.Short,
		Long:  src.Long,
		RunE:  src.RunE,
	}
	src.Flags().VisitAll(func(f *pflag.Flag) {
		c.Flags().AddFlag(f)
		if a, ok := f.Annotations[cobra.BashCompOneRequiredFlag]; ok && len(a) > 0 && a[0] == "true" {
			_ = c.MarkFlagRequired(f.Name)
		}
	})
	return c
}
