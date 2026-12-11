// Package bootstrap installs the full devcell nix environment into an
// existing Linux container at runtime: nix, home-manager, system tools,
// and s6 services.
package bootstrap

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/devcell-sh/devcell/internal/nixhome"
	"github.com/devcell-sh/devcell/internal/scaffold"
	"github.com/devcell-sh/devcell/internal/version"
)

// Options configures a bootstrap run.
type Options struct {
	Stack      string
	Modules    []string
	McpEnabled []string
	NixhomeRef string // resolved flake ref or local path for nixhome
	Debug      bool
	Writer     io.Writer // progress output (defaults to os.Stderr)
}

// Run executes the full bootstrap sequence. It is idempotent: re-running
// skips completed steps. Must be called as root on Linux.
func Run(ctx context.Context, opts Options) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("bootstrap is only supported on Linux (got %s)", runtime.GOOS)
	}
	if !IsRoot() {
		return fmt.Errorf("bootstrap must be run as root")
	}

	w := opts.Writer
	if w == nil {
		w = os.Stderr
	}

	stack := opts.Stack
	if stack == "" {
		stack = "base"
	}

	archSuffix := NixArchSuffix()

	// Generate the overlay flake.nix
	flakeDir := "/opt/devcell/.config/devcell/nixhome"
	if err := os.MkdirAll(flakeDir, 0o755); err != nil {
		return fmt.Errorf("creating flake dir: %w", err)
	}

	// Resolve nixhome source: local path, github: (with token), or
	// git+https:// fallback (no token, avoids GitHub API rate limits).
	src := resolveNixhomeSource(opts.NixhomeRef, flakeDir)
	if src.Local {
		nixhomeDst := filepath.Join(flakeDir, "nixhome")
		fmt.Fprintf(w, "[bootstrap] linking nixhome from %s\n", src.Path)
		os.Remove(nixhomeDst)
		if err := os.Symlink(src.Path, nixhomeDst); err != nil {
			return fmt.Errorf("symlinking nixhome: %w", err)
		}
	} else {
		fmt.Fprintf(w, "[bootstrap] nixhome source: %s\n", src.FlakeInput)
	}

	fmt.Fprintf(w, "[bootstrap] generating overlay flake (stack=%s modules=%v)...\n", stack, opts.Modules)
	flakeContent := scaffold.GenerateFlakeNixWithMcp(
		stack, opts.Modules, version.Version, src.Local, opts.McpEnabled,
	)
	// When using a non-default flake input (e.g. git+https:// fallback),
	// replace the upstream github: URL in the generated flake.
	if !src.Local && src.FlakeInput != "" {
		defaultInput := nixhome.UpstreamFlakeRef(version.Version)
		if src.FlakeInput != defaultInput {
			flakeContent = strings.Replace(flakeContent, defaultInput, src.FlakeInput, 1)
		}
	}
	flakePath := filepath.Join(flakeDir, "flake.nix")
	if err := os.WriteFile(flakePath, []byte(flakeContent), 0o644); err != nil {
		return fmt.Errorf("writing flake.nix: %w", err)
	}

	// Execute bootstrap steps in Go.
	r := newRunner(ctx, w, opts.Debug)
	modules := strings.Join(opts.Modules, ",")

	steps := []struct {
		name string
		fn   func() error
	}{
		{"install nix", r.installNix},
		{"create users", r.createUsers},
		{"write nix.conf", r.writeNixConf},
		{"start nix-daemon", r.startNixDaemon},
		{"install home-manager", r.installHomeManager},
		{"install system tools", r.installDevcellTools},
		{"setup nix-ld", r.setupNixLd},
		{"home-manager switch", func() error {
			return r.homeManagerSwitch(flakeDir, "local", archSuffix)
		}},
		{"pin GC roots", func() error { return r.pinGCRoots(stack, modules) }},
		{"restore ownership", r.restoreOwnership},
	}

	for _, s := range steps {
		if err := s.fn(); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}

	// Activate s6 services if compiled database exists.
	if S6Compiled() {
		fmt.Fprintf(w, "[bootstrap] activating s6 services...\n")
		if err := activateS6(ctx, w); err != nil {
			fmt.Fprintf(w, "[bootstrap] warning: s6 activation failed (non-fatal): %v\n", err)
		}
	}

	fmt.Fprintf(w, "[bootstrap] done\n")
	return nil
}

// isLocalPath reports whether ref looks like a local filesystem path.
func isLocalPath(ref string) bool {
	return strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "../")
}

// nixhomeSource describes how to reference nixhome in the generated flake.
type nixhomeSource struct {
	Local      bool   // true: symlink/path, flake uses path:./nixhome
	Path       string // local path (when Local is true)
	FlakeInput string // nix flake input URL (when Local is false)
}

// resolveNixhomeSource decides how to fetch nixhome based on the ref format
// and available credentials. For github: refs without a GitHub token, it
// falls back to git+https:// or the tarball URL to avoid API rate limits.
func resolveNixhomeSource(ref, flakeDir string) nixhomeSource {
	if isLocalPath(ref) {
		return nixhomeSource{Local: true, Path: ref}
	}

	fr, err := nixhome.ParseFlakeRef(ref)
	if err != nil {
		return nixhomeSource{FlakeInput: ref}
	}

	if hasGitHubToken() {
		return nixhomeSource{FlakeInput: fr.NixGitHub()}
	}

	return nixhomeSource{FlakeInput: fr.GitHTTPS()}
}

func hasGitHubToken() bool {
	return os.Getenv("GITHUB_TOKEN") != "" || os.Getenv("GH_TOKEN") != ""
}

// activateS6 runs s6-svscan and s6-rc to bring up services.
func activateS6(ctx context.Context, w io.Writer) error {
	script := `
mkdir -p /run/service /run/s6-rc /var/log/s6

if ! command -v s6-svscan >/dev/null 2>&1; then
  echo "[bootstrap] s6-svscan not found, skipping s6 activation"
  exit 0
fi

s6-svscan /run/service 2>&1 &
sleep 1

if command -v s6-rc-init >/dev/null 2>&1; then
  s6-rc-init -t 5000 -c /etc/s6-rc/compiled -l /run/s6-rc /run/service 2>&1 || exit 1
  s6-rc -l /run/s6-rc -t 300000 -u change user 2>&1 || true
fi
`
	cmd := exec.CommandContext(ctx, "/bin/sh", "-e")
	cmd.Stdin = strings.NewReader(script)
	cmd.Stdout = w
	cmd.Stderr = w
	return cmd.Run()
}
