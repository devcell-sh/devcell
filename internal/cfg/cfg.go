// Package cfg defines the TOML configuration schema for devcell projects and workspaces.
package cfg

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	wg "github.com/hydrz/wireguard"
)

// DefaultRegistry is the default container registry for devcell images.
// Must match docker.DefaultRegistry.
const DefaultRegistry = "ghcr.io/devcell-sh/devcell"

// DefaultNixImage is the pinned nixos/nix image for nix builds.
// Pinned because nixos/nix symlinks /etc files into /nix/store; upgrading
// changes the store hash and breaks when a shared volume is mounted over /nix.
const DefaultNixImage = "docker.io/nixos/nix:2.34.9"

// DefaultTartOCIImage is the default macOS base image for tart VMs.
const DefaultTartOCIImage = "ghcr.io/cirruslabs/macos-tahoe-base:latest"

// CellSection holds [cell] config.
type CellSection struct {
	ImageTag         string            `toml:"image_tag"`
	Registry         string            `toml:"registry"`                // container registry; default: DefaultRegistry; env: DEVCELL_REGISTRY
	GUI              *bool             `toml:"gui"`                     // default: true (nil = not set → true)
	Timezone         string            `toml:"timezone"`                // IANA tz (e.g. "Europe/Prague"); default: host $TZ
	Locale           string            `toml:"locale"`                  // POSIX locale (e.g. "en_US.UTF-8"); default: "en_US.UTF-8"
	Stack            string            `toml:"stack"`                   // nix stack name (e.g. "go", "python"); default: "base" (see ResolvedStack)
	Modules          []string          `toml:"modules"`                 // extra nix modules to compose on top of stack
	NixhomePath      string            `toml:"nixhome"`                 // deprecated: use [nix] nixhome instead
	OS               string            `toml:"os"`                      // guest OS: "linux" (default), "macos", "windows" or "winpe"; derives engine when [cell].engine is unset
	Engine           string            `toml:"engine"`                  // execution engine: "docker" (default), "tart" or "winkit"
	VagrantProvider  string            `toml:"vagrant_provider"`        // retired vagrant engine; parsed only so the deprecation warning fires
	VagrantBox       string            `toml:"vagrant_box"`             // retired vagrant engine; parsed only so the deprecation warning fires
	KVM              *bool             `toml:"kvm"`                     // pass the daemon host's /dev/kvm into the container so QEMU gets hardware accel instead of TCG; default: false; env: DEVCELL_KVM
	PerCellImage     *bool             `toml:"per_cell_image"`          // tag user image per cell instead of per stack; default: false
	Hostname         string            `toml:"hostname"`                // override container hostname; default: computed "devcell-<cellname>"; env: DEVCELL_HOSTNAME
	MacAddress       string            `toml:"mac_address"`             // MAC for the container's NIC (XX:XX:XX:XX:XX:XX); pinned across restarts for infra-side identity persistence. Honored on user-defined bridge networks (devcell uses --network devcell-network). Empty → docker auto-assigns a random MAC per launch.
	StaleWarning     *bool             `toml:"stale_warning"`           // CELL-391 "cell is behind — parallel reality" nudge at start; default: true; env: DEVCELL_STALE_WARN
	Background       *bool             `toml:"background"`              // keep VM/container running after shell exit; default: false; env: DEVCELL_BACKGROUND
	Experimental     StringList        `toml:"experimental"`            // opt-in experimental features, e.g. ["ui-cage", "ui-boot-popup"]; flag: --experimental=a,b; env: DEVCELL_EXPERIMENTAL=a,b; names and the gate live in internal/experiments
	TartSSHPort      int               `toml:"tart_ssh_port"`           // SSH port for tart engine; default: 22; env: DEVCELL_TART_SSH_PORT
	TartSSHHost      string            `toml:"tart_ssh_host"`           // SSH host for tart engine; default: "localhost"; env: DEVCELL_TART_SSH_HOST
	TartSSHUser      string            `toml:"tart_ssh_user"`           // SSH user for tart engine; default: "admin"; env: DEVCELL_TART_SSH_USER
	TartSSHKey       string            `toml:"tart_ssh_key"`            // path to SSH private key for tart; env: DEVCELL_TART_SSH_KEY
	TartOCIImage     string            `toml:"tart_oci_image"`          // OCI base image for tart VMs; default: DefaultTartOCIImage; env: DEVCELL_TART_OCI_IMAGE
	WinkitSSHPort    int               `toml:"winkit_ssh_port"`         // SSH port for winkit engine; default: allocated per cell ID; env: DEVCELL_WINKIT_SSH_PORT
	WinkitWindowsISO string            `toml:"winkit_windows_iso"`      // path to Windows ARM64 ISO for winkit engine; env: DEVCELL_WINKIT_WINDOWS_ISO
	WinkitCPUs       int               `toml:"winkit_cpus"`             // winkit VM vCPUs; default: 4; env: DEVCELL_WINKIT_CPUS
	WinkitMemoryGB   int               `toml:"winkit_memory_gb"`        // winkit VM RAM in GB; default: 4; env: DEVCELL_WINKIT_MEMORY_GB
	QemuSSHPort      int               `toml:"qemu_ssh_port" hm:"-"`    // deprecated spelling of winkit_ssh_port; merged into it by LoadFile
	QemuSSHHost      string            `toml:"qemu_ssh_host"`           // deprecated, no effect; parsed only so the deprecation warning fires
	QemuWindowsISO   string            `toml:"qemu_windows_iso" hm:"-"` // deprecated spelling of winkit_windows_iso; merged into it by LoadFile
	QemuCPUs         int               `toml:"qemu_cpus" hm:"-"`        // deprecated spelling of winkit_cpus; merged into it by LoadFile
	QemuMemoryGB     int               `toml:"qemu_memory_gb" hm:"-"`   // deprecated spelling of winkit_memory_gb; merged into it by LoadFile
	QemuDiskSizeGB   int               `toml:"qemu_disk_size_gb"`       // no effect; parsed only so the deprecation warning fires
	QemuDisplay      string            `toml:"qemu_display"`            // deprecated, no effect; parsed only so the deprecation warning fires
	LibvirtURI       string            `toml:"libvirt_uri"`             // retired libvirt engine; parsed only so the deprecation warning fires
	LibvirtPathMap   map[string]string `toml:"libvirt_path_map"`        // container prefix -> host prefix rewrites for domain XML paths (CELL-375); empty = CLI runs on the host
	QemuProjectSync  string            `toml:"qemu_project_sync"`       // retired with the libvirt engine; parsed only so the deprecation warning fires
	DefaultCommand   string            `toml:"default_command"`         // subcommand to run when `cell` is invoked with no args; env: DEVCELL_DEFAULT_COMMAND
	DockerSocket     *bool             `toml:"docker_socket"`           // mount /var/run/docker.sock into the container; default: true; env: DEVCELL_DOCKER_SOCKET
	ShortProjectDir  *bool             `toml:"short_project_dir"`       // use /<cellName> as the container workdir instead of the host path; default: false; env: DEVCELL_SHORT_PROJECT_DIR
	Flake            *bool             `toml:"flake"`                   // enable project-level flake.nix install; default: false (opt-in); env: DEVCELL_FLAKE
	Packages         []string          `toml:"packages"`                // nix packages from the stable channel, baked into the image at build time
	Volumes          []string          `toml:"volumes"`                 // shorthand volume list: "/path", "/host:/container", "/host:/container:ro"
	Ports            []string          `toml:"ports"`                   // shorthand port forwards: "3000", "8080:3000" (merged into [ports] forward)
	Mcps             []string          `toml:"mcps"`                    // shorthand MCP servers to enable: ["playwright", "aws-api"] (merged into [mcp] enabled)
	BootTimeout      string            `toml:"boot_timeout"`            // max time to wait for container boot (Go duration, e.g. "3m"); default: "3m"; env: DEVCELL_BOOT_TIMEOUT
}

// StaleWarningEnabled reports whether the CELL-391 stale-cell nudge should
// fire at cell start. Default (unset) is enabled — it's a read-only nudge
// with a proceed-by-default prompt, so opting out is the explicit act.
func (c CellSection) StaleWarningEnabled() bool {
	return c.StaleWarning == nil || *c.StaleWarning
}

var knownDefaultCommands = []string{
	"claude", "codex", "opencode", "gemini", "shell",
	"build", "init", "vnc", "rdp", "models", "modules",
	"serve", "auth", "telemetry",
}

// ResolvedDefaultCommand returns the effective default command: env > toml > "".
func (c CellSection) ResolvedDefaultCommand() string {
	if v := os.Getenv("DEVCELL_DEFAULT_COMMAND"); v != "" {
		return v
	}
	return c.DefaultCommand
}

// ValidateDefaultCommand checks that default_command is a known subcommand name.
// Empty is valid (no default, shows help).
func ValidateDefaultCommand(cmd string) error {
	if cmd == "" {
		return nil
	}
	for _, c := range knownDefaultCommands {
		if c == cmd {
			return nil
		}
	}
	sorted := make([]string, len(knownDefaultCommands))
	copy(sorted, knownDefaultCommands)
	sort.Strings(sorted)
	return fmt.Errorf("unknown default_command %q; available commands: %s", cmd, strings.Join(sorted, ", "))
}

// ResolvedBackground returns the effective background setting: default OFF, enabled by env/toml.
func (c CellSection) ResolvedBackground() bool {
	if v := os.Getenv("DEVCELL_BACKGROUND"); v == "1" {
		return true
	} else if v == "0" {
		return false
	}
	if c.Background != nil {
		return *c.Background
	}
	return false
}

// StringList is a []string that TOML may spell as a list or as one
// comma-separated string: experimental = ["a", "b"] or experimental = "a,b".
type StringList []string

// UnmarshalTOML implements toml.Unmarshaler.
func (l *StringList) UnmarshalTOML(v any) error {
	switch x := v.(type) {
	case string:
		*l = nil
		for _, part := range strings.Split(x, ",") {
			if part = strings.TrimSpace(part); part != "" {
				*l = append(*l, part)
			}
		}
		return nil
	case []any:
		out := make(StringList, 0, len(x))
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return fmt.Errorf("list item %v is not a string", item)
			}
			out = append(out, s)
		}
		*l = out
		return nil
	}
	return fmt.Errorf("want a list of strings or a comma-separated string, got %T", v)
}

// ResolvedExperimental is the experimental features named in [cell]
// experimental plus DEVCELL_EXPERIMENTAL (comma-separated), unioned, trimmed
// and deduplicated, in that order. Validation and the --experimental flag
// are internal/experiments' job (see experiments.Resolve).
func (c CellSection) ResolvedExperimental() []string {
	var out []string
	seen := map[string]bool{}
	add := func(names []string) {
		for _, n := range names {
			n = strings.TrimSpace(n)
			if n == "" || seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, n)
		}
	}
	add(c.Experimental)
	add(strings.Split(os.Getenv("DEVCELL_EXPERIMENTAL"), ","))
	return out
}

