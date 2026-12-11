package bootstrap

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// runner executes bootstrap steps, tracking accumulated environment state
// (PATH additions, NIX_REMOTE) across steps.
type runner struct {
	ctx      context.Context
	w        io.Writer
	debug    bool
	pathDirs []string
	envOverrides map[string]string
}

func newRunner(ctx context.Context, w io.Writer, debug bool) *runner {
	return &runner{
		ctx:          ctx,
		w:            w,
		debug:        debug,
		envOverrides: make(map[string]string),
	}
}

func (r *runner) log(msg string, args ...any) {
	fmt.Fprintf(r.w, "[bootstrap] "+msg+"\n", args...)
}

func (r *runner) prependPath(dir string) {
	r.pathDirs = append([]string{dir}, r.pathDirs...)
}

func (r *runner) environ() []string {
	skip := map[string]bool{"PATH": true, "HOME": true, "USER": true}
	for k := range r.envOverrides {
		skip[k] = true
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if skip[k] {
			continue
		}
		env = append(env, kv)
	}
	p := strings.Join(r.pathDirs, ":")
	if orig := os.Getenv("PATH"); orig != "" {
		if p != "" {
			p += ":"
		}
		p += orig
	}
	env = append(env, "PATH="+p, "HOME=/opt/devcell", "USER=root")
	for k, v := range r.envOverrides {
		env = append(env, k+"="+v)
	}
	return env
}

func (r *runner) run(name string, args ...string) error {
	cmd := exec.CommandContext(r.ctx, name, args...)
	cmd.Stdout = r.w
	cmd.Stderr = r.w
	cmd.Env = r.environ()
	if r.debug {
		r.log("exec: %s %s", name, strings.Join(args, " "))
	}
	return cmd.Run()
}

func (r *runner) output(name string, args ...string) (string, error) {
	cmd := exec.CommandContext(r.ctx, name, args...)
	cmd.Stderr = r.w
	cmd.Env = r.environ()
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func (r *runner) installNix() error {
	if NixInstalled() && NixStoreHealthy(r.ctx) {
		r.log("nix already installed and healthy, skipping")
		r.prependPath("/nix/var/nix/profiles/default/bin")
		return nil
	}
	r.log("installing nix...")

	args := []string{"-s", "--", "install", "linux", "--no-confirm"}
	if !isSystemdAvailable() {
		r.log("no systemd detected, using --init none")
		args = append(args, "--init", "none")
	}

	resp, err := http.Get("https://install.determinate.systems/nix")
	if err != nil {
		return fmt.Errorf("downloading nix installer: %w", err)
	}
	defer resp.Body.Close()

	cmd := exec.CommandContext(r.ctx, "sh", args...)
	cmd.Stdin = resp.Body
	cmd.Stdout = r.w
	cmd.Stderr = r.w
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("nix installer: %w", err)
	}

	r.prependPath("/nix/var/nix/profiles/default/bin")
	return nil
}

func (r *runner) createUsers() error {
	r.log("setting up users...")

	if !userExists("devcell") {
		appendLine("/etc/passwd", "devcell:x:1000:1000:devcell:/opt/devcell:/bin/sh")
		appendLine("/etc/group", "usergroup:x:1000:devcell")
		appendLine("/etc/shadow", "devcell:!:1::::::")
		appendLine("/etc/sudoers", "devcell ALL=(ALL) NOPASSWD:ALL")
	}

	if !groupExists("nixbld") {
		appendLine("/etc/group", "nixbld:x:30000:")
	}

	if !userExists("nixbld1") {
		for i := 1; i <= 8; i++ {
			appendLine("/etc/passwd", fmt.Sprintf("nixbld%d:x:%d:30000:Nix build user %d:/var/empty:/bin/false", i, 30000+i, i))
		}
	}

	for _, dir := range []string{"/opt/devcell/.config/nix", "/opt/devcell/.local/state/nix/profiles", "/var/empty"} {
		os.MkdirAll(dir, 0o755)
	}
	exec.Command("chown", "-R", "1000:1000", "/opt/devcell").Run()
	return nil
}

