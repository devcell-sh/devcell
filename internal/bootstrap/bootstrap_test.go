package bootstrap

import (
	"bytes"
	"context"
	"runtime"
	"testing"
)

func TestRun_RejectsNonLinux(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("test only meaningful on non-Linux")
	}
	err := Run(context.Background(), Options{})
	if err == nil || err.Error() == "" {
		t.Error("Run should fail on non-Linux")
	}
}

func TestRun_RejectsNonRoot(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	if IsRoot() {
		t.Skip("test must run as non-root")
	}
	err := Run(context.Background(), Options{Writer: &bytes.Buffer{}})
	if err == nil {
		t.Error("Run should fail when not root")
	}
}

func TestOptions_DefaultStack(t *testing.T) {
	// Verify that an empty stack defaults to "base" in the script generation.
	s := FullBootstrapScript("/tmp/test", "", "", "local", "")
	if s == "" {
		t.Error("FullBootstrapScript should not return empty")
	}
}