// ResolvedShortProjectDir returns whether the container workdir should use the
// short /<cellName> path instead of the host-based project path: env > toml > false.
func (c CellSection) ResolvedShortProjectDir() bool {
	if v := os.Getenv("DEVCELL_SHORT_PROJECT_DIR"); v == "1" {
		return true
	} else if v == "0" {
		return false
	}
	if c.ShortProjectDir != nil {
		return *c.ShortProjectDir
	}
	return false
}

// FlakeEnabled returns whether project-level flake.nix install is enabled: env > toml > false.
func (c CellSection) FlakeEnabled() bool {
	if v := os.Getenv("DEVCELL_FLAKE"); v == "1" {
		return true
	} else if v == "0" {
		return false
	}
	if c.Flake != nil {
		return *c.Flake
	}
	return false
}

// DefaultBootTimeout is how long `cell` waits for the container to finish
// booting before giving up. Override with [cell] boot_timeout or DEVCELL_BOOT_TIMEOUT.
const DefaultBootTimeout = 3 * time.Minute

// ResolvedBootTimeout returns the effective boot timeout: env > toml > 3m.
func (c CellSection) ResolvedBootTimeout() time.Duration {
	if v := os.Getenv("DEVCELL_BOOT_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	if c.BootTimeout != "" {
		if d, err := time.ParseDuration(c.BootTimeout); err == nil && d > 0 {
			return d
		}
	}
	return DefaultBootTimeout
}

// ResolvedTartSSHPort returns the effective SSH port: env > toml > default 22.
func (c CellSection) ResolvedTartSSHPort() int {
	if v := os.Getenv("DEVCELL_TART_SSH_PORT"); v != "" {
		if p := atoiOr(v, 0); p > 0 {
			return p
		}
	}
	if c.TartSSHPort > 0 {
		return c.TartSSHPort
	}
	return 22
}

// ResolvedTartSSHHost returns the effective SSH host: env > toml > default "localhost".
func (c CellSection) ResolvedTartSSHHost() string {
	if v := os.Getenv("DEVCELL_TART_SSH_HOST"); v != "" {
		return v
	}
	if c.TartSSHHost != "" {
		return c.TartSSHHost
	}
	return "localhost"
}

// ResolvedTartSSHUser returns the effective SSH user: env > toml > default "admin".
// Cirrus Labs OCI images ship with user "admin"; our init flow provisions
// into that account rather than creating a separate user.
func (c CellSection) ResolvedTartSSHUser() string {
	if v := os.Getenv("DEVCELL_TART_SSH_USER"); v != "" {
		return v
	}
	if c.TartSSHUser != "" {
		return c.TartSSHUser
	}
	return "admin"
}

// ResolvedTartSSHKey returns the effective SSH key path: env > toml > "".
func (c CellSection) ResolvedTartSSHKey() string {
	if v := os.Getenv("DEVCELL_TART_SSH_KEY"); v != "" {
		return v
	}
	return c.TartSSHKey
}

// ResolvedTartOCIImage returns the effective tart OCI base image: env > toml > default.
func (c CellSection) ResolvedTartOCIImage() string {
	if v := os.Getenv("DEVCELL_TART_OCI_IMAGE"); v != "" {
		return v
	}
	if c.TartOCIImage != "" {
		return c.TartOCIImage
	}
	return DefaultTartOCIImage
}

// ResolvedWinkitSSHPort returns the effective winkit SSH port:
// DEVCELL_WINKIT_SSH_PORT > toml > default 2222. The winkit engine only
// uses it when one of them is set; otherwise it allocates a port per cell ID.
func (c CellSection) ResolvedWinkitSSHPort() int {
	if p := atoiOr(Getenv("DEVCELL_WINKIT_SSH_PORT"), 0); p > 0 {
		return p
	}
	if c.WinkitSSHPort > 0 {
		return c.WinkitSSHPort
	}
	return 2222
}

// ResolvedWinkitWindowsISO returns the Windows ISO path:
// DEVCELL_WINKIT_WINDOWS_ISO > toml > "".
func (c CellSection) ResolvedWinkitWindowsISO() string {
	if v := Getenv("DEVCELL_WINKIT_WINDOWS_ISO"); v != "" {
		return v
	}
	return c.WinkitWindowsISO
}

// ResolvedWinkitCPUs returns the effective winkit vCPU count:
// DEVCELL_WINKIT_CPUS > toml > default 4.
func (c CellSection) ResolvedWinkitCPUs() int {
	if n := atoiOr(Getenv("DEVCELL_WINKIT_CPUS"), 0); n > 0 {
		return n
	}
	if c.WinkitCPUs > 0 {
		return c.WinkitCPUs
	}
	return 4
}

// ResolvedWinkitMemoryGB returns the effective winkit memory in GB:
// DEVCELL_WINKIT_MEMORY_GB > toml > default 4.
func (c CellSection) ResolvedWinkitMemoryGB() int {
	if n := atoiOr(Getenv("DEVCELL_WINKIT_MEMORY_GB"), 0); n > 0 {
		return n
	}
	if c.WinkitMemoryGB > 0 {
		return c.WinkitMemoryGB
	}
	return 4
}

// ResolvedRegistry returns the effective registry: env > toml > default.
func (c CellSection) ResolvedRegistry() string {
	if v := os.Getenv("DEVCELL_REGISTRY"); v != "" {
		return v
	}
	if c.Registry != "" {
		return c.Registry
	}
	return DefaultRegistry
}

// ResolvedGUI returns the effective GUI setting: true unless explicitly set to false.
func (c CellSection) ResolvedGUI() bool {
	if c.GUI == nil {
		return true
	}
	return *c.GUI
}

// ResolvedKVM returns the effective KVM passthrough setting: env > toml >
// default OFF. When no explicit setting exists, the docker engine auto-detects
// by probing the daemon host; see RunSpec.KVMAutoDetected in the engine layer.
func (c CellSection) ResolvedKVM() bool {
	if v := os.Getenv("DEVCELL_KVM"); v == "1" {
		return true
	} else if v == "0" {
		return false
	}
	if c.KVM != nil {
		return *c.KVM
	}
	return false
}

// KVMExplicitlyDisabled returns true when the user has explicitly opted out of
// KVM passthrough via DEVCELL_KVM=0 or [cell] kvm = false. When true, the
// engine must not auto-detect KVM even if the daemon host has /dev/kvm.
func (c CellSection) KVMExplicitlyDisabled() bool {
	if v := os.Getenv("DEVCELL_KVM"); v == "0" {
		return true
	}
	if c.KVM != nil && !*c.KVM {
		return true
	}
	return false
}

// ResolvedDockerSocket returns the effective docker socket mount setting:
// env > toml > default ON. Set docker_socket=false or DEVCELL_DOCKER_SOCKET=0
// to prevent mounting /var/run/docker.sock into the container.
func (c CellSection) ResolvedDockerSocket() bool {
	if v := os.Getenv("DEVCELL_DOCKER_SOCKET"); v == "0" {
		return false
	} else if v == "1" {
		return true
	}
	if c.DockerSocket != nil {
		return *c.DockerSocket
	}
	return true
}

// ResolvedPerCellImage returns true only when explicitly enabled.
func (c CellSection) ResolvedPerCellImage() bool {
	if c.PerCellImage == nil {
		return false
	}
	return *c.PerCellImage
}

// ResolvedStack returns Stack if set, else "base".
func (c CellSection) ResolvedStack() string {
	if c.Stack != "" {
		return c.Stack
	}
	return "base"
}

// StackExplicit reports whether the user opted into a specific stack via TOML
// (`[cell] stack = "..."`). Drives the build progress label — when false, the
// "stack=..." qualifier is suppressed (CELL-43). CLI/env overrides are
// handled at the call site by OR'ing the override into this flag.
func (c CellSection) StackExplicit() bool {
	return c.Stack != ""
}

// DescribeModulesSource classifies how the effective module set is sourced —
// stack-only, explicit-modules-only, both merged, or default — so the cell
// startup banner can tell the user at a glance what's about to load
// (CELL-48).
//
//	default (base stack, no extra modules)  // neither set
//	stack=<name>                            // only stack
//	modules=[a,b,c]                         // only explicit modules
//	stack=<name> + modules=[a,b,c] (merged) // both
func (c CellSection) DescribeModulesSource() string {
	hasStack := c.Stack != ""
	hasMods := len(c.Modules) > 0
	switch {
	case !hasStack && !hasMods:
		return "default (base stack, no extra modules)"
	case hasStack && !hasMods:
		return fmt.Sprintf("stack=%s", c.Stack)
	case !hasStack && hasMods:
		return fmt.Sprintf("modules=[%s]", strings.Join(c.Modules, ","))
	default:
		return fmt.Sprintf("stack=%s + modules=[%s] (merged)", c.Stack, strings.Join(c.Modules, ","))
	}
}

// ResolvedHostname returns the effective container hostname.
// Precedence: DEVCELL_HOSTNAME env > [cell] hostname in TOML > computed default
// (typically "devcell-<cellname>" assembled by config.Load).
func (c CellSection) ResolvedHostname(computed string) string {
	if v := os.Getenv("DEVCELL_HOSTNAME"); v != "" {
		return v
	}
	if c.Hostname != "" {
		return c.Hostname
	}
	return computed
}

// VolumeMount holds a single [[volumes]] entry or a [cell] volumes element.
type VolumeMount struct {
	Mount string `toml:"mount"`
}

// mergeCellVolumes appends [cell] volumes entries (strings) into the
// top-level Volumes slice, deduplicating by container path. The
// [[volumes]] table-array takes precedence on conflict.
func mergeCellVolumes(c *CellConfig) {
	if len(c.Cell.Volumes) == 0 {
		return
	}
	seen := make(map[string]bool, len(c.Volumes))
	for _, v := range c.Volumes {
		seen[v.ContainerPath()] = true
	}
	for _, s := range c.Cell.Volumes {
		vm := VolumeMount{Mount: s}
		cp := vm.ContainerPath()
		if seen[cp] {
			continue
		}
		seen[cp] = true
		c.Volumes = append(c.Volumes, vm)
	}
}

// mergeWinkitKeys copies the deprecated qemu_* spellings into their winkit_*
// replacements. A winkit_* key set in the same file wins.
func mergeWinkitKeys(c *CellSection) {
	if c.WinkitSSHPort == 0 {
		c.WinkitSSHPort = c.QemuSSHPort
	}
	if c.WinkitWindowsISO == "" {
		c.WinkitWindowsISO = c.QemuWindowsISO
	}
	if c.WinkitCPUs == 0 {
		c.WinkitCPUs = c.QemuCPUs
	}
	if c.WinkitMemoryGB == 0 {
		c.WinkitMemoryGB = c.QemuMemoryGB
	}
}

// mergeCellPorts appends [cell] ports entries into [ports] forward,
// deduplicating by value. Existing [ports] forward entries take precedence.
func mergeCellPorts(c *CellConfig) {
	if len(c.Cell.Ports) == 0 {
		return
	}
	seen := make(map[string]bool, len(c.Ports.Forward))
	for _, p := range c.Ports.Forward {
		seen[p] = true
	}
	for _, p := range c.Cell.Ports {
		if seen[p] {
			continue
		}
		seen[p] = true
		c.Ports.Forward = append(c.Ports.Forward, p)
	}
}