func (r *runner) writeNixConf() error {
	r.log("writing nix.conf...")
	conf := NixConfContent()
	for _, dir := range []string{"/etc/nix", "/opt/devcell/.config/nix"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("creating %s: %w", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "nix.conf"), []byte(conf), 0o644); err != nil {
			return fmt.Errorf("writing %s/nix.conf: %w", dir, err)
		}
	}
	return nil
}

func (r *runner) startNixDaemon() error {
	r.log("starting nix-daemon...")
	os.Remove("/nix/var/nix/daemon-socket/socket")

	cmd := exec.CommandContext(r.ctx, "nix-daemon")
	cmd.Env = r.environ()
	cmd.Stdout = r.w
	cmd.Stderr = r.w
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting nix-daemon: %w", err)
	}

	r.envOverrides["NIX_REMOTE"] = "daemon"

	for i := 0; i < 10; i++ {
		if r.run("nix", "store", "ping") == nil {
			r.log("nix-daemon ready")
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("nix-daemon did not start within 10s")
}

func (r *runner) installHomeManager() error {
	if _, err := r.output("home-manager", "--version"); err == nil {
		r.log("home-manager already available")
		return nil
	}

	r.log("installing home-manager...")

	// Try cached store path first.
	matches, _ := filepath.Glob("/nix/store/*home-manager-0-*")
	for _, m := range matches {
		bin := filepath.Join(m, "bin", "home-manager")
		if _, err := os.Stat(bin); err == nil {
			r.log("using cached home-manager: %s", m)
			r.prependPath(filepath.Join(m, "bin"))
			return nil
		}
	}

	hmPath, err := r.output("nix", "build", "nixpkgs#home-manager", "--no-link", "--print-out-paths")
	if err != nil {
		return fmt.Errorf("building home-manager: %w", err)
	}
	r.prependPath(hmPath + "/bin")
	return nil
}

func (r *runner) installDevcellTools() error {
	jqBin := "/nix/var/nix/profiles/devcell-tools/bin/jq"
	if info, err := os.Stat(jqBin); err == nil && !info.IsDir() {
		check := exec.CommandContext(r.ctx, jqBin, "--version")
		check.Env = r.environ()
		if check.Run() != nil {
			r.log("stale devcell-tools profile, reinstalling...")
			os.Remove("/nix/var/nix/profiles/devcell-tools")
			matches, _ := filepath.Glob("/nix/var/nix/profiles/devcell-tools-*-link")
			for _, m := range matches {
				os.Remove(m)
			}
		} else {
			r.log("system tools already installed, skipping")
			r.prependPath("/nix/var/nix/profiles/devcell-tools/bin")
			return nil
		}
	}

	r.log("installing system tools...")
	args := []string{"profile", "install", "--profile", "/nix/var/nix/profiles/devcell-tools"}
	args = append(args, devcellToolsPkgs...)
	if err := r.run("nix", args...); err != nil {
		return fmt.Errorf("installing devcell-tools: %w", err)
	}

	r.prependPath("/nix/var/nix/profiles/devcell-tools/bin")
	return nil
}

func (r *runner) setupNixLd() error {
	r.log("setting up nix-ld...")
	bin := findNixLdBinary()
	if bin == "" {
		r.log("warning: nix-ld binary not found")
		return nil
	}

	os.MkdirAll("/lib", 0o755)
	os.MkdirAll("/lib64", 0o755)
	forceSymlink(bin, "/lib/ld-linux-aarch64.so.1")
	forceSymlink(bin, "/lib64/ld-linux-x86-64.so.2")

	os.MkdirAll("/opt/devcell/.local/bin", 0o755)
	copyFile(bin, "/opt/devcell/.local/bin/nix-ld", 0o755)

	r.log("nix-ld installed: %s", bin)
	return nil
}

func (r *runner) homeManagerSwitch(flakePath, hmTarget, archSuffix string) error {
	r.log("running home-manager switch...")

	// Sudo shim for home-manager activate.
	os.MkdirAll("/usr/local/bin", 0o755)
	os.WriteFile("/usr/local/bin/sudo", []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755)
	os.Symlink("/usr/local/bin/sudo", "/usr/bin/sudo")

	r.prependPath("/usr/local/bin")
	r.prependPath("/opt/devcell/.local/state/nix/profiles/profile/bin")

	target := fmt.Sprintf("%s#devcell-%s%s", flakePath, hmTarget, archSuffix)
	if err := r.run("home-manager", "switch", "--flake", target); err != nil {
		return fmt.Errorf("home-manager switch: %w", err)
	}

	hmProfile, err := filepath.EvalSymlinks("/opt/devcell/.local/state/nix/profiles/profile")
	if err != nil || !isDir(hmProfile) {
		hmProfile, err = filepath.EvalSymlinks("/nix/var/nix/profiles/per-user/root/profile")
	}
	if err != nil || !isDir(hmProfile) {
		return fmt.Errorf("could not resolve home-manager profile")
	}

	profileLink := "/opt/devcell/.local/state/nix/profiles/profile"
	os.Remove(profileLink)
	if err := os.Symlink(hmProfile, profileLink); err != nil {
		return fmt.Errorf("pinning profile symlink: %w", err)
	}

	r.log("home-manager switch complete: %s", hmProfile)
	return nil
}

func (r *runner) pinGCRoots(stack, modules string) error {
	r.log("pinning GC roots...")

	hmProfile, _ := filepath.EvalSymlinks("/opt/devcell/.local/state/nix/profiles/profile")
	hmGeneration, _ := filepath.EvalSymlinks("/opt/devcell/.local/state/nix/profiles/home-manager")
	if hmProfile == "" {
		return nil
	}

	hash := filepath.Base(hmProfile)
	if idx := strings.IndexByte(hash, '-'); idx > 0 {
		hash = hash[:idx]
	}

	gcDir := "/nix/var/nix/gcroots/devcell"
	os.MkdirAll(gcDir, 0o755)

	forceSymlink(hmProfile, filepath.Join(gcDir, hash+"-profile"))
	if hmGeneration != "" {
		forceSymlink(hmGeneration, filepath.Join(gcDir, hash+"-generation"))
	}

	meta := fmt.Sprintf("stack=%s\nmodules=%s\nprofile=%s\nbuilt=%s\n",
		stack, modules, hmProfile, time.Now().UTC().Format(time.RFC3339))
	os.WriteFile(filepath.Join(gcDir, hash+"-meta"), []byte(meta), 0o644)
	return nil
}

func (r *runner) restoreOwnership() error {
	r.log("restoring ownership...")
	os.MkdirAll("/etc/devcell", 0o755)
	exec.Command("chown", "-R", "1000:1000", "/opt/devcell", "/etc/devcell").Run()
	return nil
}

// --- helpers ---

func isSystemdAvailable() bool {
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		return true
	}
	return exec.Command("pidof", "systemd").Run() == nil
}

