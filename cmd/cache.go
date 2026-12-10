package main

import "github.com/spf13/cobra"

var cacheCmd = &cobra.Command{
	Use:   "cache",
	Short: "Manage OCI cache artifacts (CI pipeline)",
}

var cacheDiskCmd = &cobra.Command{
	Use:   "disk",
	Short: "Push, pull, or resolve VM disk images as OCI artifacts",
}

var cacheNixCmd = &cobra.Command{
	Use:   "nix",
	Short: "Push or pull /nix volumes as OCI layers",
}

func init() {
	cacheCmd.AddCommand(cacheDiskCmd)
	cacheCmd.AddCommand(cacheNixCmd)
	rootCmd.AddCommand(cacheCmd)
}
