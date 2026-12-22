package storage

import (
	"os"
	"os/exec"
	"path/filepath"
)

// CacheKind identifies a tool cache type.
type CacheKind string

const (
	CacheGoMod   CacheKind = "go-mod"
	CacheGoBuild CacheKind = "go-build"
	CacheNpm     CacheKind = "npm"
	CacheUv      CacheKind = "uv"
	CacheMise    CacheKind = "mise"
	CacheWinkit  CacheKind = "winkit"
)

// CacheEntry describes one prunable cache directory.
type CacheEntry struct {
	Kind     CacheKind
	Label    string
	HostPath string
	Size     int64
	EnvVar   string
	Binary   string
	Args     []string
}

// PruneCmd returns a human-readable prune command for display.
func (e CacheEntry) PruneCmd() string {
	if e.Binary == "" {
		return "rm -rf " + e.HostPath
	}
	cmd := e.Binary
	for _, a := range e.Args {
		cmd += " " + a
	}
	return cmd
}

// ScanCacheEntries scans the unified cache directory for individual tool
// cache dirs and returns an entry per non-empty cache found.
func ScanCacheEntries(cacheDir string) []CacheEntry {
	var entries []CacheEntry

	goMod := filepath.Join(cacheDir, "v1", "shared", "go", "mod")
	if sz := dirSizeIfExists(goMod); sz > 0 {
		entries = append(entries, CacheEntry{
			Kind: CacheGoMod, Label: "Go modules",
			HostPath: goMod, Size: sz,
			EnvVar: "GOMODCACHE", Binary: "go", Args: []string{"clean", "-modcache"},
		})
	}

	envDir := filepath.Join(cacheDir, "v1", "shared", "env")
	stacks := listDirs(envDir)
	multiStack := len(stacks) > 1

	type stackSpec struct {
		kind   CacheKind
		label  string
		dir    string
		envVar string
		binary string
		args   []string
	}
	specs := []stackSpec{
		{CacheGoBuild, "Go build cache", "go-build", "GOCACHE", "go", []string{"clean", "-cache"}},
		{CacheNpm, "npm cache", "npm", "npm_config_cache", "npm", []string{"cache", "clean", "--force"}},
		{CacheUv, "uv cache", "uv", "UV_CACHE_DIR", "uv", []string{"cache", "clean"}},
	}

	for _, stack := range stacks {
		stackDir := filepath.Join(envDir, stack)
		for _, sp := range specs {
			p := filepath.Join(stackDir, sp.dir)
			if sz := dirSizeIfExists(p); sz > 0 {
				label := sp.label
				if multiStack {
					label += " (" + stack + ")"
				}
				entries = append(entries, CacheEntry{
					Kind: sp.kind, Label: label,
					HostPath: p, Size: sz,
					EnvVar: sp.envVar, Binary: sp.binary, Args: sp.args,
				})
			}
		}
	}

	mise := filepath.Join(cacheDir, "v1", "shared", "mise")
	if sz := dirSizeIfExists(mise); sz > 0 {
		entries = append(entries, CacheEntry{
			Kind: CacheMise, Label: "mise tools",
			HostPath: mise, Size: sz,
			EnvVar: "MISE_DATA_DIR", Binary: "mise", Args: []string{"cache", "clear"},
		})
	}

	winkit := filepath.Join(cacheDir, "v1", "shared", "winkit")
	if sz := dirSizeIfExists(winkit); sz > 0 {
		entries = append(entries, CacheEntry{
			Kind: CacheWinkit, Label: "winkit VM images",
			HostPath: winkit, Size: sz,
		})
	}

	return entries
}

// PruneCache removes a cache using the tool's native command if available,
// falling back to ForceRemoveAll. Returns whether the tool binary was used.
func PruneCache(e CacheEntry) (usedTool bool, err error) {
	if e.Binary != "" {
		bin, lookErr := exec.LookPath(e.Binary)
		if lookErr == nil {
			cmd := exec.Command(bin, e.Args...)
			cmd.Env = append(os.Environ(), e.EnvVar+"="+e.HostPath)
			if err := cmd.Run(); err == nil {
				return true, nil
			}
		}
	}
	return false, ForceRemoveAll(e.HostPath)
}

// dirSizeIfExists returns the total bytes under path, or 0 if the dir
// is empty or does not exist.
func dirSizeIfExists(path string) int64 {
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) == 0 {
		return 0
	}
	var total int64
	filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total
}

// listDirs returns the names of immediate subdirectories.
func listDirs(path string) []string {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	return dirs
}
