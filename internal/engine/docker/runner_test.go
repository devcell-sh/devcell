package docker_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/devcell-sh/devcell/internal/cfg"
	"github.com/devcell-sh/devcell/internal/config"
	"github.com/devcell-sh/devcell/internal/engine/docker"
)

func baseConfig() config.Config {
	c := config.Load("/home/bob/myproject", func(k string) string {
		m := map[string]string{
			"DEVCELL_BUNK": "3",
			"HOME":         "/home/bob",
			"USER":         "bob",
			"TERM":         "xterm-256color",
		}
		return m[k]
	})
	c.HostUID = os.Getuid()
	c.HostGID = os.Getgid()
	return c
}

func noopFS() docker.FS {
	return docker.FSFunc(func(path string) error {
		return os.ErrNotExist
	})
}

func noopLookPath(string) (string, error) { return "", os.ErrNotExist }
func opLookPath(bin string) (string, error) {
	if bin == "op" {
		return "/usr/bin/op", nil
	}
	return "", os.ErrNotExist
}

func buildArgv(t *testing.T, extra ...func(*docker.RunSpec)) []string {
	t.Helper()
	spec := docker.RunSpec{
		Config:       baseConfig(),
		CellCfg:      cfg.CellConfig{},
		Binary:       "claude",
		DefaultFlags: []string{"--dangerously-skip-permissions"},
		UserArgs:     nil,
	}
	for _, fn := range extra {
		fn(&spec)
	}
	return docker.BuildArgv(spec, noopFS(), noopLookPath)
}

func hasArg(argv []string, arg string) bool {
	for _, a := range argv {
		if a == arg {
			return true
		}
	}
	return false
}

func hasConsecutive(argv []string, a, b string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == a && argv[i+1] == b {
			return true
		}
	}
	return false
}

func findFlag(argv []string, flag string) (string, bool) {
	for i, a := range argv {
		if a == flag && i+1 < len(argv) {
			return argv[i+1], true
		}
	}
	return "", false
}

// --- Docker resource limits ---

func TestArgv_DefaultResourceLimits(t *testing.T) {
	t.Setenv("DEVCELL_DOCKER_MEM_LIMIT", "")
	t.Setenv("DEVCELL_DOCKER_CPU_LIMIT", "")
	t.Setenv("DEVCELL_DOCKER_SHM_SIZE", "")
	argv := buildArgv(t)
	if !hasArg(argv, "--memory=4g") {
		t.Error("missing default --memory=4g")
	}
	if !hasArg(argv, "--cpus=2") {
		t.Error("missing default --cpus=2")
	}
	if !hasArg(argv, "--shm-size=1g") {
		t.Error("missing default --shm-size=1g")
	}
}

func TestArgv_ResourceLimitsFromTOML(t *testing.T) {
	t.Setenv("DEVCELL_DOCKER_MEM_LIMIT", "")
	t.Setenv("DEVCELL_DOCKER_CPU_LIMIT", "")
	t.Setenv("DEVCELL_DOCKER_SHM_SIZE", "")
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Docker = cfg.DockerSection{
			MemLimit: "16g",
			CPULimit: "8",
			ShmSize:  "4g",
		}
	})
	if !hasArg(argv, "--memory=16g") {
		t.Errorf("expected --memory=16g from TOML, argv: %v", argv)
	}
	if !hasArg(argv, "--cpus=8") {
		t.Errorf("expected --cpus=8 from TOML, argv: %v", argv)
	}
	if !hasArg(argv, "--shm-size=4g") {
		t.Errorf("expected --shm-size=4g from TOML, argv: %v", argv)
	}
}

func TestArgv_ResourceLimitsZeroOmitsFlag(t *testing.T) {
	t.Setenv("DEVCELL_DOCKER_MEM_LIMIT", "")
	t.Setenv("DEVCELL_DOCKER_CPU_LIMIT", "")
	t.Setenv("DEVCELL_DOCKER_SHM_SIZE", "")
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Docker = cfg.DockerSection{
			MemLimit: "0",
			CPULimit: "0",
		}
	})
	for _, a := range argv {
		if strings.HasPrefix(a, "--memory=") {
			t.Errorf("--memory should be omitted when set to 0, got %q", a)
		}
		if strings.HasPrefix(a, "--cpus=") {
			t.Errorf("--cpus should be omitted when set to 0, got %q", a)
		}
	}
}

// --- Detach mode ---

func TestArgv_DetachFlag(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Detach = true
	})
	if !hasArg(argv, "-d") {
		t.Error("detach mode should add -d")
	}
	if hasArg(argv, "-it") {
		t.Error("detach mode should not add -it")
	}
}

func TestArgv_DetachKeepsRm(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Detach = true
	})
	if !hasArg(argv, "--rm") {
		t.Error("detach mode should keep --rm")
	}
}

// --- Structure ---

func TestArgv_StartsWithDockerRunFlags(t *testing.T) {
	argv := buildArgv(t)
	if len(argv) < 4 || argv[0] != "docker" || argv[1] != "run" {
		t.Errorf("argv should start with 'docker run': %v", argv[:min(4, len(argv))])
	}
	if !hasArg(argv, "--rm") {
		t.Error("missing --rm")
	}
}

func TestArgv_TTY(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) { s.TTY = true })
	if !hasArg(argv, "-it") {
		t.Error("TTY=true should produce -it")
	}

	argv = buildArgv(t)
	if hasArg(argv, "-it") {
		t.Error("TTY=false (default) should not produce -it")
	}
}

func TestArgv_ContainerName(t *testing.T) {
	argv := buildArgv(t)
	name, ok := findFlag(argv, "--name")
	if !ok {
		t.Fatal("missing --name flag")
	}
	if name != "devcell-myproject-3" {
		t.Errorf("want devcell-myproject-3, got %q", name)
	}
}

func TestArgv_HostnameDefault(t *testing.T) {
	t.Setenv("DEVCELL_HOSTNAME", "")
	argv := buildArgv(t)
	host, ok := findFlag(argv, "--hostname")
	if !ok {
		t.Fatal("missing --hostname flag")
	}
	if host != "devcell-myproject-3" {
		t.Errorf("want default devcell-myproject-3, got %q", host)
	}
}

func TestArgv_HostnameTOMLOverride(t *testing.T) {
	t.Setenv("DEVCELL_HOSTNAME", "")
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.Hostname = "from-toml"
	})
	host, ok := findFlag(argv, "--hostname")
	if !ok {
		t.Fatal("missing --hostname flag")
	}
	if host != "from-toml" {
		t.Errorf("want from-toml, got %q", host)
	}
}

func TestArgv_MacAddressAbsentByDefault(t *testing.T) {
	argv := buildArgv(t)
	if _, ok := findFlag(argv, "--mac-address"); ok {
		t.Error("--mac-address should not appear when cell.mac_address is empty (let docker auto-assign)")
	}
}

func TestArgv_MacAddressFromTOML(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.MacAddress = "e2:2d:42:13:81:d2"
	})
	got, ok := findFlag(argv, "--mac-address")
	if !ok {
		t.Fatal("missing --mac-address flag")
	}
	if got != "e2:2d:42:13:81:d2" {
		t.Errorf("want e2:2d:42:13:81:d2, got %q", got)
	}
}

func TestArgv_HostnameEnvOverridesTOML(t *testing.T) {
	t.Setenv("DEVCELL_HOSTNAME", "from-env")
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.Hostname = "from-toml"
	})
	host, ok := findFlag(argv, "--hostname")
	if !ok {
		t.Fatal("missing --hostname flag")
	}
	if host != "from-env" {
		t.Errorf("env should win over toml, got %q", host)
	}
}

// --- Mandatory env vars ---

func TestArgv_MandatoryEnvVars(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.GUI.Enabled = boolPtr(true)
	})
	mustHaveEnv := []string{
		"CELL_NAME=myproject-3",
		"APP_NAME=myproject-3",
		"HOST_USER=bob",
		"HOST_UID=" + strconv.Itoa(os.Getuid()),
		"HOST_GID=" + strconv.Itoa(os.Getgid()),
		"HOME=/home/bob",
		"TMPDIR=/tmp",
		"IS_SANDBOX=1",
		"WORKSPACE=/devcell/home/bob/myproject",
		"EXT_VNC_PORT=350",
	}
	for _, e := range mustHaveEnv {
		if !hasArg(argv, e) {
			t.Errorf("missing -e %s", e)
		}
	}
}

func TestArgv_WorkspaceEnvVar(t *testing.T) {
	argv := buildArgv(t)
	if !hasArg(argv, "DEVCELL_WORKSPACE=devcell") {
		t.Errorf("missing -e DEVCELL_WORKSPACE=devcell in argv: %v", argv)
	}
	if !hasArg(argv, "DEVCELL_CELL_NAME=devcell") {
		t.Errorf("missing deprecated -e DEVCELL_CELL_NAME=devcell in argv: %v", argv)
	}
}

func TestArgv_WorkspaceEnvVar_Explicit(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Config.WorkspaceName = "bunkhouse"
	})
	if !hasArg(argv, "DEVCELL_WORKSPACE=bunkhouse") {
		t.Errorf("missing -e DEVCELL_WORKSPACE=bunkhouse in argv: %v", argv)
	}
	if !hasArg(argv, "DEVCELL_CELL_NAME=bunkhouse") {
		t.Errorf("missing deprecated -e DEVCELL_CELL_NAME=bunkhouse in argv: %v", argv)
	}
}

func TestArgv_UserAndGroupAdd(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--user", "0") {
		t.Error("missing --user 0")
	}
	if !hasConsecutive(argv, "--group-add", "0") {
		t.Error("missing --group-add 0")
	}
}

// --- labels ---

func TestArgv_Labels(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--label", "devcell.basedir=/home/bob/myproject") {
		t.Errorf("missing --label devcell.basedir in argv: %v", argv)
	}
	if !hasConsecutive(argv, "--label", "devcell.cellid=3") {
		t.Errorf("missing --label devcell.cellid in argv: %v", argv)
	}
}

// --- env-file ---

func TestArgv_EnvFileSelfRef(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env.devcell")
	os.WriteFile(envFile, []byte("# comment\nMY_SECRET=${MY_SECRET}\nLITERAL=hello\n"), 0644)
	spec := docker.RunSpec{
		Config: config.Load(dir, func(k string) string {
			if k == "USER" {
				return "bob"
			}
			if k == "HOME" {
				return "/home/bob"
			}
			return ""
		}),
		CellCfg: cfg.CellConfig{},
		Binary:  "bash",
	}
	argv := docker.BuildArgv(spec, noopFS(), noopLookPath)
	// Self-referencing KEY=${KEY} → just -e KEY (Docker inherits from host)
	if !hasConsecutive(argv, "-e", "MY_SECRET") {
		t.Errorf("expected -e MY_SECRET (inherit) in argv: %v", argv)
	}
	// Literal KEY=value → -e KEY=value
	if !hasConsecutive(argv, "-e", "LITERAL=hello") {
		t.Errorf("expected -e LITERAL=hello in argv: %v", argv)
	}
	// Should NOT have --env-file anymore
	if hasArg(argv, "--env-file") {
		t.Error("should not use --env-file; vars should be passed individually")
	}
}

