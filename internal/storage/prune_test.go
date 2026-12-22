package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanCacheEntries_FindsGoMod(t *testing.T) {
	cacheDir := t.TempDir()
	goMod := filepath.Join(cacheDir, "v1", "shared", "go", "mod")
	if err := os.MkdirAll(goMod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goMod, "pkg.zip"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries := ScanCacheEntries(cacheDir)
	found := false
	for _, e := range entries {
		if e.Kind == CacheGoMod {
			found = true
			if e.Size == 0 {
				t.Error("size should be > 0")
			}
			if e.Binary != "go" {
				t.Errorf("binary: want go, got %s", e.Binary)
			}
			if e.EnvVar != "GOMODCACHE" {
				t.Errorf("env var: want GOMODCACHE, got %s", e.EnvVar)
			}
		}
	}
	if !found {
		t.Error("expected to find go-mod cache entry")
	}
}

func TestScanCacheEntries_FindsStackScoped(t *testing.T) {
	cacheDir := t.TempDir()
	for _, stack := range []string{"go-abc", "node-def"} {
		dir := filepath.Join(cacheDir, "v1", "shared", "env", stack, "go-build")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cache.dat"), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	entries := ScanCacheEntries(cacheDir)
	goBuildCount := 0
	for _, e := range entries {
		if e.Kind == CacheGoBuild {
			goBuildCount++
		}
	}
	if goBuildCount != 2 {
		t.Errorf("expected 2 go-build entries for 2 stacks, got %d", goBuildCount)
	}
}

func TestScanCacheEntries_SingleStackNoSuffix(t *testing.T) {
	cacheDir := t.TempDir()
	dir := filepath.Join(cacheDir, "v1", "shared", "env", "go-abc", "npm")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pkg.tgz"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries := ScanCacheEntries(cacheDir)
	for _, e := range entries {
		if e.Kind == CacheNpm && e.Label != "npm cache" {
			t.Errorf("single stack label should be plain, got %q", e.Label)
		}
	}
}

func TestScanCacheEntries_MultiStackLabelIncludesStack(t *testing.T) {
	cacheDir := t.TempDir()
	for _, stack := range []string{"go-abc", "node-def"} {
		dir := filepath.Join(cacheDir, "v1", "shared", "env", stack, "uv")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pkg"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	entries := ScanCacheEntries(cacheDir)
	for _, e := range entries {
		if e.Kind == CacheUv {
			if e.Label == "uv cache" {
				t.Errorf("multi-stack label should include stack name, got %q", e.Label)
			}
		}
	}
}

func TestScanCacheEntries_SkipsEmpty(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cacheDir, "v1", "shared", "go", "mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cacheDir, "v1", "shared", "mise"), 0o755); err != nil {
		t.Fatal(err)
	}

	entries := ScanCacheEntries(cacheDir)
	if len(entries) != 0 {
		t.Errorf("expected 0 entries for empty dirs, got %d", len(entries))
	}
}

func TestScanCacheEntries_EmptyCacheDir(t *testing.T) {
	entries := ScanCacheEntries("/nonexistent-path-for-test")
	if len(entries) != 0 {
		t.Errorf("expected 0 entries for nonexistent dir, got %d", len(entries))
	}
}

func TestScanCacheEntries_FindsMise(t *testing.T) {
	cacheDir := t.TempDir()
	mise := filepath.Join(cacheDir, "v1", "shared", "mise")
	if err := os.MkdirAll(mise, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mise, "tool.tar.gz"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries := ScanCacheEntries(cacheDir)
	found := false
	for _, e := range entries {
		if e.Kind == CacheMise {
			found = true
			if e.Binary != "mise" {
				t.Errorf("binary: want mise, got %s", e.Binary)
			}
		}
	}
	if !found {
		t.Error("expected to find mise cache entry")
	}
}

func TestScanCacheEntries_FindsWinkit(t *testing.T) {
	cacheDir := t.TempDir()
	winkit := filepath.Join(cacheDir, "v1", "shared", "winkit")
	if err := os.MkdirAll(winkit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(winkit, "vm.img"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries := ScanCacheEntries(cacheDir)
	found := false
	for _, e := range entries {
		if e.Kind == CacheWinkit {
			found = true
			if e.Binary != "" {
				t.Errorf("winkit should have no binary, got %q", e.Binary)
			}
		}
	}
	if !found {
		t.Error("expected to find winkit cache entry")
	}
}

func TestPruneCache_FallsBackToRm(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "cache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	e := CacheEntry{
		Kind:     CacheGoMod,
		HostPath: dir,
		Binary:   "nonexistent-binary-that-wont-be-found-xyzzy",
		Args:     []string{"clean"},
		EnvVar:   "GOMODCACHE",
	}

	usedTool, err := PruneCache(e)
	if err != nil {
		t.Fatalf("PruneCache: %v", err)
	}
	if usedTool {
		t.Error("should not have used tool for nonexistent binary")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("cache dir should be removed by fallback")
	}
}

func TestPruneCache_NoToolEntry(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "winkit")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vm.img"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	e := CacheEntry{
		Kind:     CacheWinkit,
		HostPath: dir,
	}

	usedTool, err := PruneCache(e)
	if err != nil {
		t.Fatalf("PruneCache: %v", err)
	}
	if usedTool {
		t.Error("should not use tool for entry with no binary")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("dir should be removed")
	}
}

func TestCacheEntry_PruneCmd(t *testing.T) {
	e := CacheEntry{
		Binary:   "go",
		Args:     []string{"clean", "-modcache"},
		HostPath: "/cache/go/mod",
	}
	if got := e.PruneCmd(); got != "go clean -modcache" {
		t.Errorf("PruneCmd: want 'go clean -modcache', got %q", got)
	}

	noTool := CacheEntry{HostPath: "/cache/winkit"}
	if got := noTool.PruneCmd(); got != "rm -rf /cache/winkit" {
		t.Errorf("PruneCmd with no binary: want 'rm -rf /cache/winkit', got %q", got)
	}
}

func TestScanCacheEntries_AllToolTypes(t *testing.T) {
	cacheDir := t.TempDir()

	// Set up all cache types
	dirs := map[string]string{
		"v1/shared/go/mod":              "go-mod",
		"v1/shared/env/stack-a/go-build": "go-build",
		"v1/shared/env/stack-a/npm":      "npm",
		"v1/shared/env/stack-a/uv":       "uv",
		"v1/shared/mise":                 "mise",
		"v1/shared/winkit":               "winkit",
	}
	for rel, name := range dirs {
		dir := filepath.Join(cacheDir, rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".dat"), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	entries := ScanCacheEntries(cacheDir)
	kinds := make(map[CacheKind]bool)
	for _, e := range entries {
		kinds[e.Kind] = true
	}

	for _, want := range []CacheKind{CacheGoMod, CacheGoBuild, CacheNpm, CacheUv, CacheMise, CacheWinkit} {
		if !kinds[want] {
			t.Errorf("missing cache kind: %s", want)
		}
	}
}
