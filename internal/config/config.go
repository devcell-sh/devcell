// Package config resolves runtime variables from the environment and working directory into a cell identity.
package config

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const DefaultWorkspaceName = "devcell"

// Config holds all runtime variables resolved from environment and cwd.
type Config struct {
	CellID        string
	CellName      string
	ProjectName   string
	WorkspaceName string
	WorkspaceHome string
	ConfigDir     string
	BuildDir      string // build context dir: .devcell/ when project config exists, else ConfigDir
	ImageTag      string
	Image         string
	ContainerName string
	Hostname      string
	PortPrefix    string
	VNCPort       string
	RDPPort       string
	BaseDir       string
	HostBaseDir   string // host-side override for bind mounts; when set, mounts use this as the source while container paths still derive from BaseDir
	HostUser      string
	HostUID       int // host user's numeric UID, passed to container for bind-mount parity
	HostGID       int // host user's numeric GID, passed to container for bind-mount parity
	HostHome      string
	LocalMode     bool // DEVCELL_LOCAL_MODE=true — always rebuild image on run
}

// Load resolves all config fields from cwd and an environment lookup function.
// Pure — no os.* calls inside.
func Load(cwd string, getenv func(string) string) Config {
	cellID := resolveCellID(getenv)
	workspaceName := ResolveWorkspaceName(getenv)
	portPrefix := resolvePortPrefix(getenv, cellID)
	cellName := filepath.Base(cwd) + "-" + cellID
	home := getenv("HOME")
	imageTag := "v0.0.0-ultimate"

	if tag := getenv("IMAGE_TAG"); tag != "" {
		imageTag = tag
	}

	configDir := ResolveConfigDir(getenv)
	return Config{
		CellID:        cellID,
		CellName:      cellName,
		ProjectName:   filepath.Base(cwd),
		WorkspaceName: workspaceName,
		WorkspaceHome: home + "/.devcell/" + workspaceName,
		ConfigDir:     configDir,
		BuildDir:      configDir,
		ImageTag:      imageTag,
		Image:         "ghcr.io/devcell-sh/devcell:" + imageTag,
		ContainerName: "devcell-" + cellName,
		Hostname:      "devcell-" + cellName,
		PortPrefix:    portPrefix,
		VNCPort:       ClampPort(portPrefix + "50"),
		RDPPort:       ClampPort(portPrefix + "89"),
		BaseDir:       cwd,
		HostUser:      getenv("USER"),
		HostHome:      home,
		LocalMode:     getenv("DEVCELL_LOCAL_MODE") == "true",
	}
}

// LoadFromOS resolves config using the real OS environment and working directory.
func LoadFromOS() (Config, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return Config{}, fmt.Errorf("getwd: %w", err)
	}
	if override := os.Getenv("DEVCELL_PROJECT_DIR"); override != "" {
		cwd = override
	}
	c := Load(cwd, os.Getenv)
	c.HostUID = os.Getuid()
	c.HostGID = os.Getgid()
	_, err1 := os.Stat(filepath.Join(cwd, "devcell.toml"))
	_, err2 := os.Stat(filepath.Join(cwd, ".devcell.toml"))
	c.BuildDir = ResolveBuildDir(cwd, c.ConfigDir, err1 == nil || err2 == nil)
	return c, nil
}

// ResolveBuildDir returns the build context directory.
// When projectConfigExists is true, returns cwd/.devcell (project-local).
// Otherwise falls back to configDir (global).
func ResolveBuildDir(cwd, configDir string, projectConfigExists bool) string {
	if projectConfigExists {
		return filepath.Join(cwd, ".devcell")
	}
	return configDir
}

// resolveCellID derives the per-pane id that seeds the VNC/RDP port prefix.
// Priority: DEVCELL_CELL_ID, then DEVCELL_BUNK (deprecated), then the active
// terminal multiplexer's pane id, then "0". tmux is checked before zellij so
// a tmux pane nested inside zellij still keys off its real pane.
//   - tmux:   TMUX_PANE="%5"        → "5"
//   - zellij: ZELLIJ=0, ZELLIJ_PANE_ID="5" → "5"
func resolveCellID(getenv func(string) string) string {
	if v := getenv("DEVCELL_CELL_ID"); v != "" {
		return v
	}
	if v := getenv("DEVCELL_BUNK"); v != "" {
		return v
	}
	if pane := getenv("TMUX_PANE"); pane != "" {
		return strings.TrimPrefix(pane, "%")
	}
	// ZELLIJ is set (to "0") only inside a zellij session; guard on it so a
	// stray ZELLIJ_PANE_ID can't hijack the fallback.
	if getenv("ZELLIJ") != "" {
		if pane := getenv("ZELLIJ_PANE_ID"); pane != "" {
			return pane
		}
	}
	return "0"
}

