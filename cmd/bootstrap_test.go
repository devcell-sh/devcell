package main

import (
	"strings"
	"testing"
)

func TestBootstrapCmd_RequiresExperiment(t *testing.T) {
	cmd := bootstrapCmd
	cmd.SetArgs([]string{})
	err := cmd.RunE(cmd, nil)
	if err == nil {
		t.Fatal("bootstrap should require engine-bootstrap experiment")
	}
	if !strings.Contains(err.Error(), "engine-bootstrap") {
		t.Errorf("error should mention engine-bootstrap, got: %v", err)
	}
}