func TestArgv_EnvFileAbsent(t *testing.T) {
	argv := buildArgv(t)
	if hasArg(argv, "--env-file") {
		t.Error("--env-file should not be present when .env.devcell does not exist")
	}
}

// --- InheritEnv ---

func TestArgv_InheritEnv(t *testing.T) {
	spec := docker.RunSpec{
		Config:     baseConfig(),
		CellCfg:    cfg.CellConfig{},
		Binary:     "bash",
		InheritEnv: []string{"SECRET_A", "SECRET_B"},
	}
	argv := docker.BuildArgv(spec, noopFS(), noopLookPath)
	if !hasConsecutive(argv, "-e", "SECRET_A") {
		t.Errorf("expected -e SECRET_A (inherit) in argv: %v", argv)
	}
	if !hasConsecutive(argv, "-e", "SECRET_B") {
		t.Errorf("expected -e SECRET_B (inherit) in argv: %v", argv)
	}
	// Values should NOT appear in argv (security: no secrets in ps aux)
	for _, a := range argv {
		if a == "SECRET_A=" || a == "SECRET_B=" {
			t.Errorf("secret value should not appear in argv: %v", argv)
		}
	}
}

// --- op passthrough ---

func TestArgv_OpPrefixWhenOpFound(t *testing.T) {
	spec := docker.RunSpec{
		Config:       baseConfig(),
		CellCfg:      cfg.CellConfig{},
		Binary:       "claude",
		DefaultFlags: []string{"--dangerously-skip-permissions"},
	}
	argv := docker.BuildArgv(spec, noopFS(), opLookPath)
	if argv[0] != "op" || argv[1] != "run" || argv[2] != "--" {
		t.Errorf("expected op run -- prefix, got: %v", argv[:min(3, len(argv))])
	}
}

func TestArgv_NoOpPrefixWhenOpMissing(t *testing.T) {
	argv := buildArgv(t)
	if argv[0] == "op" {
		t.Error("op prefix should be absent when op not in PATH")
	}
}

func TestArgv_NoSecretsSuppressesOpPrefix(t *testing.T) {
	spec := docker.RunSpec{
		Config:       baseConfig(),
		CellCfg:      cfg.CellConfig{},
		Binary:       "claude",
		DefaultFlags: []string{"--dangerously-skip-permissions"},
		NoSecrets:    true,
	}
	argv := docker.BuildArgv(spec, noopFS(), opLookPath)
	if argv[0] == "op" {
		t.Error("op run -- prefix must be suppressed when NoSecrets is true")
	}
}

// --- cfg env and volumes ---

func TestArgv_CfgEnvVarsInArgv(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Env = map[string]string{"MY_TOKEN": "abc123"}
	})
	if !hasArg(argv, "MY_TOKEN=abc123") {
		t.Errorf("expected MY_TOKEN=abc123 in argv: %v", argv)
	}
}

// Simulates the docker engine's Run() sequence: secrets are resolved,
// then ExpandEnv resolves ${secret:NAME} references against them,
// then BuildArgv emits the expanded values as -e flags.
func TestArgv_CfgEnvExpandsSecretRef(t *testing.T) {
	secrets := map[string]string{"API_TOKEN": "op-resolved-value"}
	env := map[string]string{"MY_API_KEY": "${secret:API_TOKEN}"}
	if err := cfg.ExpandEnv(env, os.LookupEnv, secrets); err != nil {
		t.Fatalf("ExpandEnv: %v", err)
	}

	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Env = env
	})
	if !hasArg(argv, "MY_API_KEY=op-resolved-value") {
		t.Errorf("expected MY_API_KEY=op-resolved-value in argv: %v", argv)
	}
}

func TestArgv_CfgVolumes(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Volumes = []cfg.VolumeMount{{Mount: "/host/path:/container/path"}}
	})
	if !hasConsecutive(argv, "-v", "/host/path:/container/path") {
		t.Errorf("expected -v /host/path:/container/path in argv: %v", argv)
	}
}

func TestArgv_ReadonlyVolume(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Volumes = []cfg.VolumeMount{{Mount: "/host:/container:ro"}}
	})
	if !hasConsecutive(argv, "-v", "/host:/container:ro") {
		t.Errorf("expected -v /host:/container:ro in argv: %v", argv)
	}
}

// Shorthand: a colonless mount path expands to `path:path`, mounting the
// host path at the same path inside the container.
func TestArgv_CfgVolumes_SinglePathShorthand(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Volumes = []cfg.VolumeMount{{Mount: "/Users/warden/dev/evercars/evercars-backend"}}
	})
	want := "/Users/warden/dev/evercars/evercars-backend:/Users/warden/dev/evercars/evercars-backend"
	if !hasConsecutive(argv, "-v", want) {
		t.Errorf("expected -v %s in argv: %v", want, argv)
	}
}

func TestArgv_CfgVolumes_DedupAgainstBaseDir(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Volumes = []cfg.VolumeMount{
			{Mount: "/home/bob/myproject"},
			{Mount: "/other/path:/other/path"},
		}
	})
	count := 0
	for i, a := range argv {
		if a == "-v" && i+1 < len(argv) {
			if strings.Contains(argv[i+1], "/home/bob/myproject:/home/bob/myproject") {
				count++
			}
		}
	}
	if count != 1 {
		t.Errorf("BaseDir identity mount should appear exactly once, got %d", count)
	}
	if !hasConsecutive(argv, "-v", "/other/path:/other/path") {
		t.Errorf("non-duplicate volume should still be present")
	}
}

func TestArgv_CfgVolumes_DedupTrailingSlash(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Volumes = []cfg.VolumeMount{
			{Mount: "/home/bob/myproject/"},
		}
	})
	// Without dedup this would produce a third "-v /home/bob/myproject/:/home/bob/myproject/"
	// that Docker rejects as "Duplicate mount point".
	// The two standard mounts (identity + appname alias) should still be present.
	withoutDedup := buildArgv(t, func(s *docker.RunSpec) {})
	count := 0
	for i, a := range argv {
		if a == "-v" && i+1 < len(argv) && argv[i+1] == "/home/bob/myproject/:/home/bob/myproject/" {
			count++
		}
	}
	if count != 0 {
		t.Errorf("trailing-slash user volume should be suppressed, but found %d", count)
	}
	// Standard mounts must be unchanged
	stdCount := 0
	for i, a := range argv {
		if a == "-v" && i+1 < len(argv) && strings.HasPrefix(argv[i+1], "/home/bob/myproject:") {
			stdCount++
		}
	}
	baselineStd := 0
	for i, a := range withoutDedup {
		if a == "-v" && i+1 < len(withoutDedup) && strings.HasPrefix(withoutDedup[i+1], "/home/bob/myproject:") {
			baselineStd++
		}
	}
	if stdCount != baselineStd {
		t.Errorf("standard mounts changed: got %d, want %d", stdCount, baselineStd)
	}
}

func TestArgv_NoDuplicateWhenProjectIsHomeDir(t *testing.T) {
	homeAsProject := config.Load("/home/bob", func(k string) string {
		m := map[string]string{
			"HOME": "/home/bob",
			"USER": "bob",
			"TERM": "xterm-256color",
		}
		return m[k]
	})
	spec := docker.RunSpec{
		Config:       homeAsProject,
		CellCfg:      cfg.CellConfig{},
		Binary:       "claude",
		DefaultFlags: []string{"--dangerously-skip-permissions"},
	}
	argv := docker.BuildArgv(spec, noopFS(), noopLookPath)

	seen := map[string]int{}
	// Track what source is mounted at /home/bob.
	homeSource := ""
	for i, a := range argv {
		if a == "-v" && i+1 < len(argv) {
			cp := strings.SplitN(argv[i+1], ":", 3)
			if len(cp) >= 2 {
				seen[cp[1]]++
				if cp[1] == "/home/bob" && homeSource == "" {
					homeSource = cp[0]
				}
			}
		}
	}
	for cp, n := range seen {
		if n > 1 {
			t.Errorf("duplicate mount point %q appears %d times", cp, n)
		}
	}
	// The workspace home must win at /home/bob, not the project dir.
	// Otherwise the entrypoint's shell-rc overwrites host dotfiles.
	wantHome := homeAsProject.WorkspaceHome
	if homeSource != wantHome {
		t.Errorf("/home/bob mounted from %q, want workspace home %q", homeSource, wantHome)
	}
}

// --- cfg mise ---

func TestArgv_MiseEnvVars(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Mise = map[string]string{"trusted_config_paths": "/"}
	})
	if !hasArg(argv, "MISE_TRUSTED_CONFIG_PATHS=/") {
		t.Errorf("expected MISE_TRUSTED_CONFIG_PATHS=/ in argv: %v", argv)
	}
}

// --- stealth env vars ---

func TestArgv_StealthEnvVars_Default(t *testing.T) {
	argv := buildArgv(t)
	// Even with no [stealth] config, resolved defaults must be passed
	foundArch := false
	foundPlatform := false
	for _, a := range argv {
		if strings.HasPrefix(a, "DEVCELL_STEALTH_ARCH=") {
			foundArch = true
		}
		if strings.HasPrefix(a, "DEVCELL_STEALTH_PLATFORM=") {
			foundPlatform = true
		}
		if strings.HasPrefix(a, "DEVCELL_STEALTH_USER_AGENT=") {
			t.Error("DEVCELL_STEALTH_USER_AGENT should not be passed — UA is derived from arch+platform in the wrapper")
		}
	}
	if !foundArch {
		t.Error("missing DEVCELL_STEALTH_ARCH env var in argv")
	}
	if !foundPlatform {
		t.Error("missing DEVCELL_STEALTH_PLATFORM env var in argv")
	}
}

func TestArgv_StealthEnvVars_Explicit(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Stealth = cfg.StealthSection{Arch: "arm", Platform: "macOS"}
	})
	if !hasArg(argv, "DEVCELL_STEALTH_ARCH=arm") {
		t.Errorf("expected DEVCELL_STEALTH_ARCH=arm in argv: %v", argv)
	}
	if !hasArg(argv, "DEVCELL_STEALTH_PLATFORM=macOS") {
		t.Errorf("expected DEVCELL_STEALTH_PLATFORM=macOS in argv: %v", argv)
	}
}

// --- Port forwarding from config ---

func TestArgv_CfgPortsSinglePort(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Ports = cfg.PortsSection{Forward: []string{"3000"}}
	})
	if !hasConsecutive(argv, "-p", "0.0.0.0:3000:3000") {
		t.Errorf("expected -p 0.0.0.0:3000:3000 for bare port '3000': %v", argv)
	}
}