// ResolveWorkspaceName resolves the workspace name (persistent grouping):
// DEVCELL_WORKSPACE, then DEVCELL_CELL_NAME (deprecated), then TMUX_SESSION_NAME, then "main".
func ResolveWorkspaceName(getenv func(string) string) string {
	if s := getenv("DEVCELL_WORKSPACE"); s != "" {
		return s
	}
	if s := getenv("DEVCELL_CELL_NAME"); s != "" {
		return s
	}
	if s := getenv("TMUX_SESSION_NAME"); s != "" {
		return s
	}
	return DefaultWorkspaceName
}

// ProjectMountPath returns the container-side mount path for the project:
// /<workspaceName>/<hostPath>. With the default workspace ("devcell") this
// yields /devcell/<hostPath>.
func (c Config) ProjectMountPath() string {
	return "/" + c.WorkspaceName + c.BaseDir
}

// ResolvedHostBaseDir returns the host-side path for bind mounts.
// When HostBaseDir is set (e.g. solitary clone), that path is used as
// the mount source while container paths still derive from BaseDir.
func (c Config) ResolvedHostBaseDir() string {
	if c.HostBaseDir != "" {
		return c.HostBaseDir
	}
	return c.BaseDir
}

func resolvePortPrefix(getenv func(string) string, cellID string) string {
	return getenv("SESSION_PORT_PREFIX") + cellID
}

// ResolveConfigDir is the one implementation of the global config dir
// precedence: $XDG_CONFIG_HOME/devcell, then $HOME/.config/devcell.
func ResolveConfigDir(getenv func(string) string) string {
	if xdg := getenv("XDG_CONFIG_HOME"); xdg != "" {
		return xdg + "/devcell"
	}
	return getenv("HOME") + "/.config/devcell"
}

// EnsureBuildDir creates the build context directory if it doesn't exist.
func EnsureBuildDir(buildDir string) error {
	return os.MkdirAll(buildDir, 0755)
}

// ResolveAvailablePorts checks whether VNCPort and RDPPort are free and
// replaces them with nearby available ports when they are already bound.
func (c *Config) ResolveAvailablePorts() {
	// Gather docker-allocated host ports once: on Docker Desktop (linuxkit VM)
	// and native Linux with userland-proxy disabled, published ports never open
	// a host-side socket, so net.Listen alone can't see them (CELL-119).
	taken := DockerAllocatedPorts()
	c.VNCPort = ResolveAvailablePort(c.VNCPort, taken)
	c.RDPPort = ResolveAvailablePort(c.RDPPort, taken)
}

// DockerAllocatedPorts returns the set of host ports currently published by
// running docker containers. Degrades gracefully: any error (docker absent,
// daemon down) yields an empty set, falling back to net.Listen-only probing.
func DockerAllocatedPorts() map[int]struct{} {
	out, err := exec.Command("docker", "ps", "--format", "{{.Ports}}").Output()
	if err != nil {
		return map[int]struct{}{}
	}
	return parseDockerPublishedPorts(string(out))
}

// parseDockerPublishedPorts extracts host ports from `docker ps --format
// '{{.Ports}}'` output. Each container's mappings are comma-separated, e.g.
// "0.0.0.0:25689->3389/tcp, :::25689->3389/tcp". The host port is the number
// after the last ":" before "->" — which handles IPv4 (0.0.0.0:P), IPv6
// (:::P or [::]:P) alike. Mappings without a "->" (exposed-but-not-published)
// and non-numeric host ports (ranges) are skipped. Pure — no I/O.
func parseDockerPublishedPorts(psOutput string) map[int]struct{} {
	ports := map[int]struct{}{}
	for _, line := range strings.Split(psOutput, "\n") {
		for _, mapping := range strings.Split(line, ",") {
			mapping = strings.TrimSpace(mapping)
			arrow := strings.Index(mapping, "->")
			if arrow < 0 {
				continue
			}
			hostPart := mapping[:arrow]
			colon := strings.LastIndex(hostPart, ":")
			if colon < 0 {
				continue
			}
			p, err := strconv.Atoi(hostPart[colon+1:])
			if err != nil {
				continue
			}
			ports[p] = struct{}{}
		}
	}
	return ports
}

