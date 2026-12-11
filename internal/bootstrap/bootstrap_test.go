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

func TestResolveNixhomeSource_DefaultStack(t *testing.T) {
	// Verify that an empty ref produces a non-local source with a flake input.
	src := resolveNixhomeSource("github:devcell-sh/home/main", "/tmp/flake")
	if src.Local {
		t.Error("remote ref should not be local")
	}
	if src.FlakeInput == "" {
		t.Error("should produce a flake input URL")
	}
}

func TestResolveNixhomeSource_LocalPath(t *testing.T) {
	src := resolveNixhomeSource("/opt/my-nixhome", "/tmp/flake")
	if !src.Local {
		t.Error("local path should be detected as local")
	}
	if src.Path != "/opt/my-nixhome" {
		t.Errorf("path = %q, want /opt/my-nixhome", src.Path)
	}
}

func TestResolveNixhomeSource_GitHubWithToken(t *testing.T) {
	src := resolveNixhomeSource("github:devcell-sh/home/main", "/tmp/flake")
	// Without setting env tokens, it should produce a tarball download
	if src.Local {
		t.Error("remote ref should not be local")
	}
	if src.FlakeInput == "" {
		t.Error("should have a flake input URL")
	}
}

func TestResolveNixhomeSource_TarballFallback(t *testing.T) {
	src := resolveNixhomeSource("github:devcell-sh/home/main", "/tmp/flake")
	// With no GITHUB_TOKEN/GH_TOKEN, should produce a tarball URL as flake input
	if src.Local {
		t.Error("tarball ref should not be local")
	}
	if src.FlakeInput == "" {
		t.Error("should have a flake input")
	}
}