// mergeAgentsPeerMemory copies the deprecated shared_memory value into
// peer_memory when the new key is unset. Both spellings work during
// the deprecation window.
func mergeAgentsPeerMemory(c *CellConfig) {
	if c.Agents.PeerMemory == nil && c.Agents.SharedMemory != nil {
		c.Agents.PeerMemory = c.Agents.SharedMemory
	}
}

// mergeCellMcps appends [cell] mcps entries into [mcp] enabled,
// deduplicating by value. Existing [mcp] enabled entries take precedence.
func mergeCellMcps(c *CellConfig) {
	if len(c.Cell.Mcps) == 0 {
		return
	}
	seen := make(map[string]bool, len(c.Mcp.Enabled))
	for _, m := range c.Mcp.Enabled {
		seen[m] = true
	}
	for _, m := range c.Cell.Mcps {
		if seen[m] {
			continue
		}
		seen[m] = true
		c.Mcp.Enabled = append(c.Mcp.Enabled, m)
	}
}

// Resolved returns the mount string in `host:container[:mode]` form,
// expanding the single-path shorthand where a colonless value means
// "mount this path at the same path inside the container".
//
// Examples:
//
//	"/foo/bar"          → "/foo/bar:/foo/bar"
//	"/foo:/bar"         → "/foo:/bar"      (unchanged)
//	"/foo:/bar:ro"      → "/foo:/bar:ro"   (unchanged)
func (v VolumeMount) Resolved() string {
	if !strings.Contains(v.Mount, ":") && v.Mount != "" {
		return v.Mount + ":" + v.Mount
	}
	return v.Mount
}

// ContainerPath returns the container-side mount point with trailing slashes
// stripped so path comparisons work regardless of how the user wrote the path.
// For "host:container" or "host:container:mode" it returns "container".
// For shorthand (no colon) it returns the path itself (identity mount).
func (v VolumeMount) ContainerPath() string {
	if v.Mount == "" {
		return ""
	}
	parts := strings.SplitN(v.Mount, ":", 3)
	if len(parts) >= 2 {
		return strings.TrimRight(parts[1], "/")
	}
	return strings.TrimRight(v.Mount, "/")
}

// NixPackages holds [packages.nix] config: arbitrary nixpkgs packages
// from three channels matching the flake inputs in nixhome/flake.nix.
type NixPackages struct {
	Stable   []string `toml:"stable"`
	Unstable []string `toml:"unstable"`
	Edge     []string `toml:"edge"`
}

// PackagesSection holds [packages] config for npm, python, and nix tools.
// Nix packages are built into the image; npm and python tools are installed
// by mise at container start (see MiseTools).
type PackagesSection struct {
	Node   map[string]string `toml:"node"`   // name → npm version or range; "*" = latest
	Python map[string]string `toml:"python"` // name → mise version: "latest", "0.6", "0.6.9"; "*" = latest
	Nix    NixPackages       `toml:"nix"`

	// Deprecated [packages.npm], merged into Node by mergePackagesNode.
	Npm map[string]string `toml:"npm" hm:"-"`
}

// MiseTools renders [packages.python] and [packages.node] as a mise [tools]
// table (pipx:<name>, one venv per tool; npm:<name>), sorted by key. The
// container writes it to a mise conf.d file and installs it at start.
// Returns "" when both tables are empty.
func (p PackagesSection) MiseTools() string {
	var lines []string
	add := func(backend string, pkgs map[string]string) {
		for name, ver := range pkgs {
			if ver == "" || ver == "*" {
				ver = "latest"
			}
			lines = append(lines, fmt.Sprintf("%q = %q", backend+":"+name, ver))
		}
	}
	add("pipx", p.Python)
	add("npm", p.Node)
	if len(lines) == 0 {
		return ""
	}
	sort.Strings(lines)
	return "[tools]\n" + strings.Join(lines, "\n") + "\n"
}

// mergePackagesNode folds the deprecated [packages.npm] into
// [packages.node]; [packages.node] wins on a key conflict.
func mergePackagesNode(p *PackagesSection) {
	for name, ver := range p.Npm {
		if _, ok := p.Node[name]; ok {
			continue
		}
		if p.Node == nil {
			p.Node = make(map[string]string, len(p.Npm))
		}
		p.Node[name] = ver
	}
	p.Npm = nil
}

// validatePythonVersions rejects PEP 440 ranges: mise pins pipx tools with
// ==, so ">=0.6" would only fail later, at container start.
func validatePythonVersions(pkgs map[string]string) error {
	for name, ver := range pkgs {
		if strings.ContainsAny(ver, "<>=!~^,") {
			return fmt.Errorf(`[packages.python] %q = %q: version ranges are not supported; use "latest", a prefix like "0.6", or an exact version like "0.6.9"`, name, ver)
		}
	}
	return nil
}

// LLMProvider holds a single provider entry under [llm.providers.<name>].
type LLMProvider struct {
	BaseURL string   `toml:"base_url"`
	Models  []string `toml:"models"`
}

// LLMModelsSection pairs the default model with the provider catalog. It is
// also the shape of the deprecated [llm.models] table.
type LLMModelsSection struct {
	Default   string                 `toml:"default"`
	Providers map[string]LLMProvider `toml:"providers"`
}

// LLM providers that route agent traffic; empty means LLMProviderDefault.
const (
	// LLMProviderDefault means no rerouting: each agent uses its own vendor's
	// backend and login (Claude Code → Anthropic, Codex → OpenAI).
	LLMProviderDefault    = "default"
	LLMProviderOllama     = "ollama"
	LLMProviderOpenRouter = "openrouter"
	LLMProviderLMStudio   = "lmstudio"
)

// llmBuiltinProviders have a built-in base_url, so [llm.providers.<name>]
// may omit it. Any other name is a custom provider and must set base_url.
var llmBuiltinProviders = map[string]bool{
	LLMProviderOllama: true, LLMProviderOpenRouter: true, LLMProviderLMStudio: true,
}

// llmModelPrefixDeprecation is value-based (a "provider/" prefix inside
// [llm] model), so it is not in the key-based Deprecations table.
var llmModelPrefixDeprecation = Deprecation{
	Path:        []string{"llm", "model"},
	Name:        `[llm] model = "<provider>/<model>"`,
	Replacement: "[llm] provider + model",
	Message:     `set the provider separately: [llm] provider = "ollama" and model = "qwen3:8b"`,
}

// LLMSection holds [llm] config — all AI agent settings in one place.
//
// Two independent layers, each with an inline and a file form:
//
//   - SystemPrompt / SystemPromptFile REPLACE Claude Code's built-in prompt
//     (claude --system-prompt-file). Setting this discards the stock tool
//     guidance and safety instructions — you own the whole prompt.
//   - AppendSystemPrompt / AppendSystemPromptFile layer on top of whichever
//     base is in effect (claude --append-system-prompt-file), alongside the
//     container context devcell always contributes.
//
// Within a layer the inline and file forms are mutually exclusive — set one
// or neither. The resolver in internal/cell.ResolveSystemPrompt validates
// this and returns an error when both are set, so we don't fail config
// load for projects where the conflict is harmless (e.g. callers that
// don't read system prompts).
type LLMSection struct {
	SystemPrompt           string `toml:"system_prompt"`
	SystemPromptFile       string `toml:"system_prompt_file"`
	AppendSystemPrompt     string `toml:"append_system_prompt"`
	AppendSystemPromptFile string `toml:"append_system_prompt_file"`

	Provider  string                 `toml:"provider"`  // default | ollama | openrouter
	Model     string                 `toml:"model"`     // the provider's own model ID, no prefix
	Providers map[string]LLMProvider `toml:"providers"` // per-provider base_url + models

	// Deprecated keys, migrated into the fields above by migrateLLM.
	UseOllama     bool             `toml:"use_ollama" hm:"-"`
	UseOpenRouter bool             `toml:"use_openrouter" hm:"-"`
	Models        LLMModelsSection `toml:"models" hm:"-"`
}

// ActiveProvider returns Provider, defaulting to "default".
func (l LLMSection) ActiveProvider() string {
	if l.Provider == "" {
		return LLMProviderDefault
	}
	return l.Provider
}

// ModelFor returns [llm] model when provider is the configured one, else "".
// The model ID belongs to its provider; a flag switching providers for one
// run must not carry it over.
func (l LLMSection) ModelFor(provider string) string {
	if l.ActiveProvider() != provider {
		return ""
	}
	return l.Model
}

// migrateLLM folds the deprecated use_ollama / use_openrouter / [llm.models]
// keys into provider / model / providers (new keys win on conflict), splits a
// legacy "ollama/" or "openrouter/" model prefix into provider, and validates
// the result. prefixed reports whether a model prefix was split off.
func migrateLLM(l *LLMSection) (prefixed bool, err error) {
	legacy := ""
	switch {
	case l.UseOllama && l.UseOpenRouter:
		return false, fmt.Errorf("[llm] use_ollama and use_openrouter are both set; use [llm] provider = \"ollama\" or \"openrouter\"")
	case l.UseOllama:
		legacy = LLMProviderOllama
	case l.UseOpenRouter:
		legacy = LLMProviderOpenRouter
	}
	if legacy != "" {
		if l.Provider != "" && l.Provider != legacy {
			return false, fmt.Errorf("[llm] provider = %q conflicts with deprecated use_%s = true", l.Provider, legacy)
		}
		l.Provider = legacy
	}
	switch l.Provider {
	case "", LLMProviderDefault, LLMProviderOllama, LLMProviderOpenRouter:
	case "anthropic":
		return false, fmt.Errorf(`[llm] provider = "anthropic": use "default" (each agent's own backend; Claude Code uses Anthropic)`)
	default:
		return false, fmt.Errorf("[llm] provider = %q: must be %q, %q or %q", l.Provider, LLMProviderDefault, LLMProviderOllama, LLMProviderOpenRouter)
	}
	if l.Model == "" {
		l.Model = l.Models.Default
	}
	for name, p := range l.Models.Providers {
		if _, ok := l.Providers[name]; ok {
			continue
		}
		if l.Providers == nil {
			l.Providers = make(map[string]LLMProvider)
		}
		l.Providers[name] = p
	}
	l.UseOllama, l.UseOpenRouter, l.Models = false, false, LLMModelsSection{}

	// Only ollama/ and openrouter/ were ever used as prefixes. Other vendor
	// prefixes ("anthropic/", "deepseek/") are OpenRouter model IDs.
	if pfx, rest, ok := strings.Cut(l.Model, "/"); ok && (pfx == LLMProviderOllama || pfx == LLMProviderOpenRouter) {
		switch l.Provider {
		case "":
			// Prefix identifies the model's home provider but does not
			// activate it. Use [llm] provider = "ollama" for that.
		case pfx:
		default:
			return false, fmt.Errorf("[llm] model = %q is an %s model, but provider = %q; use a %s model ID without a provider/ prefix", l.Model, pfx, l.Provider, l.Provider)
		}
		l.Model = rest
		prefixed = true
	}

	for name, p := range l.Providers {
		if !llmBuiltinProviders[name] && p.BaseURL == "" {
			return false, fmt.Errorf("[llm.providers.%s] base_url is required for a custom provider", name)
		}
	}
	return prefixed, nil
}