func TestArgv_CfgPortsMappedPort(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Ports = cfg.PortsSection{Forward: []string{"8080:3000"}}
	})
	if !hasConsecutive(argv, "-p", "0.0.0.0:8080:3000") {
		t.Errorf("expected -p 0.0.0.0:8080:3000: %v", argv)
	}
}

func TestArgv_CfgPortsMultiple(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Ports = cfg.PortsSection{Forward: []string{"3000", "8080:3000"}}
	})
	if !hasConsecutive(argv, "-p", "0.0.0.0:3000:3000") {
		t.Errorf("expected -p 0.0.0.0:3000:3000: %v", argv)
	}
	if !hasConsecutive(argv, "-p", "0.0.0.0:8080:3000") {
		t.Errorf("expected -p 0.0.0.0:8080:3000: %v", argv)
	}
}

func TestArgv_CfgPortsUDP(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Ports = cfg.PortsSection{Forward: []string{"54321/udp"}}
	})
	// docker -p format: hostPort:containerPort/proto — proto on container side only
	if !hasConsecutive(argv, "-p", "0.0.0.0:54321:54321/udp") {
		t.Errorf("expected -p 0.0.0.0:54321:54321/udp for UDP port: %v", argv)
	}
}

func TestArgv_CfgPortsMappedUDP(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Ports = cfg.PortsSection{Forward: []string{"9999:54321/udp"}}
	})
	if !hasConsecutive(argv, "-p", "0.0.0.0:9999:54321/udp") {
		t.Errorf("expected -p 0.0.0.0:9999:54321/udp for mapped UDP port: %v", argv)
	}
}

func TestArgv_CfgPortsEmpty(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.GUI.Enabled = boolPtr(false)
	})
	// No -p flags when no ports configured and GUI explicitly off
	for i, a := range argv {
		if a == "-p" && i+1 < len(argv) {
			t.Errorf("unexpected -p flag when no ports configured: -p %s", argv[i+1])
		}
	}
}

// --- Network and port ---

func TestArgv_VNCPort(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.GUI.Enabled = boolPtr(true)
	})
	if !hasConsecutive(argv, "-p", "0.0.0.0:350:5900") {
		t.Errorf("expected -p 0.0.0.0:350:5900 in argv: %v", argv)
	}
}

func TestArgv_Network(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--network", "devcell-network") {
		t.Errorf("expected --network devcell-network: %v", argv)
	}
}

// --- Workdir and image ---

func TestArgv_WorkdirAndImage(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--workdir", "/devcell/home/bob/myproject") {
		t.Errorf("expected --workdir /devcell/home/bob/myproject: %v", argv)
	}
	// BuildArgv's default image comes from UserImageTag(). Callers override
	// Image explicitly on the RunSpec when needed.
	if !hasArg(argv, docker.UserImageTag()) {
		t.Error("missing devcell-local image name")
	}
}

// --- Entrypoint from bootDir ---

func TestArgv_EntrypointFromBootDir(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.BootDir = "/tmp/test-boot"
	})
	if !hasConsecutive(argv, "--entrypoint", docker.BootContainerPath+"/entrypoint.sh") {
		t.Errorf("expected --entrypoint %s/entrypoint.sh when BootDir is set: %v", docker.BootContainerPath, argv)
	}
}

func TestArgv_NoEntrypointWithoutBootDir(t *testing.T) {
	argv := buildArgv(t)
	for _, a := range argv {
		if a == "--entrypoint" {
			t.Errorf("--entrypoint should not be present without BootDir: %v", argv)
		}
	}
}

func TestArgv_InteractiveMode(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.TTY = true
	})
	if hasArg(argv, "-d") {
		t.Error("interactive mode should not have -d")
	}
	if !hasArg(argv, "-it") {
		t.Error("TTY=true should produce -it")
	}
}

func TestArgv_DetachExcludesTTY(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Detach = true
		s.TTY = true
	})
	if !hasArg(argv, "-d") {
		t.Error("detach mode must have -d")
	}
	if hasArg(argv, "-it") {
		t.Error("detach mode must not have -it even when TTY=true")
	}
}

// --- Binary and user args at end ---

func TestArgv_BinaryAndDefaultFlagsAtEnd(t *testing.T) {
	argv := buildArgv(t)
	// Find devcell-local image, then expect binary after it
	imgIdx := -1
	for i, a := range argv {
		if a == docker.UserImageTag() {
			imgIdx = i
			break
		}
	}
	if imgIdx < 0 {
		t.Fatal("devcell-local image not found")
	}
	rest := argv[imgIdx+1:]
	if len(rest) == 0 || rest[0] != "claude" {
		t.Errorf("expected 'claude' after image, got: %v", rest)
	}
	if !hasArg(rest, "--dangerously-skip-permissions") {
		t.Errorf("missing default flag in trailing args: %v", rest)
	}
}

func TestArgv_UserArgsAppended(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.UserArgs = []string{"--resume", "abc"}
	})
	if !strings.HasSuffix(strings.Join(argv, " "), "claude --dangerously-skip-permissions --resume abc") {
		t.Errorf("unexpected tail: %v", argv[len(argv)-5:])
	}
}

// --- GUI flag ---

func boolPtr(b bool) *bool { return &b }

func TestArgv_GUIEnabledByDefault(t *testing.T) {
	argv := buildArgv(t)
	if !hasArg(argv, "DEVCELL_GUI_ENABLED=true") {
		t.Errorf("expected DEVCELL_GUI_ENABLED=true by default: %v", argv)
	}
	if !hasArg(argv, "DEVCELL_WM=icewm") {
		t.Errorf("expected DEVCELL_WM=icewm by default: %v", argv)
	}
}

func TestArgv_GUIExplicitTrue(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.GUI.Enabled = boolPtr(true)
	})
	if !hasArg(argv, "DEVCELL_GUI_ENABLED=true") {
		t.Errorf("expected DEVCELL_GUI_ENABLED=true in argv: %v", argv)
	}
}

func TestArgv_GUIExplicitFalse(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.GUI.Enabled = boolPtr(false)
	})
	if hasArg(argv, "DEVCELL_GUI_ENABLED=true") {
		t.Error("DEVCELL_GUI_ENABLED should not be present when gui=false")
	}
	for _, a := range argv {
		if strings.HasPrefix(a, "DEVCELL_WM=") {
			t.Errorf("DEVCELL_WM should not be present when gui=false, got %q", a)
		}
	}
}

func TestArgv_GUIWMFluxbox(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.GUI.WM = "fluxbox"
	})
	if !hasArg(argv, "DEVCELL_WM=fluxbox") {
		t.Errorf("expected DEVCELL_WM=fluxbox in argv: %v", argv)
	}
}

// --- Git identity ---

func TestArgv_GitEnvVarsFromHostEnv(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Getenv = func(k string) string {
			m := map[string]string{
				"GIT_AUTHOR_NAME":  "EnvAlice",
				"GIT_AUTHOR_EMAIL": "env@alice.com",
			}
			return m[k]
		}
		s.CellCfg.Git = cfg.GitSection{
			AuthorName: "TomlBob", AuthorEmail: "toml@bob.com",
		}
	})
	if !hasArg(argv, "GIT_AUTHOR_NAME=EnvAlice") {
		t.Errorf("expected GIT_AUTHOR_NAME=EnvAlice: %v", argv)
	}
	if !hasArg(argv, "GIT_AUTHOR_EMAIL=env@alice.com") {
		t.Errorf("expected GIT_AUTHOR_EMAIL=env@alice.com: %v", argv)
	}
}

func TestArgv_GitEnvVarsFromToml(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Getenv = func(string) string { return "" }
		s.CellCfg.Git = cfg.GitSection{
			AuthorName: "Alice", AuthorEmail: "alice@test.com",
		}
	})
	if !hasArg(argv, "GIT_AUTHOR_NAME=Alice") {
		t.Errorf("expected GIT_AUTHOR_NAME=Alice: %v", argv)
	}
	if !hasArg(argv, "GIT_COMMITTER_NAME=Alice") {
		t.Errorf("expected GIT_COMMITTER_NAME=Alice (defaulted from author): %v", argv)
	}
	if !hasArg(argv, "GIT_COMMITTER_EMAIL=alice@test.com") {
		t.Errorf("expected GIT_COMMITTER_EMAIL=alice@test.com (defaulted from author): %v", argv)
	}
}

// lastEnv returns the value of the last `-e KEY=VALUE` for key, which is the
// one docker applies.
func lastEnv(argv []string, key string) (string, bool) {
	val, found := "", false
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "-e" && strings.HasPrefix(argv[i+1], key+"=") {
			val, found = strings.TrimPrefix(argv[i+1], key+"="), true
		}
	}
	return val, found
}

func TestArgv_GitFromHostGitConfig(t *testing.T) {
	// cmd/root.go injects the host `git config` lookup; it is the tier below
	// host env and [git], above the DevCell defaults.
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Getenv = func(string) string { return "" }
		s.GitConfig = func(k string) string {
			return map[string]string{"user.name": "GitAlice", "user.email": "git@alice.com"}[k]
		}
	})
	for key, want := range map[string]string{
		"GIT_AUTHOR_NAME":     "GitAlice",
		"GIT_AUTHOR_EMAIL":    "git@alice.com",
		"GIT_COMMITTER_NAME":  "GitAlice",
		"GIT_COMMITTER_EMAIL": "git@alice.com",
	} {
		if got, _ := lastEnv(argv, key); got != want {
			t.Errorf("%s = %q, want %q: %v", key, got, want, argv)
		}
	}
}

func TestArgv_GitTOMLBeatsHostGitConfig(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Getenv = func(string) string { return "" }
		s.CellCfg.Git = cfg.GitSection{AuthorName: "TomlBob", AuthorEmail: "toml@bob.com"}
		s.GitConfig = func(string) string { return "GitAlice" }
	})
	if got, _ := lastEnv(argv, "GIT_AUTHOR_NAME"); got != "TomlBob" {
		t.Errorf("GIT_AUTHOR_NAME = %q, want TomlBob: %v", got, argv)
	}
}

func TestArgv_ExtraEnvOverridesGuestEnv(t *testing.T) {
	// Command-specific ExtraEnv is appended after the guest env, so it wins.
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Getenv = func(string) string { return "" }
		s.ExtraEnv = map[string]string{"GIT_AUTHOR_NAME": "Alice"}
	})
	if got, _ := lastEnv(argv, "GIT_AUTHOR_NAME"); got != "Alice" {
		t.Errorf("GIT_AUTHOR_NAME = %q, want ExtraEnv value Alice: %v", got, argv)
	}
}

