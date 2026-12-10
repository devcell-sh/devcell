package main

import (
	"testing"
)

// --- New command paths ---

func TestCacheDiskCmd_Registered(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"cache", "disk"})
	if err != nil {
		t.Fatalf("cache disk not found: %v", err)
	}
	if cmd.Use != "disk" {
		t.Errorf("unexpected Use: %q", cmd.Use)
	}
}

func TestCacheDiskCmd_HasSubcommands(t *testing.T) {
	for _, sub := range []string{"push", "pull", "resolve"} {
		cmd, _, err := rootCmd.Find([]string{"cache", "disk", sub})
		if err != nil {
			t.Errorf("cache disk %s not found: %v", sub, err)
			continue
		}
		if cmd.RunE == nil {
			t.Errorf("cache disk %s has no RunE", sub)
		}
	}
}

func TestCacheNixCmd_Registered(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"cache", "nix"})
	if err != nil {
		t.Fatalf("cache nix not found: %v", err)
	}
	if cmd.Use != "nix" {
		t.Errorf("unexpected Use: %q", cmd.Use)
	}
}

func TestCacheNixCmd_HasSubcommands(t *testing.T) {
	for _, sub := range []string{"push", "pull"} {
		cmd, _, err := rootCmd.Find([]string{"cache", "nix", sub})
		if err != nil {
			t.Errorf("cache nix %s not found: %v", sub, err)
			continue
		}
		if cmd.RunE == nil {
			t.Errorf("cache nix %s has no RunE", sub)
		}
	}
}

func TestCleanReapCmd_Registered(t *testing.T) {
	for _, c := range cleanCmd.Commands() {
		if c.Name() == "reap" {
			return
		}
	}
	t.Fatal("`devcell clean reap` not registered on clean")
}

func TestConfigSchemaCmd_Registered(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"config", "schema"})
	if err != nil {
		t.Fatalf("config schema not found: %v", err)
	}
	if cmd.RunE == nil {
		t.Error("config schema has no RunE")
	}
}

func TestConfigExperimentalCmd_Registered(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"config", "experimental"})
	if err != nil {
		t.Fatalf("config experimental not found: %v", err)
	}
	if cmd.RunE == nil {
		t.Error("config experimental has no RunE")
	}
}

func TestPSCmd_AllFlag(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"ps"})
	if err != nil {
		t.Fatal(err)
	}
	f := cmd.Flags().Lookup("all")
	if f == nil {
		t.Fatal("--all flag not found on ps")
	}
	if f.DefValue != "false" {
		t.Errorf("--all default: %q, want false", f.DefValue)
	}
}

// --- Deprecated aliases ---

func TestDeprecated_ListCmd(t *testing.T) {
	if listCmd.Deprecated == "" {
		t.Error("list should be deprecated")
	}
	if !listCmd.Hidden {
		t.Error("list should be hidden")
	}
}

func TestDeprecated_ReapCmd(t *testing.T) {
	if reapCmd.Deprecated == "" {
		t.Error("reap should be deprecated")
	}
	if !reapCmd.Hidden {
		t.Error("reap should be hidden")
	}
}

func TestDeprecated_OpenapiCmd(t *testing.T) {
	if openapiCmd.Deprecated == "" {
		t.Error("openapi should be deprecated")
	}
	if !openapiCmd.Hidden {
		t.Error("openapi should be hidden")
	}
}

func TestDeprecated_ExperimentalCmd(t *testing.T) {
	if experimentalCmd.Deprecated == "" {
		t.Error("experimental should be deprecated")
	}
	if !experimentalCmd.Hidden {
		t.Error("experimental should be hidden")
	}
}

func TestDeprecated_DiskStoreCmd(t *testing.T) {
	if diskStoreCmd.Deprecated == "" {
		t.Error("disk-store should be deprecated")
	}
	if !diskStoreCmd.Hidden {
		t.Error("disk-store should be hidden")
	}
}

func TestDeprecated_NixStoreCmd(t *testing.T) {
	if nixStoreCmd.Deprecated == "" {
		t.Error("nix-store should be deprecated")
	}
	if !nixStoreCmd.Hidden {
		t.Error("nix-store should be hidden")
	}
}