func userExists(name string) bool {
	data, _ := os.ReadFile("/etc/passwd")
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, name+":") {
			return true
		}
	}
	return false
}

func groupExists(name string) bool {
	data, _ := os.ReadFile("/etc/group")
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, name+":") {
			return true
		}
	}
	return false
}

func appendLine(path, line string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(line + "\n")
}

// findNixLdBinary locates the nix-ld binary in the nix store.
func findNixLdBinary() string {
	profileBin := "/nix/var/nix/profiles/devcell-tools/bin/nix-ld"
	if target, err := filepath.EvalSymlinks(profileBin); err == nil {
		if _, err := os.Stat(target); err == nil {
			return target
		}
	}
	matches, _ := filepath.Glob("/nix/store/*/bin/nix-ld")
	for _, m := range matches {
		if !strings.Contains(m, "profile") {
			return m
		}
	}
	return ""
}

func forceSymlink(target, link string) {
	os.Remove(link)
	os.Symlink(target, link)
}

func copyFile(src, dst string, perm os.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, perm)
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// walkMaxDepth walks root up to maxDepth levels. It returns early with
// fs.SkipAll from the callback to stop the walk.
func walkMaxDepth(root string, maxDepth int, fn func(path string, d fs.DirEntry) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		depth := strings.Count(rel, string(filepath.Separator))
		if depth > maxDepth && d.IsDir() {
			return fs.SkipDir
		}
		return fn(path, d)
	})
}