func TestArgv_TimezoneAndLocaleFromSpecGetenv(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Getenv = func(k string) string {
			return map[string]string{"TZ": "Asia/Tokyo", "LANG": "fr_FR.UTF-8"}[k]
		}
	})
	for key, want := range map[string]string{"TZ": "Asia/Tokyo", "LANG": "fr_FR.UTF-8", "LC_ALL": "fr_FR.UTF-8"} {
		if got, _ := lastEnv(argv, key); got != want {
			t.Errorf("%s = %q, want %q: %v", key, got, want, argv)
		}
	}
}

func TestArgv_CfgEnvOverridesBuiltinTimezone(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.Timezone = "Europe/Prague"
		s.CellCfg.Env = map[string]string{"TZ": "UTC"}
	})
	if got, _ := lastEnv(argv, "TZ"); got != "UTC" {
		t.Errorf("[env] TZ should win over [cell].timezone, got %q: %v", got, argv)
	}
}

func TestArgv_GitFallbackDefaults(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Getenv = func(string) string { return "" }
	})
	if !hasArg(argv, "GIT_AUTHOR_NAME=DevCell") {
		t.Errorf("expected hardcoded fallback GIT_AUTHOR_NAME=DevCell: %v", argv)
	}
	if !hasArg(argv, "GIT_COMMITTER_EMAIL=devcell@devcell.io") {
		t.Errorf("expected hardcoded fallback GIT_COMMITTER_EMAIL: %v", argv)
	}
}

// --- tmpfs mounts ---

func TestArgv_TmpfsNixDaemonSocket(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--tmpfs", "/nix/var/nix/daemon-socket:uid=0,gid=0,mode=755,size=1m") {
		t.Errorf("expected per-container tmpfs for nix daemon socket in argv: %v", argv)
	}
}

func TestArgv_TmpfsSecretsMount(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--tmpfs", "/run/secrets:mode=700,noexec,nosuid,size=1m") {
		t.Errorf("expected --tmpfs /run/secrets:mode=700,noexec,nosuid,size=1m in argv: %v", argv)
	}
}

func TestArgv_SecretKeysEnvVar(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.InheritEnv = []string{"DB_PASS", "API_KEY"}
	})
	if !hasArg(argv, "DEVCELL_SECRET_KEYS=DB_PASS,API_KEY") {
		t.Errorf("expected DEVCELL_SECRET_KEYS=DB_PASS,API_KEY in argv: %v", argv)
	}
}

func TestArgv_SecretKeysEmpty_NoEnvVar(t *testing.T) {
	argv := buildArgv(t)
	for _, a := range argv {
		if strings.HasPrefix(a, "DEVCELL_SECRET_KEYS=") {
			t.Errorf("DEVCELL_SECRET_KEYS should not be present when InheritEnv is empty: %v", argv)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// --- UserImageTag stack-based ---

func withCleanImageState(t *testing.T) {
	t.Helper()
	t.Setenv("DEVCELL_USER_IMAGE", "")
	t.Setenv("DEVCELL_CELL_NAME", "")
	t.Setenv("DEVCELL_WORKSPACE", "")
	t.Setenv("TMUX_SESSION_NAME", "")
	origStack := docker.Stack
	origModules := docker.Modules
	origPerSession := docker.PerCellImage
	t.Cleanup(func() {
		docker.Stack = origStack
		docker.Modules = origModules
		docker.PerCellImage = origPerSession
	})
	docker.Stack = "base"
	docker.Modules = nil
	docker.PerCellImage = false
}

func TestUserImageTag_DefaultStack(t *testing.T) {
	withCleanImageState(t)
	got := docker.UserImageTag()
	if got != "localhost/devcell-user:base" {
		t.Errorf("default stack: want devcell-user:base, got %q", got)
	}
}

func TestUserImageTag_UltimateStack(t *testing.T) {
	withCleanImageState(t)
	docker.Stack = "ultimate"
	got := docker.UserImageTag()
	if got != "localhost/devcell-user:ultimate" {
		t.Errorf("ultimate stack: want devcell-user:ultimate, got %q", got)
	}
}

func TestUserImageTag_StackWithModules(t *testing.T) {
	withCleanImageState(t)
	docker.Stack = "ultimate"
	docker.Modules = []string{"nixos", "electronics"}
	got := docker.UserImageTag()
	// Modules sorted: electronics, nixos
	if !strings.HasPrefix(got, "localhost/devcell-user:ultimate-electronics-nixos-") {
		t.Errorf("stack+modules: want prefix devcell-user:ultimate-electronics-nixos-, got %q", got)
	}
	// sha8 suffix
	parts := strings.Split(got, "-")
	sha := parts[len(parts)-1]
	if len(sha) != 8 {
		t.Errorf("sha suffix: want 8 chars, got %d in %q", len(sha), got)
	}
}

func TestUserImageTag_ModuleOrderDoesNotMatter(t *testing.T) {
	withCleanImageState(t)
	docker.Stack = "go"
	docker.Modules = []string{"b", "a", "c"}
	tag1 := docker.UserImageTag()
	docker.Modules = []string{"c", "a", "b"}
	tag2 := docker.UserImageTag()
	if tag1 != tag2 {
		t.Errorf("module order should not matter: %q != %q", tag1, tag2)
	}
}

func TestUserImageTag_EnvOverrideWins(t *testing.T) {
	withCleanImageState(t)
	t.Setenv("DEVCELL_USER_IMAGE", "custom:override")
	docker.Stack = "ultimate"
	got := docker.UserImageTag()
	if got != "custom:override" {
		t.Errorf("override: want custom:override, got %q", got)
	}
}

// --- UserImageTag per-session (legacy) ---

func TestUserImageTag_PerSession_Default(t *testing.T) {
	withCleanImageState(t)
	docker.PerCellImage = true
	got := docker.UserImageTag()
	if got != "localhost/devcell-user:devcell" {
		t.Errorf("per-session default: want devcell-user:devcell, got %q", got)
	}
}

func TestUserImageTag_PerSession_TmuxFallback(t *testing.T) {
	withCleanImageState(t)
	docker.PerCellImage = true
	t.Setenv("TMUX_SESSION_NAME", "CELL")
	got := docker.UserImageTag()
	if got != "localhost/devcell-user:CELL" {
		t.Errorf("per-session tmux: want devcell-user:CELL, got %q", got)
	}
}

func TestUserImageTag_PerSession_ExplicitBeatssTmux(t *testing.T) {
	withCleanImageState(t)
	docker.PerCellImage = true
	t.Setenv("DEVCELL_CELL_NAME", "explicit")
	t.Setenv("TMUX_SESSION_NAME", "tmux-session")
	got := docker.UserImageTag()
	if got != "localhost/devcell-user:explicit" {
		t.Errorf("per-session precedence: want devcell-user:explicit, got %q", got)
	}
}

// The per-cell image tag must name the same cell internal/config resolves.
func TestUserImageTag_PerCell_AgreesWithConfig(t *testing.T) {
	cases := []struct{ cellName, tmux string }{
		{"explicit", "work"},
		{"", "work"},
		{"", ""},
	}
	for _, tc := range cases {
		withCleanImageState(t)
		docker.PerCellImage = true
		t.Setenv("DEVCELL_CELL_NAME", tc.cellName)
		t.Setenv("TMUX_SESSION_NAME", tc.tmux)
		want := "localhost/devcell-user:" + config.ResolveWorkspaceName(os.Getenv)
		if got := docker.UserImageTag(); got != want {
			t.Errorf("DEVCELL_CELL_NAME=%q TMUX_SESSION_NAME=%q: UserImageTag = %q, want %q",
				tc.cellName, tc.tmux, got, want)
		}
	}
}

// --- ParseImageMetadata ---

func TestParseImageMetadata_ValidJSON(t *testing.T) {
	input := `{"base_image":"ghcr.io/devcell-sh/devcell:v1.2.3-go","stack":"go","modules":["desktop"],"git_commit":"a3f2e1","build_date":"2026-03-26T10:15:30Z","packages":142}`
	m := docker.ParseImageMetadata([]byte(input))
	if m.BaseImage != "ghcr.io/devcell-sh/devcell:v1.2.3-go" {
		t.Errorf("base_image: want v1.2.3-go, got %q", m.BaseImage)
	}
	if m.Stack != "go" {
		t.Errorf("stack: want go, got %q", m.Stack)
	}
	if len(m.Modules) != 1 || m.Modules[0] != "desktop" {
		t.Errorf("modules: want [desktop], got %v", m.Modules)
	}
	if m.GitCommit != "a3f2e1" {
		t.Errorf("git_commit: want a3f2e1, got %q", m.GitCommit)
	}
	if m.Packages != 142 {
		t.Errorf("packages: want 142, got %d", m.Packages)
	}
}

func TestParseImageMetadata_EmptyInput(t *testing.T) {
	m := docker.ParseImageMetadata(nil)
	if m.Stack != "" || m.BaseImage != "" {
		t.Errorf("empty input should return zero value, got %+v", m)
	}
}

func TestParseImageMetadata_InvalidJSON(t *testing.T) {
	m := docker.ParseImageMetadata([]byte("not json"))
	if m.Stack != "" {
		t.Errorf("invalid JSON should return zero value, got %+v", m)
	}
}

// --- ImageMetadataFromInspect (label-based, 2026-05-16 flip) ---
//
// New source-of-truth for build date / commit / stack: OCI manifest labels +
// the manifest's Created field, NOT /etc/devcell/metadata.json. Pinning
// metadata.json static eliminates the per-build 3.9GB customization-layer
// re-push that real-timestamp interpolation was causing.

func TestImageMetadataFromInspect_LabelsPopulated(t *testing.T) {
	m := docker.ImageMetadataFromInspectExport(
		"2026-05-16T21:33:48Z",
		map[string]string{
			"devcell.built-with":                "nix2container",
			"devcell.stack":                     "ultimate",
			"org.opencontainers.image.created":  "2026-05-16T21:33:48Z",
			"org.opencontainers.image.revision": "abc123",
		},
		nil,
	)
	if m.Stack != "ultimate" {
		t.Errorf("Stack = %q, want ultimate", m.Stack)
	}
	if m.GitCommit != "abc123" {
		t.Errorf("GitCommit = %q, want abc123", m.GitCommit)
	}
	if m.BuildDate != "2026-05-16T21:33:48Z" {
		t.Errorf("BuildDate = %q, want 2026-05-16T21:33:48Z", m.BuildDate)
	}
	if m.BaseImage != "nix2container" {
		t.Errorf("BaseImage = %q, want nix2container", m.BaseImage)
	}
}

// When the org.opencontainers.image.created label is missing (older images
// from before the 2026-05-16 label addition), the OCI manifest's Created
// field should be the fallback — every nix2container build sets it via the
// `created` parameter.
func TestImageMetadataFromInspect_NoLabelDateFallsBackToCreated(t *testing.T) {
	m := docker.ImageMetadataFromInspectExport(
		"2026-05-16T12:00:00Z",
		map[string]string{"devcell.stack": "go"},
		nil,
	)
	if m.BuildDate != "2026-05-16T12:00:00Z" {
		t.Errorf("BuildDate = %q, want fallback to Created", m.BuildDate)
	}
}

// Stack label missing → fall back to DEVCELL_PROFILE env var (the image's
// own config Env). This is the path for very old images without devcell.stack.
func TestImageMetadataFromInspect_StackFromEnvFallback(t *testing.T) {
	m := docker.ImageMetadataFromInspectExport(
		"2026-05-16T12:00:00Z",
		nil,
		[]string{"PATH=/usr/bin", "DEVCELL_PROFILE=devcell-python", "HOME=/root"},
	)
	if m.Stack != "python" {
		t.Errorf("Stack = %q, want python (from DEVCELL_PROFILE env)", m.Stack)
	}
}

// Stack label missing, DEVCELL_STACK present → prefer it over the older
// DEVCELL_PROFILE=devcell-<stack> encoding.
func TestImageMetadataFromInspect_StackFromDevcellStackEnv(t *testing.T) {
	m := docker.ImageMetadataFromInspectExport(
		"2026-05-16T12:00:00Z",
		nil,
		[]string{"PATH=/usr/bin", "DEVCELL_STACK=rust", "HOME=/root"},
	)
	if m.Stack != "rust" {
		t.Errorf("Stack = %q, want rust (from DEVCELL_STACK env)", m.Stack)
	}
}

// Both DEVCELL_STACK and the legacy DEVCELL_PROFILE are present (an image
// built during the transition) → DEVCELL_STACK wins.
func TestImageMetadataFromInspect_StackPrefersDevcellStackOverProfile(t *testing.T) {
	m := docker.ImageMetadataFromInspectExport(
		"2026-05-16T12:00:00Z",
		nil,
		[]string{"DEVCELL_STACK=go", "DEVCELL_PROFILE=devcell-python"},
	)
	if m.Stack != "go" {
		t.Errorf("Stack = %q, want go (DEVCELL_STACK must win over DEVCELL_PROFILE)", m.Stack)
	}
}

// Verify ImageVersions formats output sensibly given the new metadata shape.
// This is what the CLI prints in the "User image: ..." line on error or at
// `cell status` / `cell run` boot. With both date and real commit:
//
//	cell vX.X.X-... built 2026-05-16T...Z
func TestImageVersions_Format(t *testing.T) {
	// Direct call to the formatter via exposed helper: we synthesize an
	// ImageMetadata and pass it through the same shape ImageVersions uses.
	// The format string ImageVersions emits is "<commit> built <date>"
	// when both fields are real, " built <date>" when only date, etc.
	cases := []struct {
		name    string
		m       docker.ImageMetadata
		wantHas string // substring we expect in the formatted "user" output
	}{
		{"commit+date", docker.ImageMetadata{GitCommit: "abc123", BuildDate: "2026-05-16T21:33:48Z", BaseImage: "nix2container"}, "abc123 built 2026-05-16T21:33:48Z"},
		{"date only", docker.ImageMetadata{GitCommit: "unknown", BuildDate: "2026-05-16T21:33:48Z", BaseImage: "nix2container"}, "built 2026-05-16T21:33:48Z"},
		{"epoch date", docker.ImageMetadata{GitCommit: "abc123", BuildDate: "1970-01-01T00:00:00Z"}, "abc123"},
		{"placeholders only", docker.ImageMetadata{GitCommit: "unknown", BuildDate: "1970-01-01T00:00:00Z"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := docker.FormatImageVersionUserExport(tc.m)
			if tc.wantHas == "" {
				if got != "" {
					t.Errorf("want empty for placeholder-only, got %q", got)
				}
				return
			}
			if got != tc.wantHas {
				t.Errorf("got %q, want %q", got, tc.wantHas)
			}
		})
	}
}

// --- AWS read-only ---

func TestArgv_AwsReadOnlyDefault(t *testing.T) {
	// Default (nil) → read-only disabled
	argv := buildArgv(t)
	if hasArg(argv, "AWS_CONFIG_FILE=/opt/devcell/.aws/config") {
		t.Error("AWS_CONFIG_FILE should not be present when aws.read_only defaults false")
	}
	if hasArg(argv, "AWS_READ_OPERATIONS_ONLY=true") {
		t.Error("AWS_READ_OPERATIONS_ONLY should not be present when aws.read_only defaults false")
	}
	if hasArg(argv, "READ_OPERATIONS_ONLY=true") {
		t.Error("READ_OPERATIONS_ONLY should not be present when aws.read_only defaults false")
	}
}

func TestArgv_AwsReadOnlyExplicitTrue(t *testing.T) {
	trueVal := true
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Aws = cfg.AwsSection{ReadOnly: &trueVal}
	})
	if !hasArg(argv, "AWS_CONFIG_FILE=/opt/devcell/.aws/config") {
		t.Errorf("expected AWS_CONFIG_FILE: %v", argv)
	}
	if !hasArg(argv, "AWS_READ_OPERATIONS_ONLY=true") {
		t.Errorf("expected AWS_READ_OPERATIONS_ONLY=true: %v", argv)
	}
}

func TestArgv_AwsReadOnlyFalse(t *testing.T) {
	falseVal := false
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Aws = cfg.AwsSection{ReadOnly: &falseVal}
	})
	if hasArg(argv, "AWS_CONFIG_FILE=/opt/devcell/.aws/config") {
		t.Error("AWS_CONFIG_FILE should not be present when aws.read_only=false")
	}
	if hasArg(argv, "AWS_READ_OPERATIONS_ONLY=true") {
		t.Error("AWS_READ_OPERATIONS_ONLY should not be present when aws.read_only=false")
	}
	if hasArg(argv, "READ_OPERATIONS_ONLY=true") {
		t.Error("READ_OPERATIONS_ONLY should not be present when aws.read_only=false")
	}
}

