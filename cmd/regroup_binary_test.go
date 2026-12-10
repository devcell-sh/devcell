package main_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestExperimentalVisibility_HiddenByDefault(t *testing.T) {
	cmd := exec.Command(binaryPath, "--help")
	cmd.Env = append(cmd.Environ(), "DEVCELL_EXPERIMENTAL=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--help failed: %v\n%s", err, out)
	}
	help := string(out)
	for _, name := range []string{"auth", "doctor", "serve"} {
		if strings.Contains(help, "  "+name+" ") {
			t.Errorf("%q should be hidden without DEVCELL_EXPERIMENTAL:\n%s", name, help)
		}
	}
}

func TestExperimentalVisibility_ShownWithEnv(t *testing.T) {
	cmd := exec.Command(binaryPath, "--help")
	cmd.Env = append(cmd.Environ(), "DEVCELL_EXPERIMENTAL=ui-cage")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--help failed: %v\n%s", err, out)
	}
	help := string(out)
	for _, name := range []string{"auth", "doctor", "models", "serve", "config", "modules", "cache"} {
		if !strings.Contains(help, name) {
			t.Errorf("%q should be visible with DEVCELL_EXPERIMENTAL:\n%s", name, help)
		}
	}
}

func TestExperimentalVisibility_ShownWithFlag(t *testing.T) {
	cmd := exec.Command(binaryPath, "--experimental", "--help")
	cmd.Env = append(cmd.Environ(), "DEVCELL_EXPERIMENTAL=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--experimental --help failed: %v\n%s", err, out)
	}
	help := string(out)
	for _, name := range []string{"auth", "doctor", "models", "serve", "config"} {
		if !strings.Contains(help, name) {
			t.Errorf("%q should be visible with --experimental flag:\n%s", name, help)
		}
	}
}
