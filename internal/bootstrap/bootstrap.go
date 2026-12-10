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

	// Local nixhome: symlink and use path:./nixhome in the flake.
	// Remote nixhome: use the github: URL directly in the flake.
	localNixhome := isLocalPath(opts.NixhomeRef)
	if localNixhome {
		nixhomeDst := filepath.Join(flakeDir, "nixhome")
		fmt.Fprintf(w, "[bootstrap] linking nixhome from %s\n", opts.NixhomeRef)
		os.Remove(nixhomeDst)
		if err := os.Symlink(opts.NixhomeRef, nixhomeDst); err != nil {
			return fmt.Errorf("symlinking nixhome: %w", err)
		}
	}

	fmt.Fprintf(w, "[bootstrap] generating overlay flake (stack=%s modules=%v)...\n", stack, opts.Modules)
	flakeContent := scaffold.GenerateFlakeNixWithMcp(
		stack, opts.Modules, version.Version, localNixhome, opts.McpEnabled,
	)
	flakePath := filepath.Join(flakeDir, "flake.nix")
	if err := os.WriteFile(flakePath, []byte(flakeContent), 0o644); err != nil {
		return fmt.Errorf("writing flake.nix: %w", err)
	}

	// Build the full bootstrap script
	modules := strings.Join(opts.Modules, ",")
	script := FullBootstrapScript(flakeDir, stack, modules, "local", archSuffix)

	fmt.Fprintf(w, "[bootstrap] running bootstrap script...\n")
	if err := runScript(ctx, script, w, opts.Debug); err != nil {
		return fmt.Errorf("bootstrap script failed: %w", err)
	}

	// Activate s6 services if compiled database exists
	if S6Compiled() {
		fmt.Fprintf(w, "[bootstrap] activating s6 services...\n")
		if err := activateS6(ctx, w); err != nil {
			fmt.Fprintf(w, "[bootstrap] warning: s6 activation failed (non-fatal): %v\n", err)
		}
	}

	fmt.Fprintf(w, "[bootstrap] done\n")
	return nil
}

// runScript executes a shell script, streaming output to w.
func runScript(ctx context.Context, script string, w io.Writer, debug bool) error {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-e")
	if debug {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-ex")
	}
	cmd.Stdin = strings.NewReader(script)
	cmd.Stdout = w
	cmd.Stderr = w
	cmd.Env = append(os.Environ(),
		"HOME=/opt/devcell",
		"USER=root",
	)
	return cmd.Run()
}

// isLocalPath reports whether ref looks like a local filesystem path.
func isLocalPath(ref string) bool {
	return strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "../")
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