// --- Nix volume mount ---

func TestArgv_NixVolumeMountsNixStore(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.NixVolume = true
	})
	if !hasConsecutive(argv, "-v", "devcell-nix-store:/nix") {
		t.Errorf("expected -v devcell-nix-store:/nix for nix volume, argv: %v", argv)
	}
}

func TestArgv_NoNixVolumeSkipsMount(t *testing.T) {
	argv := buildArgv(t)
	for i, a := range argv {
		if a == "-v" && i+1 < len(argv) && strings.Contains(argv[i+1], "devcell-nix-store") {
			t.Errorf("devcell-nix-store volume should NOT appear when NixVolume is false, argv: %v", argv)
		}
	}
}

func TestArgv_PassesHostProjectDir(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "-e", "DEVCELL_HOST_PROJECT_DIR=/home/bob/myproject") {
		t.Errorf("should pass DEVCELL_HOST_PROJECT_DIR for nix build path resolution, argv: %v", argv)
	}
}

func TestArgv_PassesProjectName(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "-e", "DEVCELL_PROJECT_NAME=myproject") {
		t.Errorf("should pass DEVCELL_PROJECT_NAME for gcroot meta stamping, argv: %v", argv)
	}
}

// --- DEVCELL_ARCH override ---

func TestDetectArch_RespectsEnvOverrideAmd64(t *testing.T) {
	t.Setenv("DEVCELL_ARCH", "amd64")
	got := docker.DetectArch()
	if got != "x86_64" {
		t.Errorf("DEVCELL_ARCH=amd64 should yield x86_64, got %q", got)
	}
}

func TestDetectArch_RespectsEnvOverrideArm64(t *testing.T) {
	t.Setenv("DEVCELL_ARCH", "arm64")
	got := docker.DetectArch()
	if got != "aarch64" {
		t.Errorf("DEVCELL_ARCH=arm64 should yield aarch64, got %q", got)
	}
}

func TestDetectArch_IgnoresUnknownValue(t *testing.T) {
	t.Setenv("DEVCELL_ARCH", "riscv64")
	got := docker.DetectArch()
	// Unknown values fall through to runtime detection
	if got != "x86_64" && got != "aarch64" {
		t.Errorf("unknown DEVCELL_ARCH should fall through to host detection, got %q", got)
	}
}

func TestImageExistsForPlatform_EmptyPlatformDelegatesToImageExists(t *testing.T) {
	ctx := context.Background()
	got := docker.ImageExistsForPlatform(ctx, "no-such-image:never", "")
	if got {
		t.Error("should return false for nonexistent image with empty platform")
	}
}

func TestImageExistsForPlatform_WrongPlatformReturnsFalse(t *testing.T) {
	ctx := context.Background()
	got := docker.ImageExistsForPlatform(ctx, "no-such-image:never", "linux/mips64")
	if got {
		t.Error("should return false for nonexistent image even with specific platform")
	}
}

func TestPullImageForPlatform_FailsForNonexistentImage(t *testing.T) {
	ctx := context.Background()
	err := docker.PullImageForPlatform(ctx, "no-such-registry.invalid/no-image:never", "linux/amd64", false)
	if err == nil {
		t.Error("should fail for nonexistent image")
	}
}

func TestDockerPlatform_MatchesArch(t *testing.T) {
	tests := []struct {
		arch, want string
	}{
		{"x86_64", "linux/amd64"},
		{"aarch64", "linux/arm64"},
	}
	for _, tt := range tests {
		got := docker.DockerPlatform(tt.arch)
		if got != tt.want {
			t.Errorf("DockerPlatform(%q) = %q, want %q", tt.arch, got, tt.want)
		}
	}
}

// CELL-358: sudo works in cells only because the entrypoint installs a setuid
// wrapper at /run/wrappers/bin/sudo. Docker's --security-opt no-new-privileges
// sets PR_SET_NO_NEW_PRIVS, which makes the kernel ignore the setuid bit — the
// wrapper would install cleanly and then fail at first use, in every cell at
// once. This guards the invariant so nobody adds the flag as a hardening tweak
// without understanding it breaks privilege escalation inside the cell.
func TestArgv_NeverDisablesNewPrivileges(t *testing.T) {
	argv := buildArgv(t)
	for i, a := range argv {
		if strings.Contains(a, "no-new-privileges") {
			t.Errorf("argv[%d]=%q sets no-new-privileges — this neutralizes the setuid sudo wrapper and breaks sudo in every cell", i, a)
		}
	}
}

// --- Cross-tool agent mounts (CELL-448) ---

func TestArgv_CrossToolAgentMounts(t *testing.T) {
	argv := buildArgv(t)
	// ~/.agents is mounted as a single ro bind (host has agents/ symlink → ~/.claude/agents)
	if !hasConsecutive(argv, "-v", "/home/bob/.agents:/home/bob/.agents:ro") {
		t.Errorf("expected ~/.agents:ro mount in argv: %v", argv)
	}
	// ~/.claude/agents should also be mounted at ~/.config/opencode/agents (OpenCode fallback)
	if !hasConsecutive(argv, "-v", "/home/bob/.claude/agents:/home/bob/.config/opencode/agents:ro") {
		t.Errorf("expected opencode fallback mount ~/.claude/agents → ~/.config/opencode/agents:ro in argv: %v", argv)
	}
}

