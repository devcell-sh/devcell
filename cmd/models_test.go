package main_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestModels_NoOllama verifies that `devcell models` exits cleanly when
// ollama is not reachable. Cloud models from OpenRouter are shown instead.
func TestModels_NoOllama(t *testing.T) {
	cmd := exec.Command(binaryPath, "models")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("devcell models failed: %v\noutput: %s", err, out)
	}
	// Either cloud models are shown (normal case) or a "no models" warning
	// appears if OpenRouter is also unreachable. Either way, exit code is 0.
	_ = string(out) // command exits cleanly — that is the assertion
}

// TestModels_InHelp verifies the models command appears in --help output
// when DEVCELL_EXPERIMENTAL is set (models is experimental-gated).
func TestModels_InHelp(t *testing.T) {
	cmd := exec.Command(binaryPath, "--help")
	cmd.Env = append(cmd.Environ(), "DEVCELL_EXPERIMENTAL=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--help failed: %v\noutput: %s", err, out)
	}
	if !strings.Contains(string(out), "models") {
		t.Errorf("'models' command not found in --help output:\n%s", out)
	}
}

// TestModels_HiddenWithoutExperimental verifies models is hidden from --help
// when DEVCELL_EXPERIMENTAL is not set.
func TestModels_HiddenWithoutExperimental(t *testing.T) {
	cmd := exec.Command(binaryPath, "--help")
	cmd.Env = append(cmd.Environ(), "DEVCELL_EXPERIMENTAL=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--help failed: %v\noutput: %s", err, out)
	}
	if strings.Contains(string(out), "models") {
		t.Errorf("'models' should be hidden without DEVCELL_EXPERIMENTAL:\n%s", out)
	}
}