// GitSection holds [git] config for git identity inside the container.
type GitSection struct {
	AuthorName     string `toml:"author_name"`
	AuthorEmail    string `toml:"author_email"`
	CommitterName  string `toml:"committer_name"`
	CommitterEmail string `toml:"committer_email"`
}

// HasIdentity reports whether any git identity field is set.
func (g GitSection) HasIdentity() bool {
	return g.AuthorName != "" || g.AuthorEmail != "" ||
		g.CommitterName != "" || g.CommitterEmail != ""
}

// ResolvedCommitterName returns CommitterName if set, else falls back to AuthorName.
func (g GitSection) ResolvedCommitterName() string {
	if g.CommitterName != "" {
		return g.CommitterName
	}
	return g.AuthorName
}

// ResolvedCommitterEmail returns CommitterEmail if set, else falls back to AuthorEmail.
func (g GitSection) ResolvedCommitterEmail() string {
	if g.CommitterEmail != "" {
		return g.CommitterEmail
	}
	return g.AuthorEmail
}

// PortsSection holds [ports] config for port forwarding.
type PortsSection struct {
	Forward   []string `toml:"forward"`    // port mappings: "3000", "8080:3000"
	PublishIP string   `toml:"publish_ip"` // host interface for `docker run -p`; default "0.0.0.0". Applies to VNC, RDP, and all forward entries.
}

// ResolvedPublishIP returns the effective host IP for `docker run -p`.
// Defaults to "0.0.0.0" when unset so cells are reachable from other hosts
// regardless of dockerd's bind default (some Docker Desktop / rootless setups
// default to 127.0.0.1, which would silently break remote RDP/VNC). Override
// in TOML to bind a specific NIC or "127.0.0.1" for loopback-only.
func (p PortsSection) ResolvedPublishIP() string {
	if p.PublishIP == "" {
		return "0.0.0.0"
	}
	return p.PublishIP
}

// SecretsSection holds [secrets.*] config, one subtable per secret provider.
type SecretsSection struct {
	OnePassword OnePasswordSecrets `toml:"onepassword"`
	Op          OnePasswordSecrets `toml:"op" hm:"-"` // alias for [secrets.onepassword]; TOML-only, not a nix option
}

// OnePasswordSecrets holds [secrets.onepassword] (alias [secrets.op]) config.
type OnePasswordSecrets struct {
	Documents []string `toml:"documents"` // 1Password document names to resolve via `op item get`
}

// mergeSecrets appends [secrets.onepassword] and [secrets.op] documents into
// [op] documents, which remains the field consumers read.
func mergeSecrets(c *CellConfig) {
	docs := unionDedupStrings(c.Secrets.OnePassword.Documents, c.Secrets.Op.Documents)
	c.Op.Documents = unionDedupStrings(c.Op.Documents, docs)
}

// OpSection holds the deprecated [op] config; [secrets.onepassword] merges into it.
type OpSection struct {
	Documents []string `toml:"documents"` // 1Password document names to resolve via `op item get`
	Items     []string `toml:"items"`     // deprecated: use documents (kept for backwards compat)
}

// ResolvedDocuments returns the merged list of documents + legacy items (deduped).
func (o OpSection) ResolvedDocuments() []string {
	if len(o.Items) == 0 {
		return o.Documents
	}
	if len(o.Documents) == 0 {
		return o.Items
	}
	seen := make(map[string]bool, len(o.Documents))
	out := make([]string, 0, len(o.Documents)+len(o.Items))
	for _, d := range o.Documents {
		out = append(out, d)
		seen[d] = true
	}
	for _, d := range o.Items {
		if !seen[d] {
			out = append(out, d)
		}
	}
	return out
}

// McpSection holds [mcp] config for per-repo MCP server enablement.
type McpSection struct {
	Enabled []string `toml:"enabled"` // MCP server names to enable (e.g. ["aws-api", "terraform"])
}

// StealthSection holds [stealth] config for browser fingerprint spoofing.
type StealthSection struct {
	Enabled   *bool  `toml:"enabled"`   // master switch; default: false
	Arch      string `toml:"arch"`      // Chrome getHighEntropyValues().architecture; default: host-detected
	Platform  string `toml:"platform"`  // Chrome platform; default: "Linux"
	UserAgent string `toml:"useragent"` // explicit UA override; default: auto-built from arch+platform
}

// ResolvedEnabled returns false when Enabled is nil (absent from config).
func (s StealthSection) ResolvedEnabled() bool {
	if s.Enabled == nil {
		return false
	}
	return *s.Enabled
}

// ResolvedArch returns the stealth architecture: explicit > host-detected.
// Maps runtime.GOARCH to Chrome's getHighEntropyValues().architecture values.
func (s StealthSection) ResolvedArch() string {
	if s.Arch != "" {
		return s.Arch
	}
	switch runtime.GOARCH {
	case "arm64", "arm":
		return "arm"
	default:
		return "x86"
	}
}

// ResolvedPlatform returns the stealth platform: explicit > "Linux" default.
func (s StealthSection) ResolvedPlatform() string {
	if s.Platform != "" {
		return s.Platform
	}
	return "Linux"
}

// ResolvedUserAgent builds a Chrome UA string matching the stealth identity.
// Explicit useragent > auto-built from arch+platform.
// On arm64 + Linux (default), produces a CrOS (Chromebook) UA for hardware
// realism: Chromebooks are the dominant arm64 browser devices.
func (s StealthSection) ResolvedUserAgent() string {
	if s.UserAgent != "" {
		return s.UserAgent
	}
	arch := s.ResolvedArch()
	platform := s.ResolvedPlatform()
	var platformUA string
	switch platform {
	case "macOS":
		platformUA = "Macintosh; Intel Mac OS X 10_15_7"
	case "Windows":
		platformUA = "Windows NT 10.0; Win64; x64"
	default:
		if arch == "arm" {
			platformUA = "X11; CrOS aarch64 15853.66.0"
		} else {
			platformUA = "X11; Linux x86_64"
		}
	}
	return "Mozilla/5.0 (" + platformUA + ") AppleWebKit/537.36 (KHTML, like Gecko) Chrome/137.0.0.0 Safari/537.36"
}

// DockerSection holds [docker] config for runtime container resource limits.
// Values follow the same env > toml > default resolution chain as other sections.
type DockerSection struct {
	Privileged  bool     `toml:"privileged"`    // run container with --privileged; default: false
	CapAdd      []string `toml:"cap_add"`       // extra Linux capabilities (e.g. ["SYS_ADMIN"]); default: none
	NetworkMode string   `toml:"network_mode"`  // docker --network value ("host", "none", or named); default: devcell-managed bridge
	MemLimit    string   `toml:"mem_limit"`     // docker --memory ceiling (e.g. "4g"); "0" = uncapped; env: DEVCELL_DOCKER_MEM_LIMIT
	CPULimit    string   `toml:"cpu_limit"`     // docker --cpus quota (e.g. "2"); "0" = no quota; env: DEVCELL_DOCKER_CPU_LIMIT
	ShmSize     string   `toml:"shm_size"`      // docker --shm-size (e.g. "1g"); env: DEVCELL_DOCKER_SHM_SIZE
	Devices     []string `toml:"devices"`       // extra --device flags (e.g. ["/dev/dri", "virtio/gpu=all"])
}

// ResolvedMemLimit returns the effective memory limit: env > toml > default "4g".
func (d DockerSection) ResolvedMemLimit() string {
	if v := os.Getenv("DEVCELL_DOCKER_MEM_LIMIT"); v != "" {
		return v
	}
	if d.MemLimit != "" {
		return d.MemLimit
	}
	return "4g"
}

// ResolvedCPULimit returns the effective CPU limit: env > toml > default "2".
func (d DockerSection) ResolvedCPULimit() string {
	if v := os.Getenv("DEVCELL_DOCKER_CPU_LIMIT"); v != "" {
		return v
	}
	if d.CPULimit != "" {
		return d.CPULimit
	}
	return "2"
}

// ResolvedShmSize returns the effective shm size: env > toml > default "1g".
func (d DockerSection) ResolvedShmSize() string {
	if v := os.Getenv("DEVCELL_DOCKER_SHM_SIZE"); v != "" {
		return v
	}
	if d.ShmSize != "" {
		return d.ShmSize
	}
	return "1g"
}

// BuildSection holds [build] config for nix-build resource ceilings.
// Values feed the same resolution chain as the env vars; an explicit env var
// always wins over TOML (env > toml > derived default).
type BuildSection struct {
	Memory     string `toml:"memory"`      // docker --memory ceiling (e.g. "16g"); "0" = uncapped; env: DEVCELL_BUILD_MEMORY
	CPUs       string `toml:"cpus"`        // docker --cpus quota (e.g. "8"); "0" = no quota; env: DEVCELL_BUILD_CPUS
	MaxJobs    int    `toml:"max_jobs"`    // nix max-jobs; 0 = derived from ceiling; env: DEVCELL_NIX_MAX_JOBS
	Cores      int    `toml:"cores"`       // nix cores (make -j per job); 0 = derived; env: DEVCELL_NIX_CORES
	Threads    int    `toml:"threads"`     // nix download threads (max-substitution-jobs + http-connections); 0 = 128; env: DEVCELL_BUILD_THREADS
	ChunkSize  string `toml:"chunk_size"`  // nix-cache push chunk size (e.g. "512MB"); 0 = single layer; env: DEVCELL_NIX_CACHE_CHUNK_SIZE
	UploadJobs int    `toml:"upload_jobs"` // nix-cache push concurrent blob streams; 0 = library default (6); env: DEVCELL_NIX_CACHE_UPLOAD_JOBS
}

// NixSection holds [nix] config for nix image and nixhome settings.
type NixSection struct {
	Image       string `toml:"image"`   // nix core image for nix builds; default: DefaultNixImage; env: DEVCELL_NIX_IMAGE
	NixhomePath string `toml:"nixhome"` // local nixhome path; overridden by DEVCELL_NIXHOME_PATH env
}

// ResolvedImage returns the effective nix image: env > toml > default.
// The result is always fully qualified (docker.io/ prefix) for Podman compatibility.
func (n NixSection) ResolvedImage() string {
	if v := os.Getenv("DEVCELL_NIX_IMAGE"); v != "" {
		return QualifyImage(v)
	}
	if n.Image != "" {
		return QualifyImage(n.Image)
	}
	return DefaultNixImage
}

// AwsSection holds [aws] config for AWS credential scoping.
type AwsSection struct {
	ReadOnly *bool `toml:"read_only"` // default: false (nil = not set → full access)
}