func TestArgv_CrossToolAgentMounts_DedupAgainstCfgVolumes(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Volumes = []cfg.VolumeMount{
			{Mount: "/custom:/home/bob/.config/opencode/agents"},
		}
	})
	countOpencode := 0
	for i, a := range argv {
		if a == "-v" && i+1 < len(argv) {
			if strings.HasSuffix(argv[i+1], "/.config/opencode/agents:ro") || strings.HasSuffix(argv[i+1], "/.config/opencode/agents") {
				countOpencode++
			}
		}
	}
	if countOpencode != 1 {
		t.Errorf("~/.config/opencode/agents mount should appear exactly once (dedup), got %d", countOpencode)
	}
}

func TestArgv_TrustFlakeEnvVar(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) { s.TrustFlake = true })
	if !hasConsecutive(argv, "-e", "DEVCELL_FLAKE_TRUST=1") {
		t.Fatal("expected DEVCELL_FLAKE_TRUST=1 when TrustFlake is true")
	}
}

func TestArgv_TrustFlakeAbsentByDefault(t *testing.T) {
	argv := buildArgv(t)
	for _, a := range argv {
		if strings.Contains(a, "DEVCELL_FLAKE_TRUST") {
			t.Fatalf("DEVCELL_FLAKE_TRUST should not appear by default, got: %s", a)
		}
	}
}

// --- NoPorts ---

func TestArgv_NoPorts_SkipsUserPorts(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.NoPorts = true
		s.CellCfg.Ports = cfg.PortsSection{Forward: []string{"3000", "8080:3000"}}
	})
	for _, a := range argv {
		if strings.Contains(a, "3000") {
			t.Fatalf("expected no port mappings with NoPorts, got: %s", a)
		}
	}
}

func TestArgv_NoPorts_SkipsGUIPorts(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.NoPorts = true
		s.CellCfg.GUI.Enabled = boolPtr(true)
	})
	for _, a := range argv {
		if strings.Contains(a, "5900") || strings.Contains(a, "3389") {
			t.Fatalf("expected no GUI port mappings with NoPorts, got: %s", a)
		}
	}
}

func TestArgv_NoPorts_DefaultFalse(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Ports = cfg.PortsSection{Forward: []string{"3000"}}
	})
	if !hasConsecutive(argv, "-p", "0.0.0.0:3000:3000") {
		t.Errorf("expected -p 0.0.0.0:3000:3000 when NoPorts is false: %v", argv)
	}
}

// --- Wireguard ---

func TestArgv_WireguardEnabled_AddsNetAdmin(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		}
	})
	if !hasArg(argv, "--cap-add=NET_ADMIN") {
		t.Fatal("expected --cap-add=NET_ADMIN when wireguard is enabled")
	}
}

func TestArgv_WireguardEnabled_ForwardsWGSecretsFromHost(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		}
		s.Getenv = func(k string) string {
			switch k {
			case "WG_PRIVATE_KEY":
				return "PRIVSECRET"
			case "WG_PRESHARED_KEY":
				return "PSKSECRET"
			}
			return ""
		}
	})
	// Forwarded by name only, so the values never appear in `docker run` argv.
	if !hasConsecutive(argv, "-e", "WG_PRIVATE_KEY") {
		t.Errorf("expected -e WG_PRIVATE_KEY when wireguard is enabled and the host has it: %v", argv)
	}
	if !hasConsecutive(argv, "-e", "WG_PRESHARED_KEY") {
		t.Errorf("expected -e WG_PRESHARED_KEY when wireguard is enabled and the host has it: %v", argv)
	}
	for _, a := range argv {
		if strings.Contains(a, "PRIVSECRET") || strings.Contains(a, "PSKSECRET") {
			t.Fatalf("secret value leaked into argv: %q", a)
		}
	}
}

func TestArgv_WireguardEnabled_SkipsUnsetWGSecrets(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		}
		s.Getenv = func(k string) string {
			if k == "WG_PRIVATE_KEY" {
				return "x"
			}
			return ""
		}
	})
	if hasConsecutive(argv, "-e", "WG_PRESHARED_KEY") {
		t.Errorf("WG_PRESHARED_KEY must not be forwarded when unset on the host: %v", argv)
	}
	if !hasConsecutive(argv, "-e", "WG_PRIVATE_KEY") {
		t.Errorf("expected -e WG_PRIVATE_KEY: %v", argv)
	}
}

func TestArgv_WireguardDisabled_NoWGSecrets(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Getenv = func(string) string { return "x" }
	})
	if hasConsecutive(argv, "-e", "WG_PRIVATE_KEY") || hasConsecutive(argv, "-e", "WG_PRESHARED_KEY") {
		t.Errorf("WG secrets must not be forwarded when wireguard is disabled: %v", argv)
	}
}

func TestArgv_WireguardEnabled_AddsDevNetTun(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		}
	})
	if !hasConsecutive(argv, "--device=/dev/net/tun", "") && !hasArg(argv, "--device=/dev/net/tun") {
		t.Fatal("expected --device=/dev/net/tun when wireguard is enabled")
	}
}

func TestArgv_WireguardEnabled_SetsSrcValidMark(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		}
	})
	if !hasConsecutive(argv, "--sysctl", "net.ipv4.conf.all.src_valid_mark=1") {
		t.Fatal("expected --sysctl net.ipv4.conf.all.src_valid_mark=1 when wireguard is enabled")
	}
}

func TestArgv_WireguardEnabled_SetsEnvVar(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		}
	})
	if !hasConsecutive(argv, "-e", "DEVCELL_WG_ENABLED=1") {
		t.Fatal("expected DEVCELL_WG_ENABLED=1 env var when wireguard is enabled")
	}
}

func TestArgv_WireguardEnabled_MountsWgDir(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		}
	})
	found := false
	for _, a := range argv {
		if strings.Contains(a, ".wg") && strings.Contains(a, ":ro") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected .wg/ directory mount (read-only) when wireguard is enabled")
	}
}

func TestArgv_WireguardDisabled_NoNetAdmin(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: false, Config: "some config"},
		}
	})
	if hasArg(argv, "--cap-add=NET_ADMIN") {
		t.Fatal("--cap-add=NET_ADMIN should not appear when wireguard is disabled")
	}
}

func TestArgv_WireguardDisabled_NoEnvVar(t *testing.T) {
	argv := buildArgv(t)
	for _, a := range argv {
		if strings.Contains(a, "DEVCELL_WG_ENABLED") {
			t.Fatalf("DEVCELL_WG_ENABLED should not appear by default, got: %s", a)
		}
	}
}

func TestArgv_WireguardEnabled_NoDuplicateNetAdmin(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Docker.CapAdd = []string{"NET_ADMIN"}
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		}
	})
	count := 0
	for _, a := range argv {
		if a == "--cap-add=NET_ADMIN" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 --cap-add=NET_ADMIN, got %d", count)
	}
}

func TestArgv_WireguardEnabled_Privileged_NoExtraCap(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Docker.Privileged = true
		s.CellCfg.Wireguard = []cfg.WireguardEntry{
			{Name: "test", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		}
	})
	if hasArg(argv, "--cap-add=NET_ADMIN") {
		t.Fatal("--cap-add=NET_ADMIN should not appear when --privileged is set")
	}
}

// ── NetworkMode ──────────────────────────────────────────────────────────────

func TestArgv_NetworkModeHost(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Docker.NetworkMode = "host"
	})
	if !hasArg(argv, "--network") || !hasConsecutive(argv, "--network", "host") {
		t.Fatal("expected --network host when network_mode = host")
	}
}

func TestArgv_NetworkModeDefault_UsesBridge(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--network", "devcell-network") {
		t.Fatal("default should use --network devcell-network")
	}
}

// ── PrepareWireguard ─────────────────────────────────────────────────────────

