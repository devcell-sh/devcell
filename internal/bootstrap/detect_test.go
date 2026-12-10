package bootstrap

import (
	"runtime"
	"testing"
)

func TestNixArch(t *testing.T) {
	arch := NixArch()
	switch runtime.GOARCH {
	case "arm64":
		if arch != "aarch64" {
			t.Errorf("NixArch() = %q on arm64, want aarch64", arch)
		}
	case "amd64":
		if arch != "x86_64" {
			t.Errorf("NixArch() = %q on amd64, want x86_64", arch)
		}
	}
	if arch == "" {
		t.Error("NixArch() returned empty string")
	}
}

func TestNixArchSuffix(t *testing.T) {
	suffix := NixArchSuffix()
	switch runtime.GOARCH {
	case "arm64":
		if suffix != "-aarch64" {
			t.Errorf("NixArchSuffix() = %q on arm64, want -aarch64", suffix)
		}
	case "amd64":
		if suffix != "" {
			t.Errorf("NixArchSuffix() = %q on amd64, want empty", suffix)
		}
	}
}