// ResolvedReadOnly returns false unless explicitly set to true.
func (a AwsSection) ResolvedReadOnly() bool {
	if a.ReadOnly == nil {
		return false
	}
	return *a.ReadOnly
}

// GUISection holds [gui] config for desktop/window-manager settings.
type GUISection struct {
	Enabled    *bool  `toml:"enabled"`    // default: true (nil = not set → true)
	WM         string `toml:"wm"`         // "icewm" (default) or "fluxbox"
	Resolution string `toml:"resolution"` // logical resolution; default: "1920x1080x24"
	Scale      int    `toml:"scale"`      // display scale factor (1=96dpi, 2=192dpi HiDPI); default: 1
}

// ResolvedEnabled returns the effective GUI setting: true unless explicitly set to false.
func (g GUISection) ResolvedEnabled() bool {
	if g.Enabled == nil {
		return true
	}
	return *g.Enabled
}

// ResolvedWM returns the effective window manager: "icewm" unless explicitly set.
func (g GUISection) ResolvedWM() string {
	if g.WM == "" {
		return "icewm"
	}
	return g.WM
}

// ResolvedResolution returns the logical resolution: "1920x1080x24" unless explicitly set.
func (g GUISection) ResolvedResolution() string {
	if g.Resolution == "" {
		return "1920x1080x24"
	}
	return g.Resolution
}

// ResolvedScale returns the display scale factor: 1 unless explicitly set.
func (g GUISection) ResolvedScale() int {
	if g.Scale <= 0 {
		return 1
	}
	return g.Scale
}

// ResolvedDPI returns the X server DPI: 96 * scale.
func (g GUISection) ResolvedDPI() int {
	return 96 * g.ResolvedScale()
}

// ResolvedFramebufferResolution returns the physical Xvfb framebuffer size:
// logical resolution multiplied by scale factor.
func (g GUISection) ResolvedFramebufferResolution() string {
	res := g.ResolvedResolution()
	scale := g.ResolvedScale()
	if scale == 1 {
		return res
	}
	parts := strings.SplitN(res, "x", 3)
	if len(parts) < 2 {
		return res
	}
	w, err := strconv.Atoi(parts[0])
	if err != nil {
		return res
	}
	h, err := strconv.Atoi(parts[1])
	if err != nil {
		return res
	}
	depth := "24"
	if len(parts) == 3 {
		depth = parts[2]
	}
	return fmt.Sprintf("%dx%dx%s", w*scale, h*scale, depth)
}

// WireguardEntry holds one [[wireguard]] table-array entry.
type WireguardEntry struct {
	Name    string `toml:"name"`
	Enabled bool   `toml:"enabled"`
	Config  string `toml:"config"`
}

// NetworkProxySection holds [network.proxy] config for egress filtering.
type NetworkProxySection struct {
	Enabled          *bool    `toml:"enabled"`
	Mode             string   `toml:"mode"`
	Presets          []string `toml:"presets"`
	Allow            []string `toml:"allow"`
	Block            []string `toml:"block"`
	AllowHostNetwork *bool    `toml:"allow_host_network"`
	Log              *bool    `toml:"log"`
	Image            string   `toml:"image"`
}

// ResolvedImage returns the squid image to use for the gateway sidecar.
func (p NetworkProxySection) ResolvedImage() string {
	if p.Image != "" {
		return p.Image
	}
	return ""
}

// ResolvedEnabled returns false when Enabled is nil (absent from config).
func (p NetworkProxySection) ResolvedEnabled() bool {
	if p.Enabled == nil {
		return false
	}
	return *p.Enabled
}

// ResolvedMode returns "allow" when Mode is empty (deny by default).
func (p NetworkProxySection) ResolvedMode() string {
	if p.Mode == "" {
		return "allow"
	}
	return p.Mode
}

// ResolvedAllowHostNetwork returns false when AllowHostNetwork is nil.
func (p NetworkProxySection) ResolvedAllowHostNetwork() bool {
	if p.AllowHostNetwork == nil {
		return false
	}
	return *p.AllowHostNetwork
}

// ResolvedLog returns true when Log is nil.
func (p NetworkProxySection) ResolvedLog() bool {
	if p.Log == nil {
		return true
	}
	return *p.Log
}

// NetworkSection holds [network] config.
type NetworkSection struct {
	Proxy NetworkProxySection `toml:"proxy"`
}

// SolitaryDirMode controls how a directory is isolated in solitary mode.
type SolitaryDirMode string

const (
	// SolitaryClone copies the original directory into .devcell/solitary/.
	SolitaryClone SolitaryDirMode = "clone"
	// SolitaryEmpty mounts a fresh empty directory from .devcell/solitary/.
	SolitaryEmpty SolitaryDirMode = "empty"
	// SolitaryBind passes the original host path through (no isolation).
	SolitaryBind SolitaryDirMode = "bind"
)

// SolitaryDirectories holds [solitary.directories] per-dir isolation modes.
type SolitaryDirectories struct {
	Project *SolitaryDirMode `toml:"project"` // "clone" (default), "empty", or "bind"
	Home    *SolitaryDirMode `toml:"home"`    // "empty" (default) or "bind"
	Mounts  *SolitaryDirMode `toml:"mounts"`  // "empty" (default) or "bind"
}

func (d SolitaryDirectories) ResolvedProject() SolitaryDirMode {
	if d.Project == nil {
		return SolitaryClone
	}
	return *d.Project
}

func (d SolitaryDirectories) ResolvedHome() SolitaryDirMode {
	if d.Home == nil {
		return SolitaryEmpty
	}
	return *d.Home
}

func (d SolitaryDirectories) ResolvedMounts() SolitaryDirMode {
	if d.Mounts == nil {
		return SolitaryEmpty
	}
	return *d.Mounts
}

// SolitarySection holds [solitary] config for solitary-mode behavior.
type SolitarySection struct {
	Enabled     *bool               `toml:"enabled"`      // enable solitary mode from config; default: false; CLI --solitary / DEVCELL_SOLITARY=1 override
	Directories SolitaryDirectories `toml:"directories"`  // per-directory isolation modes
	UseWorktree *bool               `toml:"use_worktree"` // use git worktree for project clone; default: false (stubbed)
	Secrets     *bool               `toml:"secrets"`      // load 1Password secrets into the container; default: false
}

// ResolvedEnabled returns false (default) unless explicitly set to true.
func (s SolitarySection) ResolvedEnabled() bool {
	if s.Enabled == nil {
		return false
	}
	return *s.Enabled
}

// ResolvedSecrets returns false (default) unless explicitly set to true.
func (s SolitarySection) ResolvedSecrets() bool {
	if s.Secrets == nil {
		return false
	}
	return *s.Secrets
}

// ResolvedUseWorktree returns false (default) unless explicitly set to true.
func (s SolitarySection) ResolvedUseWorktree() bool {
	if s.UseWorktree == nil {
		return false
	}
	return *s.UseWorktree
}

// ServicesSection holds [services] config for managed database services.
// When a service is enabled, the corresponding nix module is implied
// automatically (like [[wireguard]] implies the wireguard module).
type ServicesSection struct {
	Postgres *bool `toml:"postgres"` // start PostgreSQL 17 at boot; default: false
	MySQL    *bool `toml:"mysql"`    // start MariaDB 11 (MySQL 8 compatible) at boot; default: false
}

// ResolvedPostgres returns whether PostgreSQL should start at boot: env > toml > false.
func (s ServicesSection) ResolvedPostgres() bool {
	if v := os.Getenv("DEVCELL_SERVICE_POSTGRES"); v == "1" {
		return true
	} else if v == "0" {
		return false
	}
	if s.Postgres != nil {
		return *s.Postgres
	}
	return false
}

// ResolvedMySQL returns whether MySQL should start at boot: env > toml > false.
func (s ServicesSection) ResolvedMySQL() bool {
	if v := os.Getenv("DEVCELL_SERVICE_MYSQL"); v == "1" {
		return true
	} else if v == "0" {
		return false
	}
	if s.MySQL != nil {
		return *s.MySQL
	}
	return false
}

// AgentsSection holds [agents] config for cross-agent behavior.
type AgentsSection struct {
	PeerMemory   *bool `toml:"peer_memory"`   // enable peer-memory MCP; nil = unset -> false
	SharedMemory *bool `toml:"shared_memory"` // deprecated: use peer_memory
}

// ResolvedPeerMemory returns whether peer memory sharing is enabled. Default: false.
func (a AgentsSection) ResolvedPeerMemory() bool {
	if a.PeerMemory != nil {
		return *a.PeerMemory
	}
	return false
}

// StorageSection holds [storage] config.
type StorageSection struct {
	CacheDir    string `toml:"cache_dir"`    // host cache root; default: ~/.cache/devcell
	SharedCache *bool  `toml:"shared_cache"` // nil = unset -> true when experiment enabled
}

// ResolvedCacheDir returns the absolute host cache directory.
// Expands ~/; defaults to ~/.cache/devcell.
func (s StorageSection) ResolvedCacheDir() string {
	if s.CacheDir != "" {
		if strings.HasPrefix(s.CacheDir, "~/") {
			home, _ := os.UserHomeDir()
			return filepath.Join(home, s.CacheDir[2:])
		}
		return s.CacheDir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "devcell")
}

// ResolvedSharedCache returns whether caches are shared. Default: true.
func (s StorageSection) ResolvedSharedCache() bool {
	if s.SharedCache != nil {
		return *s.SharedCache
	}
	return true
}

// CellConfig is the merged configuration from all TOML layers.
type CellConfig struct {
	Cell      CellSection
	Docker    DockerSection  `toml:"docker"`
	Build     BuildSection   `toml:"build"`
	Nix       NixSection     `toml:"nix"`
	LLM       LLMSection     `toml:"llm"`
	Git       GitSection     `toml:"git"`
	Ports     PortsSection   `toml:"ports"`
	Op        OpSection      `toml:"op"`
	Secrets   SecretsSection `toml:"secrets"`
	Aws       AwsSection     `toml:"aws"`
	Mcp       McpSection     `toml:"mcp"`
	Stealth   StealthSection `toml:"stealth"`
	GUI       GUISection     `toml:"gui"`
	Theme     ThemeSection   `toml:"theme"`
	Network   NetworkSection `toml:"network"`
	Storage   StorageSection  `toml:"storage"`
	Solitary  SolitarySection `toml:"solitary"`
	Services  ServicesSection `toml:"services"`
	Agents    AgentsSection   `toml:"agents"`
	Env       map[string]string
	Mise      map[string]string `toml:"mise"` // [mise] — keys map to MISE_<UPPER_KEY> env vars
	Volumes   []VolumeMount
	Packages  PackagesSection
	Wireguard []WireguardEntry `toml:"wireguard"`

	DeprecatedUses []DeprecatedUse `toml:"-"` // deprecated keys found while loading, in file order
}

