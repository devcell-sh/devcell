// nix_entrypoint_test.go: nix-volume-variant environment checks (mise path, locale, fontconfig).

package container_test

import (
	"strings"
	"testing"
)

// TestNixEntrypoint_MiseFound verifies the s6 mise service can find
// the mise binary regardless of which profile path it's at. With nix volume, mise is at
// /nix/var/nix/profiles/per-user/root/profile/bin/mise, not the hardcoded
// /opt/devcell/.local/state/nix/profiles/profile/bin/mise.
func TestNixEntrypoint_MiseFound(t *testing.T) {
	t.Parallel()
	if !hasNixVolume() {
		t.Skip("nix volume variant only")
	}
	c := startContainer(t, map[string]string{
		"APP_NAME":  "test",
		"HOST_USER": hostUser,
	})

	out, code := containerExec(t, c, []string{"sh", "-c", "command -v mise"})
	if code != 0 {
		t.Fatalf("mise not on PATH in container: %s", out)
	}
	t.Logf("mise found at: %s", strings.TrimSpace(out))

	// The s6 mise service should NOT fail with "No such file or directory"
	out, _ = containerExec(t, c, []string{"sh", "-c",
		"grep -c 'No such file or directory' /tmp/entrypoint.log 2>/dev/null || echo 0"})
	count := strings.TrimSpace(out)
	if count != "0" && count != "" {
		t.Errorf("entrypoint has 'No such file or directory' errors — mise path likely hardcoded wrong")
	}
}

// TestNixEntrypoint_LocaleWorks verifies LC_ALL=en_US.UTF-8 doesn't warn about
// missing locale with the nix volume.
func TestNixEntrypoint_LocaleWorks(t *testing.T) {
	t.Parallel()
	if !hasNixVolume() {
		t.Skip("nix volume variant only")
	}
	c := startContainer(t, map[string]string{
		"APP_NAME":  "test",
		"HOST_USER": hostUser,
	})

	out, code := containerExec(t, c, []string{"sh", "-c", "locale 2>&1"})
	if code != 0 {
		t.Fatalf("locale command failed: %s", out)
	}
	if strings.Contains(out, "Cannot set") || strings.Contains(out, "cannot change locale") {
		t.Errorf("locale not properly configured:\n%s", out)
	}
}

// TestNixEntrypoint_FontconfigResolvesFonts — CELL-76: fonts are installed in the
// profile but fontconfig has no main config (FONTCONFIG_FILE unset, FONTCONFIG_PATH
// dir has only conf.d/), so fc-list fails with "Cannot load default config file"
// and no app can resolve any font (PT Sans et al).
func TestNixEntrypoint_FontconfigResolvesFonts(t *testing.T) {
	t.Parallel()
	if !hasNixVolume() {
		t.Skip("nix volume variant only")
	}
	c := startContainer(t, map[string]string{
		"APP_NAME":  "test",
		"HOST_USER": hostUser,
	})

	out, code := containerExec(t, c, []string{"sh", "-c", "fc-list 2>&1"})
	if code != 0 {
		t.Fatalf("fc-list failed (exit %d):\n%s", code, out)
	}
	if strings.Contains(out, "Fontconfig error") {
		t.Errorf("fontconfig cannot load its config:\n%s", out)
	}
	if !strings.Contains(out, "PT Sans") {
		t.Errorf("fc-list does not resolve PT Sans — profile fonts not reachable via fontconfig:\n%.2000s", out)
	}
}

// TestNixRuntime_NodeIsMiseShim verifies node resolves to a mise shim path,
// not a nix profile binary. The build bakes shims at /opt/devcell/.local/share/mise/shims/.
func TestNixRuntime_NodeIsMiseShim(t *testing.T) {
	t.Parallel()
	if !hasNixVolume() {
		t.Skip("nix volume variant only")
	}
	c := startContainer(t, map[string]string{
		"APP_NAME":  "test",
		"HOST_USER": hostUser,
	})

	shimPath, code := containerExec(t, c, []string{"sh", "-c", "which node"})
	if code != 0 {
		t.Fatalf("node not found on PATH: %s", shimPath)
	}
	shimPath = strings.TrimSpace(shimPath)
	if !strings.Contains(shimPath, "mise/shims") {
		t.Errorf("node should be a mise shim, got: %s", shimPath)
	}
	t.Logf("node shim at: %s", shimPath)
}

// TestNixRuntime_NodeVersion verifies node --version matches the declared
// mise config version (24.13.1 from nixhome/modules/node.nix).
func TestNixRuntime_NodeVersion(t *testing.T) {
	t.Parallel()
	if !hasNixVolume() {
		t.Skip("nix volume variant only")
	}
	c := startContainer(t, map[string]string{
		"APP_NAME":  "test",
		"HOST_USER": hostUser,
	})

	out, code := containerExec(t, c, []string{"sh", "-c", "node --version"})
	if code != 0 {
		t.Fatalf("node --version failed (exit %d): %s", code, out)
	}
	version := strings.TrimSpace(out)
	if !strings.HasPrefix(version, "v24.") {
		t.Errorf("node version should be v24.x (from mise config), got: %s", version)
	}
	t.Logf("node version: %s", version)
}

// TestNixRuntime_AllDeclaredTools verifies all mise-declared tools are installed
// (no "(missing)" in mise ls output).
func TestNixRuntime_AllDeclaredTools(t *testing.T) {
	t.Parallel()
	if !hasNixVolume() {
		t.Skip("nix volume variant only")
	}
	c := startContainer(t, map[string]string{
		"APP_NAME":  "test",
		"HOST_USER": hostUser,
	})

	out, code := containerExec(t, c, []string{"sh", "-c", "mise ls 2>&1"})
	if code != 0 {
		t.Fatalf("mise ls failed (exit %d): %s", code, out)
	}
	if strings.Contains(out, "(missing)") {
		t.Errorf("some mise tools are missing:\n%s", out)
	} else {
		t.Logf("all mise tools installed:\n%s", out)
	}
}