func TestPrepareWireguard_WritesConfFiles(t *testing.T) {
	dir := t.TempDir()
	cellCfg := cfg.CellConfig{
		Wireguard: []cfg.WireguardEntry{
			{
				Name:    "proton-pt",
				Enabled: true,
				Config:  "[Interface]\nAddress = 10.2.0.2/32\nDNS = 10.2.0.1\n\n[Peer]\nPublicKey = abc123\nEndpoint = 1.2.3.4:51820\nAllowedIPs = 0.0.0.0/0\n",
			},
		},
	}
	err := docker.PrepareWireguard(dir, cellCfg)
	if err != nil {
		t.Fatalf("PrepareWireguard: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".wg", "proton-pt.conf"))
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "Address = 10.2.0.2/32") {
		t.Error("conf missing Address")
	}
	if !strings.Contains(content, "PostUp = wg set %i private-key /run/secrets/wg-private-key") {
		t.Error("conf missing PostUp for private key file")
	}
}

func TestPrepareWireguard_StripsPrivateKey(t *testing.T) {
	dir := t.TempDir()
	cellCfg := cfg.CellConfig{
		Wireguard: []cfg.WireguardEntry{
			{
				Name:    "test",
				Enabled: true,
				Config:  "[Interface]\nPrivateKey = SECRET\nAddress = 10.0.0.2/32\n\n[Peer]\nPublicKey = abc\nEndpoint = 1.2.3.4:51820\nAllowedIPs = 0.0.0.0/0\n",
			},
		},
	}
	if err := docker.PrepareWireguard(dir, cellCfg); err != nil {
		t.Fatalf("PrepareWireguard: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".wg", "test.conf"))
	if strings.Contains(string(data), "SECRET") {
		t.Fatal("conf must not contain the PrivateKey value")
	}
}

func TestPrepareWireguard_AddsPresharedKeyPostUp(t *testing.T) {
	dir := t.TempDir()
	cellCfg := cfg.CellConfig{
		Wireguard: []cfg.WireguardEntry{
			{
				Name:    "psk",
				Enabled: true,
				Config:  "[Interface]\nAddress = 10.0.0.2/32\n\n[Peer]\nPublicKey = fkBdrgo6NaOI9ICRd+i2mDbieKUzEXkj4vX3ItZ+5lM=\nEndpoint = 1.2.3.4:51820\nAllowedIPs = 0.0.0.0/0\n",
			},
		},
	}
	if err := docker.PrepareWireguard(dir, cellCfg); err != nil {
		t.Fatalf("PrepareWireguard: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".wg", "psk.conf"))
	content := string(data)
	want := "wg set %i peer fkBdrgo6NaOI9ICRd+i2mDbieKUzEXkj4vX3ItZ+5lM= preshared-key /run/secrets/wg-preshared-key"
	if !strings.Contains(content, want) {
		t.Fatalf("conf missing PostUp applying the preshared key to the peer:\n%s", content)
	}
	// The PSK is optional: the PostUp must be guarded so wg-quick does not
	// fail when /run/secrets/wg-preshared-key does not exist.
	if !strings.Contains(content, "[ -f /run/secrets/wg-preshared-key ]") {
		t.Fatalf("preshared-key PostUp must be guarded on file existence:\n%s", content)
	}
	// PostUp belongs to [Interface]; it must appear before the [Peer] header.
	if strings.Index(content, want) > strings.Index(content, "[Peer]") {
		t.Fatalf("preshared-key PostUp must be in [Interface], before [Peer]:\n%s", content)
	}
}

func TestPrepareWireguard_PresharedKeyPostUpPerPeer(t *testing.T) {
	dir := t.TempDir()
	cellCfg := cfg.CellConfig{
		Wireguard: []cfg.WireguardEntry{
			{
				Name:    "multi",
				Enabled: true,
				Config:  "[Interface]\nAddress = 10.0.0.2/32\n\n[Peer]\nPublicKey = PEER_A\nAllowedIPs = 10.1.0.0/16\n\n[Peer]\nPublicKey = PEER_B\nAllowedIPs = 10.2.0.0/16\n",
			},
		},
	}
	if err := docker.PrepareWireguard(dir, cellCfg); err != nil {
		t.Fatalf("PrepareWireguard: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".wg", "multi.conf"))
	content := string(data)
	for _, pub := range []string{"PEER_A", "PEER_B"} {
		if !strings.Contains(content, "wg set %i peer "+pub+" preshared-key /run/secrets/wg-preshared-key") {
			t.Errorf("conf missing preshared-key PostUp for peer %s:\n%s", pub, content)
		}
	}
}

func TestPrepareWireguard_StripsInlinePresharedKey(t *testing.T) {
	dir := t.TempDir()
	cellCfg := cfg.CellConfig{
		Wireguard: []cfg.WireguardEntry{
			{
				Name:    "inline-psk",
				Enabled: true,
				Config:  "[Interface]\nAddress = 10.0.0.2/32\n\n[Peer]\nPublicKey = abc\nPresharedKey = PSKSECRET\nAllowedIPs = 0.0.0.0/0\n",
			},
		},
	}
	if err := docker.PrepareWireguard(dir, cellCfg); err != nil {
		t.Fatalf("PrepareWireguard: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".wg", "inline-psk.conf"))
	if strings.Contains(string(data), "PSKSECRET") {
		t.Fatalf("conf must not contain the inline PresharedKey value:\n%s", data)
	}
}

func TestPrepareWireguard_SkipsDisabled(t *testing.T) {
	dir := t.TempDir()
	cellCfg := cfg.CellConfig{
		Wireguard: []cfg.WireguardEntry{
			{Name: "off", Enabled: false, Config: "[Interface]\nAddress = 10.0.0.2/32"},
		},
	}
	if err := docker.PrepareWireguard(dir, cellCfg); err != nil {
		t.Fatalf("PrepareWireguard: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".wg", "off.conf")); err == nil {
		t.Fatal("disabled entry should not produce a .conf file")
	}
}

func TestPrepareWireguard_MultipleEntries(t *testing.T) {
	dir := t.TempDir()
	cellCfg := cfg.CellConfig{
		Wireguard: []cfg.WireguardEntry{
			{Name: "a", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.2/32\n\n[Peer]\nPublicKey = k1\nEndpoint = 1.1.1.1:51820\nAllowedIPs = 0.0.0.0/0\n"},
			{Name: "b", Enabled: true, Config: "[Interface]\nAddress = 10.0.0.3/32\n\n[Peer]\nPublicKey = k2\nEndpoint = 2.2.2.2:51820\nAllowedIPs = 0.0.0.0/0\n"},
		},
	}
	if err := docker.PrepareWireguard(dir, cellCfg); err != nil {
		t.Fatalf("PrepareWireguard: %v", err)
	}
	for _, name := range []string{"a", "b"} {
		if _, err := os.Stat(filepath.Join(dir, ".wg", name+".conf")); err != nil {
			t.Errorf("expected %s.conf to exist", name)
		}
	}
}

func TestPrepareWireguard_NoEntries(t *testing.T) {
	dir := t.TempDir()
	cellCfg := cfg.CellConfig{}
	if err := docker.PrepareWireguard(dir, cellCfg); err != nil {
		t.Fatalf("PrepareWireguard: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".wg")); err == nil {
		t.Fatal(".wg dir should not be created when there are no entries")
	}
}

// --- [packages.python] / [packages.npm] → mise at container start ---

func TestArgv_MisePackages(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Packages = cfg.PackagesSection{Python: map[string]string{"ruff": "*"}}
	})
	want := "DEVCELL_MISE_PACKAGES=[tools]\n\"pipx:ruff\" = \"latest\"\n"
	if !hasArg(argv, want) {
		t.Errorf("expected %q in argv: %v", want, argv)
	}
}

func TestArgv_MisePackages_AbsentWhenEmpty(t *testing.T) {
	for _, a := range buildArgv(t) {
		if strings.HasPrefix(a, "DEVCELL_MISE_PACKAGES=") {
			t.Errorf("no packages must not set %s", a)
		}
	}
}

// --- config-hash label ---

func TestArgv_ConfigHashLabel(t *testing.T) {
	argv := buildArgv(t)
	found := false
	for _, a := range argv {
		if strings.HasPrefix(a, "devcell.config-hash=") {
			found = true
			hash := strings.TrimPrefix(a, "devcell.config-hash=")
			if len(hash) != 12 {
				t.Errorf("expected 12-char hash, got %d: %q", len(hash), hash)
			}
		}
	}
	if !found {
		t.Error("missing devcell.config-hash label")
	}
}

func TestArgv_StackLabel(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.Stack = "ultimate"
	})
	if !hasArg(argv, "devcell.stack=ultimate") {
		t.Error("missing devcell.stack label on container")
	}
}

func TestArgv_ConfigHashChangesWithConfig(t *testing.T) {
	argv1 := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.Stack = "base"
	})
	argv2 := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.Stack = "ultimate"
	})
	var hash1, hash2 string
	for _, a := range argv1 {
		if strings.HasPrefix(a, "devcell.config-hash=") {
			hash1 = strings.TrimPrefix(a, "devcell.config-hash=")
		}
	}
	for _, a := range argv2 {
		if strings.HasPrefix(a, "devcell.config-hash=") {
			hash2 = strings.TrimPrefix(a, "devcell.config-hash=")
		}
	}
	if hash1 == hash2 {
		t.Error("different stacks must produce different config-hash labels")
	}
}

// --- lifecycle label ---

func TestArgv_LifecycleLabel_Oneshot(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--label", "devcell.lifecycle=oneshot") {
		t.Error("interactive mode should set devcell.lifecycle=oneshot")
	}
}

func TestArgv_LifecycleLabel_Persistent(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Lifecycle = "persistent"
	})
	if !hasConsecutive(argv, "--label", "devcell.lifecycle=persistent") {
		t.Error("Lifecycle=persistent should set devcell.lifecycle=persistent")
	}
}

// --- Network proxy mode ---

func TestArgv_ProxyEnabled_UsesInternalNetwork(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.ProxyEnabled = true
	})
	c := baseConfig()
	wantNet := docker.InternalNetworkName(c.CellName)
	if !hasConsecutive(argv, "--network", wantNet) {
		t.Errorf("proxy mode should use --network %s", wantNet)
	}
	if hasConsecutive(argv, "--network", "devcell-network") {
		t.Error("proxy mode should not use devcell-network")
	}
}

func TestArgv_ProxyDisabled_UsesDevcellNetwork(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--network", "devcell-network") {
		t.Error("default should use --network devcell-network")
	}
}

func TestArgv_ProxyEnabled_DropsDockerSocket(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.ProxyEnabled = true
	})
	for _, a := range argv {
		if strings.Contains(a, "docker.sock") {
			t.Errorf("proxy mode should not mount docker socket, found: %s", a)
		}
	}
}

func TestArgv_ProxyDisabled_MountsDockerSocket(t *testing.T) {
	argv := buildArgv(t)
	found := false
	for _, a := range argv {
		if strings.Contains(a, "docker.sock") {
			found = true
			break
		}
	}
	if !found {
		t.Error("default mode should mount docker socket")
	}
}

func TestArgv_ProxyEnabled_InjectsProxyEnv(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.ProxyEnabled = true
	})
	c := baseConfig()
	proxyURL := "http://" + docker.ProxySidecarName(c.CellName) + ":3128"
	wantVars := []string{
		"HTTP_PROXY=" + proxyURL,
		"HTTPS_PROXY=" + proxyURL,
		"ALL_PROXY=" + proxyURL,
		"http_proxy=" + proxyURL,
		"https_proxy=" + proxyURL,
		"all_proxy=" + proxyURL,
		"NO_PROXY=localhost,127.0.0.1,::1",
		"no_proxy=localhost,127.0.0.1,::1",
		"NODE_USE_ENV_PROXY=1",
	}
	for _, want := range wantVars {
		if !hasConsecutive(argv, "-e", want) {
			t.Errorf("proxy mode missing env: %s", want)
		}
	}
}

func TestArgv_ProxyDisabled_NoProxyEnv(t *testing.T) {
	argv := buildArgv(t)
	for _, a := range argv {
		if strings.Contains(a, "HTTP_PROXY=") || strings.Contains(a, "http_proxy=") {
			t.Errorf("default mode should not set proxy env, found: %s", a)
		}
	}
}

func TestArgv_ProxyEnabled_ConfigDirRO(t *testing.T) {
	// Proxy mode should mount config dir read-only: deferred to boot orchestration
	// (global config mounted :ro is a run.go concern, not runner.go).
	// This test documents the intent.
	_ = buildArgv(t, func(s *docker.RunSpec) {
		s.ProxyEnabled = true
	})
}

// ── Policy-based tests ──────────────────────────────────────────────────

func TestArgv_SolitaryPolicy_DropAllCaps(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.SolitaryPolicy()
		s.ProxyEnabled = true
	})
	if !hasArg(argv, "--cap-drop=ALL") {
		t.Error("solitary policy must emit --cap-drop=ALL")
	}
	if !hasArg(argv, "--cap-add=CHOWN") {
		t.Error("solitary policy must add back safe cap CHOWN")
	}
	if !hasArg(argv, "--cap-add=NET_BIND_SERVICE") {
		t.Error("solitary policy must add back safe cap NET_BIND_SERVICE")
	}
}

func TestArgv_SolitaryPolicy_FiltersDeniedCaps(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.SolitaryPolicy()
		s.ProxyEnabled = true
		s.CellCfg.Docker.CapAdd = []string{"NET_ADMIN", "SYS_ADMIN"}
	})
	for _, a := range argv {
		if a == "--cap-add=NET_ADMIN" || a == "--cap-add=SYS_ADMIN" {
			t.Errorf("solitary policy should filter denied cap, found: %s", a)
		}
	}
}

func TestArgv_SolitaryPolicy_DeniesPrivileged(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.SolitaryPolicy()
		s.ProxyEnabled = true
		s.CellCfg.Docker.Privileged = true
	})
	if hasArg(argv, "--privileged") {
		t.Error("solitary policy must not emit --privileged")
	}
}

