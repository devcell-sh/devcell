package bootstrap

import (
	"strings"
	"testing"
)

func TestNixConfContent_HasExperimentalFeatures(t *testing.T) {
	conf := NixConfContent()
	if !strings.Contains(conf, "experimental-features = nix-command flakes") {
		t.Error("nix.conf must enable nix-command and flakes")
	}
	if !strings.Contains(conf, "sandbox = false") {
		t.Error("nix.conf must disable sandbox for container use")
	}
}

func TestInstallNixScript_Idempotent(t *testing.T) {
	s := InstallNixScript()
	if !strings.Contains(s, "nix store ping") {
		t.Error("script should check nix health before installing")
	}
	if !strings.Contains(s, "install.determinate.systems") {
		t.Error("script should use the Determinate Systems installer")
	}
}

func TestCreateDevcellUserScript_CreatesUsers(t *testing.T) {
	s := CreateDevcellUserScript()
	if !strings.Contains(s, "devcell:x:1000:1000") {
		t.Error("script should create devcell user with uid 1000")
	}
	if !strings.Contains(s, "nixbld") {
		t.Error("script should create nix build users")
	}
}

func TestInstallDevcellToolsScript_HasCorePackages(t *testing.T) {
	s := InstallDevcellToolsScript()
	for _, pkg := range []string{"nixpkgs#tini", "nixpkgs#gosu", "nixpkgs#s6-rc", "nixpkgs#zsh", "nixpkgs#jq"} {
		// s6-rc is not in the tools list (it comes from home-manager), skip it
		if pkg == "nixpkgs#s6-rc" {
			continue
		}
		if !strings.Contains(s, pkg) {
			t.Errorf("script should install %s", pkg)
		}
	}
	if !strings.Contains(s, "devcell-tools/bin/tini") {
		t.Error("script should check for existing tools install")
	}
}

func TestHomeManagerSwitchScript_UsesFlakePath(t *testing.T) {
	s := HomeManagerSwitchScript("/opt/nixhome", "base", "-aarch64")
	if !strings.Contains(s, "/opt/nixhome#devcell-base-aarch64") {
		t.Error("script should reference the flake path with target")
	}
	if !strings.Contains(s, "home-manager switch") {
		t.Error("script should run home-manager switch")
	}
}

func TestFullBootstrapScript_OrdersStepsCorrectly(t *testing.T) {
	s := FullBootstrapScript("/opt/nixhome", "go", "electronics", "go", "-aarch64")
	steps := []string{
		"installing nix",
		"setting up users",
		"writing nix.conf",
		"starting nix-daemon",
		"home-manager",
		"system tools",
		"setting up nix-ld",
		"home-manager switch",
		"GC roots",
		"restoring ownership",
	}
	prevIdx := -1
	for _, step := range steps {
		idx := strings.Index(s, step)
		if idx < 0 {
			t.Errorf("script should contain step %q", step)
			continue
		}
		if idx < prevIdx {
			t.Errorf("step %q appears before a preceding step", step)
		}
		prevIdx = idx
	}
}

func TestInstallDevcellToolsScript_SetsUpNixLd(t *testing.T) {
	s := InstallDevcellToolsScript()
	if !strings.Contains(s, "ld-linux-aarch64.so.1") {
		t.Error("script should set up aarch64 ld shim")
	}
	if !strings.Contains(s, "ld-linux-x86-64.so.2") {
		t.Error("script should set up x86_64 ld shim")
	}
	// nix-ld must be set up BEFORE devcell-tools is added to PATH
	nixLdIdx := strings.Index(s, "nix-ld installed")
	pathIdx := strings.Index(s, "export PATH=\"/nix/var/nix/profiles/devcell-tools")
	if nixLdIdx < 0 || pathIdx < 0 || nixLdIdx > pathIdx {
		t.Error("nix-ld setup must come before devcell-tools PATH export")
	}
}
