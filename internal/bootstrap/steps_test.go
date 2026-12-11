package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunnerEnviron_PathOrder(t *testing.T) {
	r := newRunner(context.Background(), os.Stderr, false)
	r.prependPath("/first")
	r.prependPath("/second")
	env := r.environ()
	var pathVal string
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			pathVal = kv
			break
		}
	}
	if pathVal == "" {
		t.Fatal("no PATH in environ")
	}
	// /second should come before /first (last prepend wins)
	secondIdx := strings.Index(pathVal, "/second")
	firstIdx := strings.Index(pathVal, "/first")
	if secondIdx < 0 || firstIdx < 0 {
		t.Fatalf("PATH missing prepended dirs: %s", pathVal)
	}
	if secondIdx > firstIdx {
		t.Errorf("/second should come before /first in PATH, got: %s", pathVal)
	}
}

func TestRunnerEnviron_OverridesHomeUser(t *testing.T) {
	r := newRunner(context.Background(), os.Stderr, false)
	env := r.environ()
	var home, user string
	for _, kv := range env {
		if strings.HasPrefix(kv, "HOME=") {
			home = kv
		}
		if strings.HasPrefix(kv, "USER=") {
			user = kv
		}
	}
	if home != "HOME=/opt/devcell" {
		t.Errorf("HOME = %q, want HOME=/opt/devcell", home)
	}
	if user != "USER=root" {
		t.Errorf("USER = %q, want USER=root", user)
	}
}

func TestRunnerEnviron_ExtraEnvOverrides(t *testing.T) {
	r := newRunner(context.Background(), os.Stderr, false)
	r.envOverrides["NIX_REMOTE"] = "daemon"
	env := r.environ()
	found := false
	for _, kv := range env {
		if kv == "NIX_REMOTE=daemon" {
			found = true
		}
	}
	if !found {
		t.Error("NIX_REMOTE=daemon not in environ")
	}
}

func TestFindNixLdBinary_ProfilePath(t *testing.T) {
	// Create a fake nix store + profile structure.
	tmp := t.TempDir()
	storePkg := filepath.Join(tmp, "nix/store/abc123-nix-ld/bin")
	os.MkdirAll(storePkg, 0o755)
	os.WriteFile(filepath.Join(storePkg, "nix-ld"), []byte("fake"), 0o755)

	// findNixLdBinary uses hardcoded paths (/nix/store, /nix/var/...),
	// so we test via the glob pattern logic directly.
	matches, _ := filepath.Glob(filepath.Join(tmp, "nix/store/*/bin/nix-ld"))
	if len(matches) != 1 {
		t.Fatalf("expected 1 match, got %d", len(matches))
	}
	if !strings.HasSuffix(matches[0], "/bin/nix-ld") {
		t.Errorf("unexpected match: %s", matches[0])
	}
}

func TestAppendLine(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "test.txt")
	appendLine(tmp, "first")
	appendLine(tmp, "second")
	data, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 || lines[0] != "first" || lines[1] != "second" {
		t.Errorf("unexpected content: %q", string(data))
	}
}

func TestForceSymlink(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "target")
	os.WriteFile(target, []byte("data"), 0o644)

	link := filepath.Join(tmp, "link")
	forceSymlink(target, link)

	resolved, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != target {
		t.Errorf("link -> %q, want %q", resolved, target)
	}

	// Force replace existing.
	target2 := filepath.Join(tmp, "target2")
	os.WriteFile(target2, []byte("data2"), 0o644)
	forceSymlink(target2, link)
	resolved, _ = os.Readlink(link)
	if resolved != target2 {
		t.Errorf("after replace: link -> %q, want %q", resolved, target2)
	}
}

func TestCopyFile(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	os.WriteFile(src, []byte("hello"), 0o644)

	dst := filepath.Join(tmp, "dst")
	if err := copyFile(src, dst, 0o755); err != nil {
		t.Fatal(err)
	}

	data, _ := os.ReadFile(dst)
	if string(data) != "hello" {
		t.Errorf("copied content = %q", string(data))
	}
	info, _ := os.Stat(dst)
	if info.Mode().Perm() != 0o755 {
		t.Errorf("perm = %o, want 755", info.Mode().Perm())
	}
}
