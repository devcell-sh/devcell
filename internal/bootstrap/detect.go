package bootstrap

import (
	"context"
	"os"
	"os/exec"
	"runtime"
)

// NixArch returns the nix-style architecture string for the current platform.
func NixArch() string {
	switch runtime.GOARCH {
	case "arm64":
		return "aarch64"
	case "amd64":
		return "x86_64"
	default:
		return runtime.GOARCH
	}
}

// NixArchSuffix returns the home-manager target suffix ("-aarch64" or "").
func NixArchSuffix() string {
	if NixArch() == "aarch64" {
		return "-aarch64"
	}
	return ""
}

// IsRoot reports whether the process is running as root.
func IsRoot() bool {
	return os.Getuid() == 0
}

// NixInstalled reports whether the nix binary is reachable.
func NixInstalled() bool {
	for _, p := range []string{
		"nix",
		"/nix/var/nix/profiles/default/bin/nix",
	} {
		if _, err := exec.LookPath(p); err == nil {
			return true
		}
	}
	return false
}

// NixStoreHealthy reports whether `nix store ping` succeeds.
func NixStoreHealthy(ctx context.Context) bool {
	cmd := exec.CommandContext(ctx, "nix", "store", "ping")
	return cmd.Run() == nil
}

// DevcellUserExists reports whether the devcell user (uid 1000) exists.
func DevcellUserExists() bool {
	_, err := exec.Command("id", "devcell").Output()
	return err == nil
}

// DevcellToolsInstalled reports whether the devcell-tools nix profile is present.
func DevcellToolsInstalled() bool {
	_, err := os.Stat("/nix/var/nix/profiles/devcell-tools/bin/tini")
	return err == nil
}

// S6Compiled reports whether the s6-rc compiled database exists.
func S6Compiled() bool {
	fi, err := os.Stat("/etc/s6-rc/compiled")
	return err == nil && fi.IsDir()
}