// resolveAvailablePort returns preferred if it's free, otherwise scans
// upward (up to 100 attempts) for the next available port.
//
// Privileged-range fix (2026-05-15): single-digit TMUX panes produce ports
// like 489/450 (pane "4" + "89"/"50"), which are below 1024 — the kernel
// only lets root bind there. `net.Listen` from a user-mode `cell` fails
// with EACCES, and `isPortAvailable` can't distinguish that from EADDRINUSE
// → every candidate looks "unavailable" → fallback to the conflicting port.
// Bump <1024 to ≥1024 BEFORE the scan so dockerd's bind actually succeeds
// (dockerd is root but the host already has the port allocated to another
// container, which is the real collision we need to detect).
func ResolveAvailablePort(preferred string, taken map[int]struct{}) string {
	port, err := strconv.Atoi(preferred)
	if err != nil {
		return preferred
	}
	// Hoist privileged ports into the user range. +10000 keeps the
	// last-3-digits-by-pane intuition while moving above the wall.
	if port < 1024 {
		port += 10000
	}
	for i := 0; i < 100; i++ {
		candidate := port + i
		if candidate > 65535 {
			break
		}
		// A candidate is unavailable if docker already published it (taken)
		// OR the kernel won't let us bind it. The taken check catches the
		// Docker Desktop case where the port has no host socket (CELL-119).
		if _, used := taken[candidate]; used {
			continue
		}
		if isPortAvailable(candidate) {
			return strconv.Itoa(candidate)
		}
	}
	return strconv.Itoa(port)
}

// ClampPort ensures a port string represents a valid TCP port (1024–65535).
// If the value exceeds 65535, it subtracts 65535 repeatedly until it fits,
// then floors at 1024 to stay out of the privileged range.
// Pure arithmetic — no I/O. Port availability is handled by ResolveAvailablePorts.
func ClampPort(s string) string {
	p, err := strconv.Atoi(s)
	if err != nil || p <= 65535 {
		return s
	}
	for p > 65535 {
		p -= 65535
	}
	if p < 1024 {
		p += 1024
	}
	return strconv.Itoa(p)
}

// ResolveForwardEntry normalises a [ports].forward entry into "host:container".
//
// Supported forms:
//
//	"3000"       → "3000:3000"         (same port, both sides)
//	"8080:3000"  → "8080:3000"         (explicit, unchanged)
//	"8080:"      → "<free>:8080"       (auto-resolve host port near 8080)
//	"8080:/udp"  → "<free>:8080/udp"   (protocol preserved on container side)
//
// The trailing-colon form uses ResolveAvailablePort to find a bindable host
// port starting from the preferred value, skipping docker-allocated ports in
// taken. A nil taken set skips the docker check.
func ResolveForwardEntry(entry string, taken map[int]struct{}) string {
	if taken == nil {
		taken = map[int]struct{}{}
	}

	colonIdx := strings.IndexByte(entry, ':')
	if colonIdx < 0 {
		// "3000" or "3000/udp" → host=number, container=entry
		num := entry
		if slashIdx := strings.IndexByte(num, '/'); slashIdx != -1 {
			num = num[:slashIdx]
		}
		return num + ":" + entry
	}

	hostPart := entry[:colonIdx]
	containerPart := entry[colonIdx+1:]

	// "8080:3000" → explicit, no resolution needed
	if containerPart != "" && !strings.HasPrefix(containerPart, "/") {
		return entry
	}

	// "8080:" or "8080:/udp" → auto-resolve host, container = hostPart + protocol
	protocol := ""
	if strings.HasPrefix(containerPart, "/") {
		protocol = containerPart // e.g. "/udp"
	}
	resolved := ResolveAvailablePort(hostPart, taken)
	return resolved + ":" + hostPart + protocol
}

// isPortAvailable reports whether a TCP port can be bound on all interfaces.
func isPortAvailable(port int) bool {
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}