// ThemeSection holds [theme]: colours of the CELL-655 cage bar. name picks
// a preset (devcell, brand, nord, catppuccin-mocha, tokyo-night); every
// other key overrides one colour of that preset. The bar has three elements,
// each with its own colours: the workspace name, the cell name and the
// status panel (clocks). Colours are tmux colours: "#rrggbb",
// "colour0".."colour255", or a name such as "brightblue".
type ThemeSection struct {
	Name        string `toml:"name"`         // preset; default: "devcell" (cool tone)
	BarBG       string `toml:"bar_bg"`       // background of the bar between elements
	BarFG       string `toml:"bar_fg"`       // foreground of the bar between elements
	WorkspaceBG string `toml:"workspace_bg"` // workspace name element
	WorkspaceFG string `toml:"workspace_fg"`
	CellBG      string `toml:"cell_bg"` // cell name element (<project>-<cellID>)
	CellFG      string `toml:"cell_fg"`
	StatusBG    string `toml:"status_bg"` // status panel (clocks), right-aligned
	StatusFG    string `toml:"status_fg"`
	Accent      string `toml:"accent"`    // copy-mode selection and messages
	Separator   string `toml:"separator"` // between status panel blocks; default: " | "
}

// LoadFile parses a TOML file into CellConfig.
// Returns zero value + nil error if the file does not exist.
func LoadFile(path string) (CellConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return CellConfig{}, nil
		}
		return CellConfig{}, err
	}
	return loadBytes(data, path)
}

// loadBytes is LoadFile on already-read content. path only labels
// deprecation warnings. MigrateTOML uses it to prove a rewritten config
// loads before anything is written.
func loadBytes(data []byte, path string) (CellConfig, error) {
	var c CellConfig
	md, err := toml.Decode(string(data), &c)
	if err != nil {
		return CellConfig{}, err
	}
	if err := checkUnknownKeys(md); err != nil {
		return CellConfig{}, err
	}
	c.DeprecatedUses = detectDeprecations(md, path)
	migrateGUIField(&c)
	if c.Nix.NixhomePath == "" {
		c.Nix.NixhomePath = c.Cell.NixhomePath
	}
	mergeWinkitKeys(&c.Cell)
	mergeCellVolumes(&c)
	mergeCellPorts(&c)
	mergeCellMcps(&c)
	mergeSecrets(&c)
	mergeAgentsPeerMemory(&c)
	mergePackagesNode(&c.Packages)
	if err := validatePythonVersions(c.Packages.Python); err != nil {
		return CellConfig{}, err
	}
	prefixed, err := migrateLLM(&c.LLM)
	if err != nil {
		return CellConfig{}, err
	}
	if prefixed && md.IsDefined("llm", "model") {
		c.DeprecatedUses = append(c.DeprecatedUses, DeprecatedUse{Deprecation: llmModelPrefixDeprecation, File: path})
	}
	sort.Strings(c.Cell.Modules)
	return c, nil
}

// checkUnknownKeys rejects keys that match no config field, so a typo or a
// key devcell no longer reads fails loudly instead of being ignored.
func checkUnknownKeys(md toml.MetaData) error {
	undecoded := md.Undecoded()
	if len(undecoded) == 0 {
		return nil
	}
	// Report an unknown table once, not every key inside it.
	var keys []string
	for _, k := range undecoded {
		name := k.String()
		if n := len(keys); n > 0 && strings.HasPrefix(name, keys[n-1]+".") {
			continue
		}
		keys = append(keys, name)
	}
	return fmt.Errorf("unknown config keys: %s (check spelling; `cell init` writes every supported option)", strings.Join(keys, ", "))
}

// migrateGUIField copies legacy [cell] gui into [gui] enabled when the new
// section is not explicitly set. This preserves backward compatibility with
// configs that use [cell] gui = false instead of [gui] enabled = false.
func migrateGUIField(c *CellConfig) {
	if c.Cell.GUI != nil && c.GUI.Enabled == nil {
		c.GUI.Enabled = c.Cell.GUI
	}
}