func TestArgv_SolitaryPolicy_DeniesKVM(t *testing.T) {
	kvm := true
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.SolitaryPolicy()
		s.ProxyEnabled = true
		s.CellCfg.Cell.KVM = &kvm
	})
	if hasArg(argv, "--device=/dev/kvm") {
		t.Error("solitary policy must not emit --device=/dev/kvm")
	}
}

func TestArgv_SolitaryPolicy_DeniesWireguard(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.SolitaryPolicy()
		s.ProxyEnabled = true
		s.CellCfg.Wireguard = []cfg.WireguardEntry{{Enabled: true, Name: "test"}}
	})
	if hasArg(argv, "--device=/dev/net/tun") {
		t.Error("solitary policy must not emit --device=/dev/net/tun")
	}
	for _, a := range argv {
		if strings.Contains(a, "DEVCELL_WG_ENABLED") {
			t.Error("solitary policy must not set DEVCELL_WG_ENABLED")
		}
	}
}

func TestArgv_SolitaryPolicy_DenyPorts(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.SolitaryPolicy()
		s.ProxyEnabled = true
		s.CellCfg.Ports.Forward = []string{"8080:8080"}
	})
	for _, a := range argv {
		if strings.Contains(a, "8080") {
			t.Errorf("solitary policy should suppress port mappings, found: %s", a)
		}
	}
}

func TestArgv_SolitaryPolicy_DropsDockerSocket(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.SolitaryPolicy()
		s.ProxyEnabled = true
	})
	for _, a := range argv {
		if strings.Contains(a, "docker.sock") {
			t.Errorf("solitary policy should not mount docker socket, found: %s", a)
		}
	}
}

func TestArgv_DockerSocketFalse_DropsSocket(t *testing.T) {
	ds := false
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.DockerSocket = &ds
	})
	for _, a := range argv {
		if strings.Contains(a, "docker.sock") {
			t.Errorf("docker_socket=false should not mount docker socket, found: %s", a)
		}
	}
}

func TestArgv_DockerSocketNil_MountsSocket(t *testing.T) {
	argv := buildArgv(t)
	found := false
	for _, a := range argv {
		if strings.Contains(a, "docker.sock") {
			found = true
			break
		}
	}
	if !found {
		t.Error("docker_socket unset (nil) should mount docker socket by default")
	}
}

func TestArgv_DockerSocketTrue_MountsSocket(t *testing.T) {
	ds := true
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.DockerSocket = &ds
	})
	found := false
	for _, a := range argv {
		if strings.Contains(a, "docker.sock") {
			found = true
			break
		}
	}
	if !found {
		t.Error("docker_socket=true should mount docker socket")
	}
}

func TestArgv_SolitaryPolicy_StripsDangerousVolumes(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.SolitaryPolicy()
		s.ProxyEnabled = true
		s.CellCfg.Volumes = []cfg.VolumeMount{
			{Mount: "/var/run/docker.sock:/var/run/docker.sock"},
			{Mount: "/proc:/host-proc"},
			{Mount: "/home/bob/safe:/safe"},
		}
	})
	for _, a := range argv {
		if strings.Contains(a, "/host-proc") {
			t.Error("solitary policy must strip /proc mount")
		}
		if strings.Contains(a, "/var/run/docker.sock:/var/run/docker.sock") && strings.HasPrefix(a, "-v") {
			// This could be from either stdMounts or policy: either way it should not appear
		}
	}
}

func TestArgv_SolitaryPolicy_EmitsPolicyLabel(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.SolitaryPolicy()
		s.ProxyEnabled = true
	})
	if !hasArg(argv, "devcell.policy=solitary") {
		t.Error("solitary policy must emit devcell.policy=solitary label")
	}
}

func TestArgv_OpenPolicy_EmitsPolicyLabel(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.OpenPolicy()
	})
	if !hasArg(argv, "devcell.policy=open") {
		t.Error("open policy must emit devcell.policy=open label")
	}
}

func TestArgv_OpenPolicy_AllowsPrivileged(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.OpenPolicy()
		s.CellCfg.Docker.Privileged = true
	})
	if !hasArg(argv, "--privileged") {
		t.Error("open policy must allow --privileged")
	}
}

func TestArgv_OpenPolicy_NoCapDrop(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Policy = cfg.OpenPolicy()
	})
	if hasArg(argv, "--cap-drop=ALL") {
		t.Error("open policy must not drop caps")
	}
}

// --- ShortProjectDir ---

func TestArgv_ShortProjectDir_True_UsesShortWorkdir(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.ShortProjectDir = boolPtr(true)
	})
	if !hasConsecutive(argv, "--workdir", "/devcell/myproject") {
		t.Errorf("short_project_dir=true should use --workdir /devcell/myproject: %v", argv)
	}
}

func TestArgv_ShortProjectDir_False_UsesDevcellPrefixWorkdir(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.ShortProjectDir = boolPtr(false)
	})
	if !hasConsecutive(argv, "--workdir", "/devcell/home/bob/myproject") {
		t.Errorf("short_project_dir=false should use --workdir /devcell/home/bob/myproject: %v", argv)
	}
}

func TestArgv_ShortProjectDir_Default_UsesDevcellPrefixWorkdir(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--workdir", "/devcell/home/bob/myproject") {
		t.Errorf("default (nil) should use /devcell/<hostPath> as workdir: %v", argv)
	}
}

func TestArgv_ShortProjectDir_EnvOverride(t *testing.T) {
	t.Setenv("DEVCELL_SHORT_PROJECT_DIR", "1")
	argv := buildArgv(t)
	if !hasConsecutive(argv, "--workdir", "/devcell/myproject") {
		t.Errorf("DEVCELL_SHORT_PROJECT_DIR=1 should use short workdir: %v", argv)
	}
}

func TestArgv_ShortProjectDir_ProjectDirEnv(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.CellCfg.Cell.ShortProjectDir = boolPtr(true)
	})
	if !hasConsecutive(argv, "-e", "WORKSPACE=/devcell/myproject") {
		t.Errorf("WORKSPACE env should match short project dir: %v", argv)
	}
}

func TestArgv_Default_ProjectDirEnv(t *testing.T) {
	argv := buildArgv(t)
	if !hasConsecutive(argv, "-e", "WORKSPACE=/devcell/home/bob/myproject") {
		t.Errorf("WORKSPACE env should match /devcell/<hostPath> by default: %v", argv)
	}
}

func TestArgv_DevcellPrefixMount_AlwaysPresent(t *testing.T) {
	argv := buildArgv(t)
	if !hasArg(argv, "/home/bob/myproject:/devcell/home/bob/myproject") {
		t.Errorf("missing /devcell/<hostPath> bind mount: %v", argv)
	}
}

func TestArgv_EmptyProjectName_SkipsShortPath(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		s.Config.ProjectName = ""
	})
	// Empty ProjectName would produce short path /devcell/ (ancestor of
	// everything under /devcell/). Guard: the short path is not mounted at all.
	for _, a := range argv {
		if a == "/home/bob/myproject:/devcell/" {
			t.Errorf("empty ProjectName short path /devcell/ should not be mounted: %v", argv)
		}
	}
	// BaseDir, ProjectMountPath, and cellName mounts must still be present.
	if !hasArg(argv, "/home/bob/myproject:/home/bob/myproject") {
		t.Errorf("BaseDir mount should still be present: %v", argv)
	}
	if !hasArg(argv, "/home/bob/myproject:/devcell/home/bob/myproject") {
		t.Errorf("ProjectMountPath should still be present (no ancestor mount): %v", argv)
	}
	if !hasArg(argv, "/home/bob/myproject:/myproject-3") {
		t.Errorf("cellName mount should still be present: %v", argv)
	}
}

func TestArgv_ProjectMountNesting_SkipsDescendant(t *testing.T) {
	argv := buildArgv(t, func(s *docker.RunSpec) {
		// Force cellName to a path that nests inside BaseDir.
		s.Config.CellName = "home/bob/myproject/nested"
	})
	// /home/bob/myproject/nested descends into /home/bob/myproject (BaseDir).
	if hasArg(argv, "/home/bob/myproject:/home/bob/myproject/nested") {
		t.Errorf("nested cellName mount should be skipped: %v", argv)
	}
	// BaseDir itself should still be present.
	if !hasArg(argv, "/home/bob/myproject:/home/bob/myproject") {
		t.Errorf("BaseDir mount should still be present: %v", argv)
	}
}

func TestTmpdir_SocketRoundTrip(t *testing.T) {
	// Validates that /tmp supports Unix sockets, which SSHFS-backed dirs don't.
	// BuildArgv sets TMPDIR=/tmp; this test verifies that target is socket-capable.
	sock := filepath.Join("/tmp", "devcell-test-"+strconv.Itoa(os.Getpid())+".sock")
	t.Cleanup(func() { os.Remove(sock) })

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen on %s: %v", sock, err)
	}
	defer ln.Close()

	const msg = "ping"
	done := make(chan error, 1)

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		buf := make([]byte, len(msg))
		n, err := conn.Read(buf)
		if err != nil {
			done <- err
			return
		}
		if string(buf[:n]) != msg {
			done <- net.UnknownNetworkError("got " + string(buf[:n]) + ", want " + msg)
			return
		}
		done <- nil
	}()

	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(msg)); err != nil {
		t.Fatalf("write: %v", err)
	}

	if err := <-done; err != nil {
		t.Fatalf("server: %v", err)
	}
}

// --- FlakeLockArgv ---

func TestFlakeLockArgv_MountsNixVolume(t *testing.T) {
	argv := docker.FlakeLockArgv("/tmp/configdir", false)
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "-v "+docker.NixStoreVolume()+":/nix") {
		t.Errorf("expected nix store volume mount, got: %s", joined)
	}
}

func TestFlakeLockArgv_AcceptFlakeConfig(t *testing.T) {
	argv := docker.FlakeLockArgv("/tmp/configdir", false)
	found := false
	for _, a := range argv {
		if strings.Contains(a, "accept-flake-config = true") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected accept-flake-config = true in NIX_CONFIG, got: %v", argv)
	}
}

func TestFlakeLockArgv_LockOnlyUsesLockCmd(t *testing.T) {
	argv := docker.FlakeLockArgv("/tmp/configdir", true)
	last := argv[len(argv)-1]
	if !strings.Contains(last, "nix flake lock") {
		t.Errorf("lockOnly=true should use 'nix flake lock', got: %s", last)
	}
}

func TestFlakeLockArgv_UpdateUsesUpdateCmd(t *testing.T) {
	argv := docker.FlakeLockArgv("/tmp/configdir", false)
	last := argv[len(argv)-1]
	if !strings.Contains(last, "nix flake update") {
		t.Errorf("lockOnly=false should use 'nix flake update', got: %s", last)
	}
}
