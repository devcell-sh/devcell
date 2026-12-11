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

func TestDevcellToolsPkgs_HasCorePackages(t *testing.T) {
	required := []string{"nixpkgs#tini", "nixpkgs#gosu", "nixpkgs#zsh", "nixpkgs#jq", "nixpkgs#nix-ld"}
	pkgSet := make(map[string]bool)
	for _, p := range devcellToolsPkgs {
		pkgSet[p] = true
	}
	for _, pkg := range required {
		if !pkgSet[pkg] {
			t.Errorf("devcellToolsPkgs should contain %s", pkg)
		}
	}
}