// unionDedupStrings returns a + b with duplicates removed, preserving the
// order of `a` followed by items in `b` not already in `a`.
func unionDedupStrings(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, v := range a {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for _, v := range b {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// mergeShorthandIntoNixStable unions [cell] packages into [packages.nix] stable,
// preserving nil (unset) vs empty-slice (escape hatch) semantics.
func mergeShorthandIntoNixStable(nixStable, cellPkgs []string) []string {
	if len(cellPkgs) == 0 {
		// [cell] packages = [] clears the global list, like stable = [] did.
		if nixStable == nil && cellPkgs != nil {
			return []string{}
		}
		return nixStable
	}
	if nixStable == nil {
		return unionDedupStrings(nil, cellPkgs)
	}
	return unionDedupStrings(nixStable, cellPkgs)
}

// mergeNixPkgTier merges one [packages.nix] tier with the same semantics as
// [cell].modules: union-dedup, sorted; explicit empty slice clears global.
func mergeNixPkgTier(global, project []string) []string {
	if project != nil && len(project) == 0 {
		return []string{}
	}
	merged := unionDedupStrings(global, project)
	sort.Strings(merged)
	return merged
}

// Merge returns a new CellConfig with project overriding global for scalars;
// slices accumulate (Volumes, Ports.Forward, Op documents, [cell].modules).
// For [cell].modules: explicit empty list in project ([]) clears global as
// escape hatch; otherwise project values are unioned with global, deduped.
func Merge(global, project CellConfig) CellConfig {
	out := CellConfig{
		Cell:           global.Cell,
		Env:            make(map[string]string),
		Mise:           make(map[string]string),
		DeprecatedUses: append(append([]DeprecatedUse(nil), global.DeprecatedUses...), project.DeprecatedUses...),
	}

	// Copy global env
	for k, v := range global.Env {
		out.Env[k] = v
	}
	// Project overrides / extends
	for k, v := range project.Env {
		out.Env[k] = v
	}

	// Mise: same accumulate semantics as Env
	for k, v := range global.Mise {
		out.Mise[k] = v
	}
	for k, v := range project.Mise {
		out.Mise[k] = v
	}

	// Scalars: project wins when non-zero
	if project.Cell.ImageTag != "" {
		out.Cell.ImageTag = project.Cell.ImageTag
	}
	if project.Cell.GUI != nil {
		out.Cell.GUI = project.Cell.GUI
	}
	if project.Cell.Timezone != "" {
		out.Cell.Timezone = project.Cell.Timezone
	}
	if project.Cell.Locale != "" {
		out.Cell.Locale = project.Cell.Locale
	}
	if project.Cell.Stack != "" {
		out.Cell.Stack = project.Cell.Stack
	}
	// Modules: union global+project with dedup, preserving global order.
	// Explicit empty list in project (modules = []) clears global as escape hatch.
	// See CELL-67 for rationale.
	if project.Cell.Modules != nil && len(project.Cell.Modules) == 0 {
		out.Cell.Modules = []string{}
	} else {
		out.Cell.Modules = unionDedupStrings(global.Cell.Modules, project.Cell.Modules)
	}
	if project.Cell.KVM != nil {
		out.Cell.KVM = project.Cell.KVM
	}
	if project.Cell.PerCellImage != nil {
		out.Cell.PerCellImage = project.Cell.PerCellImage
	}
	if project.Cell.Hostname != "" {
		out.Cell.Hostname = project.Cell.Hostname
	}
	if project.Cell.MacAddress != "" {
		out.Cell.MacAddress = project.Cell.MacAddress
	}
	if project.Cell.Background != nil {
		out.Cell.Background = project.Cell.Background
	}
	if project.Cell.ShortProjectDir != nil {
		out.Cell.ShortProjectDir = project.Cell.ShortProjectDir
	}
	if project.Cell.TartSSHPort > 0 {
		out.Cell.TartSSHPort = project.Cell.TartSSHPort
	}
	if project.Cell.TartSSHHost != "" {
		out.Cell.TartSSHHost = project.Cell.TartSSHHost
	}
	if project.Cell.TartSSHUser != "" {
		out.Cell.TartSSHUser = project.Cell.TartSSHUser
	}
	if project.Cell.TartSSHKey != "" {
		out.Cell.TartSSHKey = project.Cell.TartSSHKey
	}
	if project.Cell.TartOCIImage != "" {
		out.Cell.TartOCIImage = project.Cell.TartOCIImage
	}
	// The qemu_* spellings were merged into these by LoadFile.
	if project.Cell.WinkitSSHPort > 0 {
		out.Cell.WinkitSSHPort = project.Cell.WinkitSSHPort
	}
	if project.Cell.WinkitWindowsISO != "" {
		out.Cell.WinkitWindowsISO = project.Cell.WinkitWindowsISO
	}
	if project.Cell.WinkitCPUs > 0 {
		out.Cell.WinkitCPUs = project.Cell.WinkitCPUs
	}
	if project.Cell.WinkitMemoryGB > 0 {
		out.Cell.WinkitMemoryGB = project.Cell.WinkitMemoryGB
	}
	if project.Cell.QemuSSHHost != "" {
		out.Cell.QemuSSHHost = project.Cell.QemuSSHHost
	}
	if project.Cell.QemuDiskSizeGB > 0 {
		out.Cell.QemuDiskSizeGB = project.Cell.QemuDiskSizeGB
	}
	if project.Cell.QemuDisplay != "" {
		out.Cell.QemuDisplay = project.Cell.QemuDisplay
	}
	if project.Cell.LibvirtURI != "" {
		out.Cell.LibvirtURI = project.Cell.LibvirtURI
	}
	if project.Cell.QemuProjectSync != "" {
		out.Cell.QemuProjectSync = project.Cell.QemuProjectSync
	}
	if project.Cell.DefaultCommand != "" {
		out.Cell.DefaultCommand = project.Cell.DefaultCommand
	}
	// Path map accumulates like Env: global entries plus project entries,
	// project winning on the same key.
	if len(global.Cell.LibvirtPathMap) > 0 || len(project.Cell.LibvirtPathMap) > 0 {
		merged := make(map[string]string, len(global.Cell.LibvirtPathMap)+len(project.Cell.LibvirtPathMap))
		for k, v := range global.Cell.LibvirtPathMap {
			merged[k] = v
		}
		for k, v := range project.Cell.LibvirtPathMap {
			merged[k] = v
		}
		out.Cell.LibvirtPathMap = merged
	}
	if project.Cell.Engine != "" {
		out.Cell.Engine = project.Cell.Engine
	}

	// LLM: project wins for scalars, providers accumulate
	out.LLM = global.LLM
	if project.LLM.SystemPrompt != "" {
		out.LLM.SystemPrompt = project.LLM.SystemPrompt
	}
	if project.LLM.SystemPromptFile != "" {
		out.LLM.SystemPromptFile = project.LLM.SystemPromptFile
	}
	if project.LLM.AppendSystemPrompt != "" {
		out.LLM.AppendSystemPrompt = project.LLM.AppendSystemPrompt
	}
	if project.LLM.AppendSystemPromptFile != "" {
		out.LLM.AppendSystemPromptFile = project.LLM.AppendSystemPromptFile
	}
	if project.LLM.Provider != "" {
		// The global model is an ID for the global provider; drop it when
		// the project switches providers without naming its own model.
		if project.LLM.Provider != global.LLM.ActiveProvider() {
			out.LLM.Model = ""
		}
		out.LLM.Provider = project.LLM.Provider
	}
	if project.LLM.Model != "" {
		out.LLM.Model = project.LLM.Model
	}

	// Git: project wins when non-zero
	out.Git = global.Git
	if project.Git.AuthorName != "" {
		out.Git.AuthorName = project.Git.AuthorName
	}
	if project.Git.AuthorEmail != "" {
		out.Git.AuthorEmail = project.Git.AuthorEmail
	}
	if project.Git.CommitterName != "" {
		out.Git.CommitterName = project.Git.CommitterName
	}
	if project.Git.CommitterEmail != "" {
		out.Git.CommitterEmail = project.Git.CommitterEmail
	}

	// AWS: project wins when non-nil
	out.Aws = global.Aws
	if project.Aws.ReadOnly != nil {
		out.Aws.ReadOnly = project.Aws.ReadOnly
	}

	// Mcp: enabled list accumulates (union-dedup, sorted) like [cell].modules.
	out.Mcp.Enabled = unionDedupStrings(global.Mcp.Enabled, project.Mcp.Enabled)
	sort.Strings(out.Mcp.Enabled)

	// Stealth: enabled is OR (like proxy); image is global wins (like proxy);
	// arch/platform/useragent: project wins when non-empty.
	out.Stealth = global.Stealth
	if global.Stealth.ResolvedEnabled() || project.Stealth.ResolvedEnabled() {
		b := true
		out.Stealth.Enabled = &b
	}
	if project.Stealth.Arch != "" {
		out.Stealth.Arch = project.Stealth.Arch
	}
	if project.Stealth.Platform != "" {
		out.Stealth.Platform = project.Stealth.Platform
	}
	if project.Stealth.UserAgent != "" {
		out.Stealth.UserAgent = project.Stealth.UserAgent
	}
	// Build: project wins when non-zero
	out.Build = global.Build
	if project.Build.Memory != "" {
		out.Build.Memory = project.Build.Memory
	}
	if project.Build.CPUs != "" {
		out.Build.CPUs = project.Build.CPUs
	}
	if project.Build.MaxJobs != 0 {
		out.Build.MaxJobs = project.Build.MaxJobs
	}
	if project.Build.Cores != 0 {
		out.Build.Cores = project.Build.Cores
	}
	if project.Build.ChunkSize != "" {
		out.Build.ChunkSize = project.Build.ChunkSize
	}
	if project.Build.UploadJobs != 0 {
		out.Build.UploadJobs = project.Build.UploadJobs
	}

	// Docker: project wins when non-empty / true
	out.Docker = global.Docker
	if project.Docker.Privileged {
		out.Docker.Privileged = true
	}
	if len(project.Docker.CapAdd) > 0 {
		out.Docker.CapAdd = unionDedupStrings(global.Docker.CapAdd, project.Docker.CapAdd)
	}
	if project.Docker.NetworkMode != "" {
		out.Docker.NetworkMode = project.Docker.NetworkMode
	}
	if project.Docker.MemLimit != "" {
		out.Docker.MemLimit = project.Docker.MemLimit
	}
	if project.Docker.CPULimit != "" {
		out.Docker.CPULimit = project.Docker.CPULimit
	}
	if project.Docker.ShmSize != "" {
		out.Docker.ShmSize = project.Docker.ShmSize
	}
	if len(project.Docker.Devices) > 0 {
		out.Docker.Devices = unionDedupStrings(global.Docker.Devices, project.Docker.Devices)
	}

	// Nix: project wins when non-empty
	out.Nix = global.Nix
	if project.Nix.Image != "" {
		out.Nix.Image = project.Nix.Image
	}
	if project.Nix.NixhomePath != "" {
		out.Nix.NixhomePath = project.Nix.NixhomePath
	}

	// GUI: project wins when non-zero
	out.GUI = global.GUI
	if project.GUI.Enabled != nil {
		out.GUI.Enabled = project.GUI.Enabled
	}
	if project.GUI.WM != "" {
		out.GUI.WM = project.GUI.WM
	}
	if project.GUI.Resolution != "" {
		out.GUI.Resolution = project.GUI.Resolution
	}
	if project.GUI.Scale != 0 {
		out.GUI.Scale = project.GUI.Scale
	}

	// Op documents: accumulate from both Documents and legacy Items, deduped.
	// ResolvedDocuments() merges documents+items per layer; then we dedup across layers.
	globalDocs := global.Op.ResolvedDocuments()
	projectDocs := project.Op.ResolvedDocuments()
	seen := make(map[string]bool, len(globalDocs))
	for _, d := range globalDocs {
		out.Op.Documents = append(out.Op.Documents, d)
		seen[d] = true
	}
	for _, d := range projectDocs {
		if !seen[d] {
			out.Op.Documents = append(out.Op.Documents, d)
		}
	}

	// Ports: accumulate, deduped (same as Op items)
	portSeen := make(map[string]bool, len(global.Ports.Forward))
	for _, p := range global.Ports.Forward {
		out.Ports.Forward = append(out.Ports.Forward, p)
		portSeen[p] = true
	}
	for _, p := range project.Ports.Forward {
		if !portSeen[p] {
			out.Ports.Forward = append(out.Ports.Forward, p)
		}
	}

	// Ports.PublishIP: scalar, project wins when non-empty
	out.Ports.PublishIP = global.Ports.PublishIP
	if project.Ports.PublishIP != "" {
		out.Ports.PublishIP = project.Ports.PublishIP
	}

	// Volumes accumulate; project wins when both layers mount at the same
	// container path. Dedup by ContainerPath prevents Docker's
	// "Duplicate mount point" error.
	{
		seen := make(map[string]int, len(global.Volumes)+len(project.Volumes))
		for _, v := range global.Volumes {
			cp := v.ContainerPath()
			seen[cp] = len(out.Volumes)
			out.Volumes = append(out.Volumes, v)
		}
		for _, v := range project.Volumes {
			cp := v.ContainerPath()
			if idx, ok := seen[cp]; ok {
				out.Volumes[idx] = v
			} else {
				seen[cp] = len(out.Volumes)
				out.Volumes = append(out.Volumes, v)
			}
		}
	}

	// LLM providers accumulate (project wins on key conflict)
	if len(global.LLM.Providers) > 0 || len(project.LLM.Providers) > 0 {
		out.LLM.Providers = make(map[string]LLMProvider)
		for k, v := range global.LLM.Providers {
			out.LLM.Providers[k] = v
		}
		for k, v := range project.LLM.Providers {
			out.LLM.Providers[k] = v
		}
	}

	// Packages.Nix: union-dedup per tier, same semantics as [cell].modules.
	// Explicit empty slice in project clears global (escape hatch).
	// [cell] packages is the stable channel; the deprecated [packages.nix] stable merges into it.
	globalStable := unionDedupStrings(global.Packages.Nix.Stable, global.Cell.Packages)
	projectStable := mergeShorthandIntoNixStable(project.Packages.Nix.Stable, project.Cell.Packages)
	out.Packages.Nix.Stable = mergeNixPkgTier(globalStable, projectStable)
	out.Packages.Nix.Unstable = mergeNixPkgTier(global.Packages.Nix.Unstable, project.Packages.Nix.Unstable)
	out.Packages.Nix.Edge = mergeNixPkgTier(global.Packages.Nix.Edge, project.Packages.Nix.Edge)

	// Packages.Node/Python: maps accumulate (same semantics as Env — project wins on key conflict).
	if len(global.Packages.Node) > 0 || len(project.Packages.Node) > 0 {
		out.Packages.Node = make(map[string]string, len(global.Packages.Node)+len(project.Packages.Node))
		for k, v := range global.Packages.Node {
			out.Packages.Node[k] = v
		}
		for k, v := range project.Packages.Node {
			out.Packages.Node[k] = v
		}
	}
	if len(global.Packages.Python) > 0 || len(project.Packages.Python) > 0 {
		out.Packages.Python = make(map[string]string, len(global.Packages.Python)+len(project.Packages.Python))
		for k, v := range global.Packages.Python {
			out.Packages.Python[k] = v
		}
		for k, v := range project.Packages.Python {
			out.Packages.Python[k] = v
		}
	}

	// Wireguard: accumulate, project wins on name conflict.
	if len(global.Wireguard) > 0 || len(project.Wireguard) > 0 {
		seen := make(map[string]int, len(global.Wireguard))
		for _, wg := range global.Wireguard {
			seen[wg.Name] = len(out.Wireguard)
			out.Wireguard = append(out.Wireguard, wg)
		}
		for _, wg := range project.Wireguard {
			if idx, ok := seen[wg.Name]; ok {
				out.Wireguard[idx] = wg
			} else {
				seen[wg.Name] = len(out.Wireguard)
				out.Wireguard = append(out.Wireguard, wg)
			}
		}
	}

	// Network proxy: intersection semantics. A project cannot widen past a
	// global constraint. enabled=OR, block=union, mode="allow" wins,
	// allow_host_network=AND.
	out.Network = mergeNetwork(global.Network, project.Network)

	// Storage: project scalars win
	out.Storage = global.Storage
	if project.Storage.CacheDir != "" {
		out.Storage.CacheDir = project.Storage.CacheDir
	}
	if project.Storage.SharedCache != nil {
		out.Storage.SharedCache = project.Storage.SharedCache
	}

	// Solitary: project wins when non-nil
	out.Solitary = global.Solitary
	if project.Solitary.Enabled != nil {
		out.Solitary.Enabled = project.Solitary.Enabled
	}
	if project.Solitary.Directories.Project != nil {
		out.Solitary.Directories.Project = project.Solitary.Directories.Project
	}
	if project.Solitary.Directories.Home != nil {
		out.Solitary.Directories.Home = project.Solitary.Directories.Home
	}
	if project.Solitary.Directories.Mounts != nil {
		out.Solitary.Directories.Mounts = project.Solitary.Directories.Mounts
	}
	if project.Solitary.UseWorktree != nil {
		out.Solitary.UseWorktree = project.Solitary.UseWorktree
	}
	if project.Solitary.Secrets != nil {
		out.Solitary.Secrets = project.Solitary.Secrets
	}

	// Services: project wins when non-nil
	out.Services = global.Services
	if project.Services.Postgres != nil {
		out.Services.Postgres = project.Services.Postgres
	}
	if project.Services.MySQL != nil {
		out.Services.MySQL = project.Services.MySQL
	}

	// Agents: project wins when non-nil
	out.Agents = global.Agents
	if project.Agents.PeerMemory != nil {
		out.Agents.PeerMemory = project.Agents.PeerMemory
	}

	migrateGUIField(&out)
	ApplyImpliedModules(&out)
	return out
}

// ApplyEnv overrides scalar fields from environment variables.
func ApplyEnv(c *CellConfig, getenv func(string) string) {
	if tag := getenv("IMAGE_TAG"); tag != "" {
		c.Cell.ImageTag = tag
	}
	if p := getenv("DEVCELL_NIXHOME_PATH"); p != "" {
		c.Nix.NixhomePath = p
	}
	if v := getenv("DEVCELL_NIX_IMAGE"); v != "" {
		c.Nix.Image = v
	}
	perCellImage := getenv("DEVCELL_PER_CELL_IMAGE")
	if perCellImage == "" {
		if legacy := getenv("DEVCELL_PER_SESSION_IMAGE"); legacy != "" {
			perCellImage = legacy
			c.DeprecatedUses = append(c.DeprecatedUses, DeprecatedUse{
				Deprecation: Deprecation{
					Name:        "DEVCELL_PER_SESSION_IMAGE",
					Replacement: "DEVCELL_PER_CELL_IMAGE",
					Message:     "use DEVCELL_PER_CELL_IMAGE instead",
				},
			})
		}
	}
	if perCellImage == "true" || perCellImage == "1" {
		b := true
		c.Cell.PerCellImage = &b
	}
	if v := getenv("DEVCELL_DEFAULT_COMMAND"); v != "" {
		c.Cell.DefaultCommand = v
	}
	c.DeprecatedUses = append(c.DeprecatedUses, renamedEnvUses(getenv)...)
}

// LoadLayered loads global + project files, merges them, then applies env overrides.
// Multiple project paths are merged left-to-right: each successive layer wins.
// Returns an error if any file exists but has a parse error (missing files are fine).
func LoadLayered(globalPath string, getenv func(string) string, projectPaths ...string) (CellConfig, error) {
	merged, err := LoadFile(globalPath)
	if err != nil {
		return CellConfig{}, fmt.Errorf("parsing %s: %w", globalPath, err)
	}
	for _, pp := range projectPaths {
		layer, err := LoadFile(pp)
		if err != nil {
			return CellConfig{}, fmt.Errorf("parsing %s: %w", pp, err)
		}
		merged = Merge(merged, layer)
	}
	ApplyEnv(&merged, getenv)
	// CELL-331: [a,b] and [b,a] must resolve to the same image tag and
	// home-manager closure regardless of which layer contributed what.
	sort.Strings(merged.Cell.Modules)
	return merged, nil
}

// resolveProjectConfigs returns existing project config files in merge order.
// devcell.toml is loaded first, .devcell.toml merges on top (wins on conflicts).
// Both are valid; neither is deprecated.
func resolveProjectConfigs(cwd string) []string {
	var paths []string
	p := filepath.Join(cwd, "devcell.toml")
	if _, err := os.Stat(p); err == nil {
		paths = append(paths, p)
	}
	p = filepath.Join(cwd, ".devcell.toml")
	if _, err := os.Stat(p); err == nil {
		paths = append(paths, p)
	}
	return paths
}

// LoadFromOSWithDirs loads the layered config using explicit directories and os.Getenv.
// Both devcell.toml and .devcell.toml are valid project configs. When both
// exist, devcell.toml loads first and .devcell.toml merges on top (wins).
// Returns an error if a config file exists but has a parse error.
func LoadFromOSWithDirs(configDir, cwd string) (CellConfig, error) {
	globalPath := configDir + "/devcell.toml"
	projectPaths := resolveProjectConfigs(cwd)
	return LoadLayered(globalPath, os.Getenv, projectPaths...)
}

// LoadFromOS loads the layered config using real XDG paths and os.Getenv.
// Parse errors are logged to stderr and the file is skipped.
func LoadFromOS(configDir, cwd string) CellConfig {
	c, err := LoadFromOSWithDirs(configDir, cwd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v — config ignored\n", err)
	}
	return c
}

// Known stack names (must match nixhome/stacks/*.nix without devcell- prefix).
// `core` is the smallest stack — just home-manager + one tiny package — and
// is what the cache-roundtrip test fixture builds against to validate the
// nix-store cache pipeline without the runtime cost of `base`.
// `dev` is the Modules 2.0 seed (CELL-63): base + scraping + infra (~3 GB).
var knownStacks = []string{"core", "base", "dev", "go", "node", "python", "fullstack", "electronics", "ultimate", "bbb"}

// ValidateStack checks that stack is a known stack name. Empty is valid (defaults to ultimate).
func ValidateStack(stack string) error {
	if stack == "" {
		return nil
	}
	for _, s := range knownStacks {
		if s == stack {
			return nil
		}
	}
	sorted := make([]string, len(knownStacks))
	copy(sorted, knownStacks)
	sort.Strings(sorted)
	return fmt.Errorf("unknown stack %q; available stacks: %s", stack, strings.Join(sorted, ", "))
}

// ValidateWireguard checks that every enabled [[wireguard]] entry has a
// non-empty name, config, valid WireGuard syntax, at least one peer with a
// valid PublicKey, and an interface Address. An inline PresharedKey, when
// present, must be a valid 32-byte base64 key, and all peers must share the
// same one: at runtime a single WG_PRESHARED_KEY is applied to every peer.
func ValidateWireguard(c CellConfig) error {
	for i, entry := range c.Wireguard {
		if !entry.Enabled {
			continue
		}
		if strings.TrimSpace(entry.Name) == "" {
			return fmt.Errorf("wireguard[%d]: name is required when enabled", i)
		}
		if strings.TrimSpace(entry.Config) == "" {
			return fmt.Errorf("wireguard[%d] %q: config is required when enabled", i, entry.Name)
		}
		parsed, err := wg.ParseConfig(strings.NewReader(entry.Config))
		if err != nil {
			return fmt.Errorf("wireguard[%d] %q: %w", i, entry.Name, err)
		}
		if len(parsed.Address) == 0 {
			return fmt.Errorf("wireguard[%d] %q: [Interface] Address is required", i, entry.Name)
		}
		if len(parsed.Peers) == 0 {
			return fmt.Errorf("wireguard[%d] %q: at least one [Peer] is required", i, entry.Name)
		}
		inlinePSK := ""
		for j, peer := range parsed.Peers {
			if peer.PublicKey == "" {
				return fmt.Errorf("wireguard[%d] %q: peer[%d] PublicKey is required", i, entry.Name, j)
			}
			keyBytes, err := base64.StdEncoding.DecodeString(peer.PublicKey)
			if err != nil || len(keyBytes) != 32 {
				return fmt.Errorf("wireguard[%d] %q: peer[%d] PublicKey is not a valid 32-byte base64 key", i, entry.Name, j)
			}
			if peer.PresharedKey != "" {
				pskBytes, err := base64.StdEncoding.DecodeString(peer.PresharedKey)
				if err != nil || len(pskBytes) != 32 {
					return fmt.Errorf("wireguard[%d] %q: peer[%d] PresharedKey is not a valid 32-byte base64 key", i, entry.Name, j)
				}
				if inlinePSK != "" && inlinePSK != peer.PresharedKey {
					return fmt.Errorf("wireguard[%d] %q: peers carry different PresharedKey values; WG_PRESHARED_KEY is a single secret applied to every peer, so all peers must share one PSK", i, entry.Name)
				}
				inlinePSK = peer.PresharedKey
			}
		}
	}
	return nil
}

// mergeNetwork implements intersection merge for [network.proxy].
func mergeNetwork(global, project NetworkSection) NetworkSection {
	g := global.Proxy
	p := project.Proxy
	var out NetworkProxySection

	// enabled: OR (project cannot disable)
	if g.ResolvedEnabled() || p.ResolvedEnabled() {
		b := true
		out.Enabled = &b
	}

	// mode: "allow" wins if either uses it (stricter default verdict)
	if g.ResolvedMode() == "allow" || p.ResolvedMode() == "allow" {
		out.Mode = "allow"
	} else {
		out.Mode = "block"
	}

	// block: union (only grows)
	out.Block = unionDedupStrings(g.Block, p.Block)

	// presets: union (only grows)
	out.Presets = unionDedupStrings(g.Presets, p.Presets)

	// allow: both layers contribute, block carves holes
	out.Allow = unionDedupStrings(g.Allow, p.Allow)

	// allow_host_network: AND (either layer can forbid)
	gAHN := g.ResolvedAllowHostNetwork()
	pAHN := p.ResolvedAllowHostNetwork()
	ahn := gAHN && pAHN
	// Only set when at least one layer explicitly configured it
	if g.AllowHostNetwork != nil || p.AllowHostNetwork != nil {
		out.AllowHostNetwork = &ahn
	}

	// log: OR (either can enable)
	if g.Log != nil || p.Log != nil {
		l := g.ResolvedLog() || p.ResolvedLog()
		out.Log = &l
	}

	// image: global wins (project cannot override the trusted proxy image)
	if g.Image != "" {
		out.Image = g.Image
	} else {
		out.Image = p.Image
	}

	return NetworkSection{Proxy: out}
}

// ValidateNetworkProxy checks [network.proxy] config for errors.
func ValidateNetworkProxy(c CellConfig) error {
	p := c.Network.Proxy
	if !p.ResolvedEnabled() {
		return nil
	}
	if m := p.Mode; m != "" && m != "allow" && m != "block" {
		return fmt.Errorf("[network.proxy] mode %q is not valid; use \"allow\" or \"block\"", m)
	}
	for _, name := range p.Presets {
		if _, ok := Presets[name]; !ok {
			return fmt.Errorf("[network.proxy] unknown preset %q (known: %s)", name, knownPresetNames())
		}
	}
	if WireguardEnabled(c) {
		return fmt.Errorf("[network.proxy] cannot be enabled with [[wireguard]]: WireGuard needs an external route; disable the proxy or remove the tunnel (or use --force-insecure-network)")
	}
	return nil
}

// NetworkProxyEnabled reports whether the network proxy is enabled in the
// merged config. Either layer setting enabled = true is enough.
func NetworkProxyEnabled(c CellConfig) bool {
	return c.Network.Proxy.ResolvedEnabled()
}

// StealthEnabled reports whether stealth mode is enabled in the merged config.
func StealthEnabled(c CellConfig) bool {
	return c.Stealth.ResolvedEnabled()
}

// PostgresEnabled reports whether PostgreSQL is enabled, either via [services]
// postgres = true or the "postgresql" module in [cell] modules.
func PostgresEnabled(c CellConfig) bool {
	if c.Services.ResolvedPostgres() {
		return true
	}
	for _, m := range c.Cell.Modules {
		if m == "postgresql" {
			return true
		}
	}
	return false
}

// MySQLEnabled reports whether MySQL is enabled, either via [services]
// mysql = true or the "mysql" module in [cell] modules.
func MySQLEnabled(c CellConfig) bool {
	if c.Services.ResolvedMySQL() {
		return true
	}
	for _, m := range c.Cell.Modules {
		if m == "mysql" {
			return true
		}
	}
	return false
}

// WireguardEnabled reports whether any [[wireguard]] entry is enabled.
func WireguardEnabled(c CellConfig) bool {
	for _, wg := range c.Wireguard {
		if wg.Enabled {
			return true
		}
	}
	return false
}

func atoiOr(s string, fallback int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return fallback
	}
	return n
}
