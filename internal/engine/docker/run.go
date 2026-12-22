package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	streak "github.com/dimmkirr/go-streak-chart"
	"github.com/mattn/go-isatty"

	"github.com/devcell-sh/devcell/internal/backup"
	"github.com/devcell-sh/devcell/internal/cell"
	"github.com/devcell-sh/devcell/internal/cellrun"
	"github.com/devcell-sh/devcell/internal/cfg"
	"github.com/devcell-sh/devcell/internal/config"
	"github.com/devcell-sh/devcell/internal/engine"
	"github.com/devcell-sh/devcell/internal/experiments"
	"github.com/devcell-sh/devcell/internal/op"
	"github.com/devcell-sh/devcell/internal/s6"
	"github.com/devcell-sh/devcell/internal/storage"
	"github.com/devcell-sh/devcell/internal/telemetry"
	"github.com/devcell-sh/devcell/internal/ux"
)

// Run acquires the image (building it when it is missing, the nix-store
// volume is unpopulated, or opts.Rebuild is set), runs the boot checklist,
// and runs the agent in a new container with the terminal attached. With
// opts.Detach the container starts in the background and Run returns once
// docker started it; with opts.DryRun it prints the docker run argv instead.
// A non-zero agent exit is *engine.ExitError.
//
// Part of the checklist is engine-neutral but so far runs only here: the
// system prompt, git identity, 1Password secrets, the OpenRouter key, the
// Claude session ID, the cell home backup, the cellrun record and the
// command_finish telemetry event. opts.Force, opts.Update and
// opts.Background are not honored; --force and --stack=<name> in opts.Args
// reach the agent.
func (Engine) Run(ctx context.Context, opts engine.RunOpts) error {
	c := hostConfig(opts.Cell)
	cellCfg := opts.Cell.Config
	binary, defaultFlags, userArgs, extraEnv := opts.Binary, opts.DefaultFlags, opts.Args, opts.Env

	// Set stack/modules so UserImageTag() produces stack-based tags.
	useCell(opts.Cell)

	if opts.Solitary {
		dirs := cellCfg.Solitary.Directories

		// ── Solitary: log what differs from normal mode ──────────────
		fmt.Println(ux.StyleMuted.Render("  solitary: locked-down agent sandbox"))
		fmt.Println(ux.StyleMuted.Render("  solitary: directories: project=" + string(dirs.ResolvedProject()) +
			" home=" + string(dirs.ResolvedHome()) +
			" mounts=" + string(dirs.ResolvedMounts())))

		if !cellCfg.Solitary.ResolvedSecrets() {
			opts.NoSecrets = true
			fmt.Println(ux.StyleMuted.Render("  solitary: secrets=off (set [solitary] secrets = true to enable)"))
		} else {
			fmt.Println(ux.StyleMuted.Render("  solitary: secrets=on"))
		}

		overrides := policySummary(cellCfg)
		if len(overrides) > 0 {
			fmt.Println(ux.StyleMuted.Render("  solitary: policy overrides: " + strings.Join(overrides, "; ")))
		}

		fmt.Println(ux.StyleMuted.Render("  solitary: network: proxy=on, host-network=off, ports=suppressed"))

		if opts.ForceInsecureNetwork {
			fmt.Println(ux.StyleMuted.Render("  solitary: --force-insecure-network ignored (solitary wins)"))
		}

		// Force-enable proxy in the config so the sidecar setup reads it.
		enabled := true
		cellCfg.Network.Proxy.Enabled = &enabled
		hostNet := false
		cellCfg.Network.Proxy.AllowHostNetwork = &hostNet
		if len(cellCfg.Network.Proxy.Presets) == 0 {
			cellCfg.Network.Proxy.Presets = cfg.SolitaryPolicy().DefaultPresets()
		}
		opts.Cell.Config = cellCfg

		// ── Solitary: isolate directories ────────────────────────────
		prefix := solitaryRunPrefix(c.CellID)

		switch dirs.ResolvedProject() {
		case cfg.SolitaryClone:
			cloned, err := cloneProject(c, prefix)
			if err != nil {
				return fmt.Errorf("solitary project clone: %w", err)
			}
			fmt.Println(ux.StyleMuted.Render("  solitary: project cloned to " + cloned.HostBaseDir))
			c = cloned
		case cfg.SolitaryEmpty:
			dir, err := createSolitaryDir(c.BaseDir, prefix, "project")
			if err != nil {
				return fmt.Errorf("solitary empty project: %w", err)
			}
			c.HostBaseDir = dir
			fmt.Println(ux.StyleMuted.Render("  solitary: empty project at " + dir))
		case cfg.SolitaryBind:
			ux.Debugf("solitary: project=bind (passthrough, no isolation)")
		}

		switch dirs.ResolvedHome() {
		case cfg.SolitaryEmpty:
			dir, err := createSolitaryDir(c.BaseDir, prefix, "home")
			if err != nil {
				return fmt.Errorf("solitary empty home: %w", err)
			}
			c.WorkspaceHome = dir
			fmt.Println(ux.StyleMuted.Render("  solitary: empty home at " + dir))
		case cfg.SolitaryBind:
			ux.Debugf("solitary: home=bind (passthrough, no isolation)")
		}
	}

	forceInsecure := opts.ForceInsecureNetwork && !opts.Solitary

	imageTag := func() string {
		return UserImageTag()
	}
	dryRun := opts.DryRun
	explicitBuild := opts.Rebuild

	// Resolve available GUI ports — probe and bump if already bound
	if cellCfg.GUI.ResolvedEnabled() {
		c.ResolveAvailablePorts()
	}

	// ── Image acquisition ────────────────────────────────────────────────────
	// Daemon preflight moved into the boot panel's "Docker" phase below so
	// the check is visible as the first Prepare dot (CELL-44).
	if !dryRun {
		if err := DockerDaemonReachable(ctx); err != nil {
			// Panel not built yet — fall back to styled standalone output.
			ux.FailMsg("Docker daemon — not running")
			printDaemonHints()
			return &ux.ErrPreflight{Err: err}
		}
		logDiagnostics(ctx, c)
	}
	// ── Image acquisition (CELL-156) ────────────────────────────────────────
	needsBuild := false
	reason := ""
	switch {
	case explicitBuild:
		needsBuild = true
	case dryRun:
		// no-op
	case !ImageExists(ctx, imageTag()):
		needsBuild, reason = true, fmt.Sprintf(" No %s image found — building automatically", imageTag())
	case ImageLabel(ctx, imageTag(), "devcell.built-with") != "baked" &&
		!VolumeHydrated(NixStoreVolume(), NixEntrypointSentinel,
			func(v string) bool { return VolumeExists(ctx, v) },
			func(v, p string) bool { return VolumeContains(ctx, v, p) }):
		needsBuild, reason = true, " /nix volume is missing or unpopulated — rebuilding (CELL-38)"
	default:
		if missing := MissingImpliedModules(
			ImageLabel(ctx, imageTag(), "devcell.packages"),
			cfg.ImpliedModules(cellCfg),
		); len(missing) > 0 {
			needsBuild = true
			reason = fmt.Sprintf(" Image missing required module(s) %v — rebuilding", missing)
		}
	}
	if needsBuild {
		if reason != "" && !opts.ACP {
			fmt.Println(reason)
		}
		if err := build(ctx, opts.Cell, autoBuildParams(opts.Cell)); err != nil {
			return err
		}
	}

	if !opts.ACP {
		ux.SaveCursor()
	}

	project := filepath.Base(c.BaseDir)
	if !opts.HideBanner {
		fmt.Println(" " + ux.Banner(c.WorkspaceName, project, c.CellID))
	}

	if ux.Verbose {
		fmt.Println()
		const keyW = 8 // longest key is "Timezone" / "Modules" / "Network"
		// Project / Cell
		fmt.Println("   " + ux.KV(keyW, "Project", project+ux.StyleMuted.Render("  "+c.BaseDir)))
		if c.WorkspaceName != "" {
			fmt.Println("   " + ux.KV(keyW, "Cell", c.WorkspaceName+ux.StyleMuted.Render("  "+c.WorkspaceHome)))
		}
		// Image — current tag + size, more useful than the in-container
		// /etc/devcell/*-image-version strings (which can be missing).
		tag := imageTag()
		imgLine := tag
		if size := LocalImageSize(ctx, tag); size > 0 {
			imgLine += ux.StyleMuted.Render("  " + ux.HumanBytes(size))
		}
		fmt.Println("   " + ux.KV(keyW, "Image", imgLine))
		// Modules source — CELL-48 core ask.
		fmt.Println("   " + ux.KV(keyW, "Modules", cellCfg.Cell.DescribeModulesSource()))
		// Identity / network — surfaces the values bot-detection-relevant
		// settings will resolve to inside the container, so the user can
		// confirm at boot whether MAC / hostname / TZ / locale match the
		// expected persistent identity.
		mac := cellCfg.Cell.MacAddress
		if mac == "" {
			mac = "auto"
		}
		hostname := cellCfg.Cell.ResolvedHostname(c.CellName)
		if envHost := os.Getenv("DEVCELL_HOSTNAME"); envHost != "" {
			hostname = envHost
		}
		netLine := "devcell-network" + ux.StyleMuted.Render(" · hostname "+hostname+" · MAC "+mac)
		if cfg.NetworkProxyEnabled(cellCfg) && !forceInsecure {
			mode := "proxy"
			if opts.Solitary {
				mode = "solitary"
			}
			netLine = InternalNetworkName(c.CellName) + ux.StyleMuted.Render(" · "+mode+" · hostname "+hostname+" · MAC "+mac)
		}
		fmt.Println("   " + ux.KV(keyW, "Network", netLine))
		// Locale + timezone — combine on one row.
		tz := cellCfg.Cell.Timezone
		if tz == "" {
			if envTZ := os.Getenv("TZ"); envTZ != "" {
				tz = envTZ + " (from host $TZ)"
			} else {
				tz = "(container default)"
			}
		}
		locale := cellCfg.Cell.Locale
		if locale == "" {
			if envLang := os.Getenv("LANG"); envLang != "" && envLang != "POSIX" && envLang != "C" {
				locale = envLang + " (from host $LANG)"
			} else {
				locale = "en_US.UTF-8 (default)"
			}
		}
		fmt.Println("   " + ux.KV(keyW, "Locale", locale))
		fmt.Println("   " + ux.KV(keyW, "Timezone", tz))
		fmt.Println("   " + ux.KV(keyW, "Ports", "VNC localhost:"+c.VNCPort+ux.StyleMuted.Render(" · ")+"RDP localhost:"+c.RDPPort))
		// Boot dir — hosts the Go-generated entrypoint script.
		fmt.Println("   " + ux.KV(keyW, "Boot", filepath.Join(c.WorkspaceHome, "boot")))
		fmt.Println()
	}

	// Build the 4-group streak-chart boot panel.
	hasSecretsResolve := op.ShouldResolve(opts.NoSecrets, os.Getenv("DEVCELL_NO_SECRETS"), cellCfg.Op.ResolvedDocuments())
	_, hasORKeyPlaceholder := extraEnv["OPENROUTER_API_KEY"]
	proxyEnabled := cfg.NetworkProxyEnabled(cellCfg) && !forceInsecure
	kvmNeedsProbe := !cellCfg.Cell.ResolvedKVM() && !cellCfg.Cell.KVMExplicitlyDisabled() && !proxyEnabled
	if kvmNeedsProbe && opts.Solitary {
		kvmNeedsProbe = false
	}
	gopts := groupOpts{
		hasPackages:    ImageLabel(ctx, imageTag(), "devcell.packages") != "",
		hasGitLookup:   cell.ResolveGitIdentity(os.Getenv, cellCfg.Git, nil).Source == cell.GitSourceDefault,
		hasSecrets:     hasSecretsResolve,
		hasAPIKeys:     hasORKeyPlaceholder && extraEnv["OPENROUTER_API_KEY"] == "",
		hasWireGuard:   cfg.WireguardEnabled(cellCfg),
		hasKVMProbe:    kvmNeedsProbe,
		hasProxy:       proxyEnabled,
		hasPostgres:    cfg.PostgresEnabled(cellCfg),
		hasMySQL:       cfg.MySQLEnabled(cellCfg),
		hasGUI:         cellCfg.GUI.ResolvedEnabled(),
		hasMCP:         binary == "claude" || binary == "codex" || binary == "opencode",
		hasNixPackages: opts.UseFlake || cellCfg.Cell.FlakeEnabled(),
	}
	groups := bootGroups(binary, gopts)
	var panel ux.BootView
	if opts.ACP {
		panel = ux.SilentBootView{}
	} else if opts.NewBootView != nil {
		panel = opts.NewBootView(groups)
	} else {
		inline := ux.NewBootPanel(groups)
		if opts.HideBanner {
			inline.SetBannerRows(0)
		}
		panel = inline
	}

	// ── Group 1: Prepare ─────────────────────────────────────────────────
	_ = panel.Phase("Docker", func() error { return nil }) // daemon already checked above

	_ = panel.Phase("Network", func() error { return EnsureNetwork(ctx) })

	if proxyEnabled {
		phaseName := "Proxy"
		if opts.Solitary {
			phaseName = "Gateway"
		}
		if err := panel.Phase(phaseName, func() error {
			if !opts.Solitary {
				if err := ValidateProxyCompatibility(cellCfg); err != nil {
					return err
				}
			}
			internalNet := InternalNetworkName(c.CellName)
			isolateGateway := !cellCfg.Network.Proxy.ResolvedAllowHostNetwork()
			ux.Debugf("proxy: internal network=%s isolate_gateway=%v mode=%s",
				internalNet, isolateGateway, cellCfg.Network.Proxy.ResolvedMode())
			if err := EnsureIsolatedNetwork(ctx, internalNet, isolateGateway); err != nil {
				return fmt.Errorf("internal network: %w", err)
			}
			gwName := ProxySidecarName(c.CellName)
			ux.Debugf("proxy: starting gateway sidecar %s (egress via devcell-network)", gwName)
			return EnsureProxySidecar(ctx, ProxySidecarOpts{
				CellName:      c.CellName,
				WorkspaceName: c.WorkspaceName,
				CellID:        c.CellID,
				WorkspaceHome: c.WorkspaceHome,
				InternalNet:   internalNet,
				EgressNet:     "devcell-network",
				Proxy:         cellCfg.Network.Proxy,
				SquidImage:    cellCfg.Network.Proxy.ResolvedImage(),
			})
		}); err != nil {
			return err
		}
	}

	// Orphan cleanup: remove stopped containers and reap stale oneshot
	// containers globally. Running containers with active sessions are
	// left alone so we can attach to them via docker exec.
	// Phase-level timeout: orphan cleanup is best-effort housekeeping —
	// a slow daemon must not block boot indefinitely.
	if err := panel.Phase("Orphan cleanup", func() error {
		orphanCtx, orphanCancel := context.WithTimeout(ctx, 30*time.Second)
		defer orphanCancel()
		_ = CleanupOrphanedProxies(orphanCtx, c.CellName)
		ReapStaleCellsSilent(orphanCtx, c.ContainerName)
		if ContainerRunning(orphanCtx, c.ContainerName) {
			return nil
		}
		return RemoveOrphanedContainer(orphanCtx, c.ContainerName)
	}); err != nil {
		return err
	}

	if err := nixStorePhase(ctx, panel, c.BaseDir, c.HostHome, cellCfg.Cell.StaleWarningEnabled(), opts.AutoCleanup, opts.NoHygiene); err != nil {
		return err
	}

	if err := closureCheckPhase(ctx, panel, imageTag(), dryRun, func() error {
		return build(ctx, opts.Cell, autoBuildParams(opts.Cell))
	}); err != nil {
		return err
	}

	_ = panel.Phase("Backup", func() error { return backup.Backup(c.WorkspaceHome, time.Now()) })

	var imageID string
	_ = panel.PhaseDetailed("Image pin", func() (string, error) {
		id, idErr := LocalImageIDFor(ctx, imageTag())
		if idErr != nil {
			imageID = imageTag()
			return imageID, nil
		}
		imageID = id
		short := id
		if len(short) > 19 {
			short = short[:19]
		}
		return short, nil
	})

	// ── Group 2: Configure ───────────────────────────────────────────────
	if pkgs := ImageLabel(ctx, imageID, "devcell.packages"); pkgs != "" {
		_ = panel.PhaseDetailed("Packages", func() (string, error) { return pkgs, nil })
	}
	if ux.Verbose && !dryRun {
		source := DockerHostPath(c.BaseDir)
		probeVolume := NixStoreVolume()
		out, probeErr := ProbeDockerBind(
			ctx, imageID, probeVolume, source, "devcell.toml")
		if probeErr != nil {
			ux.Debugf("docker bind probe: FAILED source=%q marker=devcell.toml: %v output=%q",
				source, probeErr, out)
		} else {
			ux.Debugf("docker bind probe: OK source=%q %s", source, out)
		}
	}

	// Inject prompts for Claude Code as generated files. The overlay carries
	// container context (mounts, host paths, constraints) plus the append
	// prompt; the base, when configured, replaces Claude Code's built-in
	// prompt entirely. See cell.ResolveSystemPrompt / ResolveAppendPrompt
	// for the source-precedence chains. Fatal: a bad prompt produces a broken
	// claude session, fail loudly here.
	if binary == "claude" {
		if err := panel.PhaseDetailed("Prompt", func() (string, error) {
			flags, spErr := cell.ClaudePromptFlags(c, cellCfg, cell.ResolveOpts{
				EnvFile:         os.Getenv("DEVCELL_SYSTEM_PROMPT_FILE"),
				EnvInline:       os.Getenv("DEVCELL_SYSTEM_PROMPT"),
				AppendEnvFile:   os.Getenv("DEVCELL_APPEND_SYSTEM_PROMPT_FILE"),
				AppendEnvInline: os.Getenv("DEVCELL_APPEND_SYSTEM_PROMPT"),
				CellCfg:         cellCfg,
				CfgBaseDir:      c.BaseDir,
			})
			if spErr != nil {
				return "", spErr
			}
			defaultFlags = append(defaultFlags, flags...)
			if ux.Verbose {
				return flags[len(flags)-1], nil
			}
			return "configured", nil
		}); err != nil {
			return fmt.Errorf("system prompt: %w", err)
		}
	}

	if binary == "codex" {
		if err := panel.PhaseDetailed("Prompt", func() (string, error) {
			flags, spErr := cell.CodexPromptFlags(c, cellCfg, cell.ResolveOpts{
				AppendEnvFile:   os.Getenv("DEVCELL_APPEND_SYSTEM_PROMPT_FILE"),
				AppendEnvInline: os.Getenv("DEVCELL_APPEND_SYSTEM_PROMPT"),
				CellCfg:         cellCfg,
				CfgBaseDir:      c.BaseDir,
			})
			if spErr != nil {
				return "", spErr
			}
			defaultFlags = append(defaultFlags, flags...)
			if cellCfg.LLM.SystemPrompt != "" || cellCfg.LLM.SystemPromptFile != "" {
				ux.Warn("[llm].system_prompt is set but Codex has no way to replace its built-in prompt. This setting is ignored for cell codex. Only [llm].append_system_prompt is wired.")
			}
			return "developer_instructions", nil
		}); err != nil {
			return fmt.Errorf("system prompt: %w", err)
		}
	}

	// Git identity falls to the host `git config` tier only when neither a
	// GIT_* env var nor [git] sets it (see cell.ResolveGitIdentity). Surface
	// that lookup as a row, then pin its result so BuildArgv does not run git
	// again. Non-fatal; row is "not configured" when both keys are absent.
	gitConfig := cell.HostGitConfig
	if cell.ResolveGitIdentity(os.Getenv, cellCfg.Git, nil).Source == cell.GitSourceDefault {
		_ = panel.PhaseDetailed("Git", func() (string, error) {
			name, email := cell.HostGitConfig("user.name"), cell.HostGitConfig("user.email")
			gitConfig = func(key string) string {
				return map[string]string{"user.name": name, "user.email": email}[key]
			}
			switch {
			case name != "" && email != "":
				return name + " <" + email + ">", nil
			case name != "":
				return name, nil
			case email != "":
				return email, nil
			default:
				return "not configured", nil
			}
		})
	}

	// Loading secrets — CELL-261 phase, now expressed through PhaseRunner.
	// Suppressed entirely when no [secrets.onepassword] documents are configured, or when the
	// user opted out via --no-secrets / --no-1password / DEVCELL_NO_SECRETS / DEVCELL_NO_1PASSWORD.
	var inheritEnv []string
	var resolvedSecrets map[string]string
	opDocs := cellCfg.Op.ResolvedDocuments()
	skipSecrets := opts.NoSecrets
	noSecretsEnv := os.Getenv("DEVCELL_NO_SECRETS")
	if noSecretsEnv == "" {
		noSecretsEnv = os.Getenv("DEVCELL_NO_1PASSWORD")
	}
	switch {
	case op.ShouldResolve(skipSecrets, noSecretsEnv, opDocs):
		ux.Debugf("1Password: resolving %d document(s): %v", len(opDocs), opDocs)
		_ = panel.PhaseDetailedRunningWarn("Loading secrets (please authorize 1Password)", "Secrets", func() (string, bool, error) {
			if _, err := exec.LookPath("op"); err != nil {
				return "", false, fmt.Errorf("1Password CLI not installed")
			}
			resolved, errs := op.ResolveItems(opDocs)
			for _, e := range errs {
				ux.Debugf("1Password: %v", e)
			}
			resolvedSecrets = resolved
			keys := make([]string, 0, len(resolved))
			for k, v := range resolved {
				os.Setenv(k, v)
				inheritEnv = append(inheritEnv, k)
				keys = append(keys, k)
			}
			ux.Debugf("1Password: resolved %d secret(s) from %d document(s) (%d failed): %v",
				len(keys), len(opDocs)-len(errs), len(errs), keys)
			if len(resolved) == 0 && len(errs) > 0 {
				if len(opDocs) == 1 {
					return "", false, fmt.Errorf("could not read %q from 1Password", opDocs[0])
				}
				return "", false, fmt.Errorf("could not read any of %d 1Password documents", len(opDocs))
			}
			detail, warn := ux.FormatSecretsPhase(len(resolved), len(errs))
			return detail, warn, nil
		})
	case len(opDocs) > 0 && (skipSecrets || noSecretsEnv != ""):
		ux.Debugf("1Password: skipped (--no-secrets / DEVCELL_NO_SECRETS)")
	}

	// Resolve deferred API keys that depend on 1Password secrets.
	if extraEnv != nil {
		if v, ok := extraEnv["OPENROUTER_API_KEY"]; ok && v == "" {
			if err := panel.Phase("API keys", func() error {
				if fillErr := cell.FillOpenRouterKey(extraEnv); fillErr != nil {
					return fillErr
				}
				if t, ok := extraEnv["ANTHROPIC_AUTH_TOKEN"]; ok && t == "" {
					extraEnv["ANTHROPIC_AUTH_TOKEN"] = extraEnv["OPENROUTER_API_KEY"]
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}

	if binary == "claude" {
		sessID := cell.SessionID(c.CellName)
		if extraEnv == nil {
			extraEnv = make(map[string]string)
		}
		extraEnv["CLAUDE_CODE_SESSION_ID"] = sessID
	}

	if err := cfg.ExpandEnv(cellCfg.Env, os.LookupEnv, resolvedSecrets); err != nil {
		return fmt.Errorf("%w", err)
	}

	if cfg.WireguardEnabled(cellCfg) {
		if err := panel.Phase("WireGuard", func() error {
			if valErr := cfg.ValidateWireguard(cellCfg); valErr != nil {
				return fmt.Errorf("wireguard config: %w", valErr)
			}
			return PrepareWireguard(c.WorkspaceHome, cellCfg)
		}); err != nil {
			return err
		}
	}

	// KVM auto-detect: when the user hasn't explicitly set kvm, probe the
	// daemon host. Skipped when the policy or proxy would block the device
	// anyway, and when the user opted out explicitly.
	kvmAutoDetected := false
	if cellCfg.Cell.ResolvedKVM() {
		ux.Debugf("kvm: explicit enable (toml or DEVCELL_KVM=1), skipping probe")
	} else if cellCfg.Cell.KVMExplicitlyDisabled() {
		ux.Debugf("kvm: explicitly disabled (toml kvm=false or DEVCELL_KVM=0), skipping probe")
	} else if proxyEnabled {
		ux.Debugf("kvm: proxy enabled, skipping probe (incompatible)")
	} else if opts.Solitary {
		ux.Debugf("kvm: solitary mode, skipping probe (policy denies)")
	} else {
		_ = panel.PhaseDetailedWarn("KVM", func() (string, bool, error) {
			kvmAutoDetected = ProbeKVM(ctx)
			if kvmAutoDetected {
				return "available", false, nil
			}
			return "unavailable", false, nil
		})
	}

	// Boot dir: hosts the Go-generated entrypoint script and (for backward
	// compat) sentinel files from the entrypoint's _notify. Boot progress
	// is now consumed from docker logs (JSONL events from devcell-event and
	// _notify), not from polling sentinel files.
	bootDir := filepath.Join(c.WorkspaceHome, "boot")
	_ = os.RemoveAll(bootDir)
	if err := os.MkdirAll(bootDir, 0o755); err != nil {
		ux.Debugf("boot dir: %v", err)
	}

	// Write the Go-generated init script into bootDir.
	{
		env := s6.LinuxSessionEnv(c.HostUser)
		script := "#!/bin/bash\nset -eo pipefail\n" + s6.EntrypointSnippet(env) + "\n"
		initPath := filepath.Join(bootDir, "entrypoint.sh")
		if err := os.WriteFile(initPath, []byte(script), 0o755); err != nil {
			return fmt.Errorf("write init script: %w", err)
		}
	}

	// CELL-447: detect project flake.nix and prompt for trust host-side.
	// Flake is opt-in: enabled by --use-flake flag or flake=true in [cell] config.
	useFlake := opts.UseFlake || cellCfg.Cell.FlakeEnabled()
	trustFlake := false
	if useFlake {
		trustFlake = ResolveTrustFlake(c.BaseDir, c.WorkspaceHome)
	}

	// Storage plan (experiment-gated, Docker only)
	var storagePlan *storage.Plan
	expSet := experiments.Set(opts.Experiments)
	if expSet.Enabled(experiments.SharedCache) {
		if opts.Solitary {
			ux.Debugf("storage: shared cache skipped (solitary mode)")
		} else {
			in := storage.Input{
				CacheDir:      cellCfg.Storage.ResolvedCacheDir(),
				SharedCache:   cellCfg.Storage.ResolvedSharedCache(),
				WorkspaceName: c.WorkspaceName,
				CellName:      c.CellName,
				BaseDir:       c.BaseDir,
				StackTag:      cell.StackTag(cellCfg.Cell.ResolvedStack(), cellCfg.Cell.Modules),
			}
			plan := storage.Resolve(in)
			if err := storage.EnsureHostDirs(plan); err != nil {
				return fmt.Errorf("storage cache dirs: %w", err)
			}

			home, _ := os.UserHomeDir()
			devcellHome := filepath.Join(home, ".devcell")

			// Migrate old unified cache (~/.devcell/cache) to XDG (~/.cache/devcell)
			oldUnified := storage.OldUnifiedCacheDir(home)
			if migrated, migrateErr := storage.MigrateUnifiedCache(oldUnified, in.CacheDir); migrateErr != nil {
				ux.Debugf("unified cache migration: %v", migrateErr)
			} else if migrated {
				ux.Debugf("migrated unified cache %s -> %s", oldUnified, in.CacheDir)
			}

			if oldDirs, findErr := storage.FindOldWinkitCaches(devcellHome); findErr == nil && len(oldDirs) > 0 {
				for _, old := range oldDirs {
					ux.Debugf("migrating winkit cache %s -> %s", old, plan.Winkit.HostPath)
					if migrateErr := storage.MigrateWinkitCache(old, plan.Winkit.HostPath); migrateErr != nil {
						ux.Debugf("winkit cache migration: %v", migrateErr)
					}
				}
			}

			mackitDst := storage.MackitPath(in.CacheDir)
			if oldDir, ok := storage.FindOldMackitCache(home); ok {
				ux.Debugf("migrating mackit cache %s -> %s", oldDir, mackitDst)
				if migrateErr := storage.MigrateMackitCache(oldDir, mackitDst); migrateErr != nil {
					ux.Debugf("mackit cache migration: %v", migrateErr)
				}
			}

			oldCaches := storage.FindOldWorkspaceCaches(c.WorkspaceHome)
			if len(oldCaches) > 0 {
				for _, d := range oldCaches {
					rel, _ := filepath.Rel(c.WorkspaceHome, d)
					ux.Deprecated(os.Stderr, rel, "unified storage now manages this cache; run `cell clean cache` or remove manually")
				}
				if isatty.IsTerminal(os.Stdin.Fd()) {
					fmt.Printf("\n Old caches found in %s\n", c.WorkspaceHome)
					for _, d := range oldCaches {
						rel, _ := filepath.Rel(c.WorkspaceHome, d)
						fmt.Printf("   %s\n", rel)
					}
					fmt.Printf(" Clean old caches? [y/N] ")
					var answer string
					fmt.Scanln(&answer)
					if strings.HasPrefix(strings.ToLower(strings.TrimSpace(answer)), "y") {
						if cleanErr := storage.CleanOldWorkspaceCaches(oldCaches); cleanErr != nil {
							ux.Debugf("old cache cleanup: %v", cleanErr)
						} else {
							fmt.Println(" Old caches removed")
						}
					}
				}
			}

			storagePlan = &plan
		}
	}

	spec := newRunSpec(opts, c)
	spec.NixVolume = ImageLabel(ctx, imageID, "devcell.built-with") != "baked"
	spec.DefaultFlags = defaultFlags
	spec.ExtraEnv = extraEnv
	spec.TrustFlake = trustFlake
	spec.Image = imageID
	spec.GitConfig = gitConfig
	spec.InheritEnv = inheritEnv
	spec.BootDir = bootDir
	spec.KVMAutoDetected = kvmAutoDetected
	spec.StoragePlan = storagePlan
	spec.TTY = isatty.IsTerminal(os.Stdin.Fd())
	if opts.ACP {
		spec.TTY = false
	}

	if dryRun {
		argv := BuildArgv(spec, OsFS, exec.LookPath)
		fmt.Println(cell.ShellJoin(argv))
		return nil
	}

	if opts.Detach {
		// cell start: detached with agent as CMD (unchanged).
		spec.Detach = true
		spec.Lifecycle = "persistent"
		argv := BuildArgv(spec, OsFS, exec.LookPath)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("start container: %w", err)
		}
		fmt.Printf("Container %s started\n", c.ContainerName)
		return nil
	}

	// ── Interactive: detach + exec ────────────────────────────────────────
	// The container runs detached with `sleep infinity` as CMD.
	// Boot events (JSONL from devcell-event + _notify) flow through docker
	// logs. Once boot is done, we docker exec into the agent binary.
	// On exit: auto-stopped if we started it (oneshot); left running if
	// we attached to an existing container or it was started via `cell start`.

	// Trap SIGHUP early so Go's default handler (terminate) doesn't kill
	// us before our deferred cleanup can stop the container.
	sighupCh := make(chan os.Signal, 1)
	signal.Notify(sighupCh, syscall.SIGHUP)
	defer signal.Stop(sighupCh)

	sess, sessErr := cellrun.Begin(c.BaseDir, binary, userArgs)
	if sessErr != nil {
		ux.Debugf("cellrun begin: %v", sessErr)
	}
	startTime := time.Now()

	alreadyRunning := ContainerRunning(ctx, c.ContainerName)

	// Config drift: if the container is running but the config changed,
	// restart it so volumes, env, stack, ports etc. take effect.
	if alreadyRunning {
		if drifted, reason := configDrifted(ctx, c.ContainerName, cellCfg); drifted {
			if !opts.ACP {
				fmt.Printf("\n  Config changed (%s) — restarting container\n\n", reason)
			}
			stopCmd := exec.CommandContext(ctx, "docker", "stop", c.ContainerName)
			stopCmd.Stdout = io.Discard
			stopCmd.Stderr = io.Discard
			_ = stopCmd.Run()
			alreadyRunning = false
		}
	}

	// ── Group 3: Boot ────────────────────────────────────────────────────

	// cleanedUp prevents the deferred safety net from double-stopping a
	// container that the normal auto-stop block already handled.
	var cleanedUp bool

	if !alreadyRunning {
		panel.SetBoot("Boot", "Container", streak.Running, "Starting container")
		startSpec := spec
		startSpec.Detach = true
		startSpec.Binary = "sleep"
		startSpec.DefaultFlags = nil
		startSpec.UserArgs = []string{"infinity"}
		startSpec.TTY = false
		if err := ensureRunning(c.ContainerName, 10*time.Second,
			func() bool { return ContainerRunning(ctx, c.ContainerName) },
			func() error {
				startArgv := BuildArgv(startSpec, OsFS, exec.LookPath)
				ux.Debugf("docker run argv: %v", startArgv)
				cmd := exec.CommandContext(ctx, startArgv[0], startArgv[1:]...)
				var stderrBuf bytes.Buffer
				cmd.Stderr = io.MultiWriter(os.Stderr, &stderrBuf)
				err := cmd.Run()
				if stderrBuf.Len() > 0 {
					ux.Debugf("docker run stderr: %s", stderrBuf.String())
				}
				if err != nil {
					ux.Debugf("docker run error: %v", err)
				}
				return err
			},
		); err != nil {
			panel.SetBoot("Boot", "Container", streak.Error, "start failed")
			panel.FinishError("start failed")
			if sess != nil {
				_ = sess.Finish(c.BaseDir, err)
			}
			return err
		}
		panel.SetBoot("Boot", "Container", streak.Done, "Container started")

		// Safety net: if any exit path below skips the normal auto-stop
		// block (boot interrupt, timeout, BeforeAttach failure, exec
		// failure, or SIGHUP), stop the oneshot container so it doesn't
		// dangle. The normal path sets cleanedUp=true to prevent double-stop.
		defer func() {
			if cleanedUp {
				return
			}
			if ContainerLabel(context.Background(), c.ContainerName, "devcell.lifecycle") != "oneshot" {
				return
			}
			ux.Debugf("defer: stopping orphaned oneshot container %s", c.ContainerName)
			sCtx, sCancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer sCancel()
			stopCmd := exec.CommandContext(sCtx, "docker", "stop", c.ContainerName)
			stopCmd.Stdout = io.Discard
			stopCmd.Stderr = io.Discard
			_ = stopCmd.Run()
		}()

		// Watch JSONL events from docker logs for boot progress.
		logWatcher := NewContainerLogWatcher(ctx, c.ContainerName, startTime)
		defer logWatcher.Close()

		bootDone := make(chan bool, 1)
		go func() {
			bootDone <- ConsumeContainerEventsPanel(logWatcher.Events(), panel)
		}()

		select {
		case ok := <-bootDone:
			if !ok {
				panel.FinishError("boot interrupted")
				if sess != nil {
					_ = sess.Finish(c.BaseDir, fmt.Errorf("boot interrupted"))
				}
				return fmt.Errorf("boot did not complete")
			}
		case <-time.After(cellCfg.Cell.ResolvedBootTimeout()):
			logWatcher.Close()
			panel.FinishError("boot timed out")
			err := bootTimeoutError(c.ContainerName, cellCfg.Cell.ResolvedBootTimeout())
			if sess != nil {
				_ = sess.Finish(c.BaseDir, err)
			}
			return err
		}
	} else {
		panel.SetBoot("Boot", "Container", streak.Done, "Container running")
		panel.PromotePending()
		panel.Finish("Cell ready (attached)")
	}
	panel.ClearBelowGroups()

	// CELL-657: the cage's popup gate. Nothing below runs while the boot
	// panel is still on screen.
	if opts.BeforeAttach != nil {
		if err := opts.BeforeAttach(); err != nil {
			if sess != nil {
				_ = sess.Finish(c.BaseDir, err)
			}
			return err
		}
	}

	// ── Exec into container ─────────────────────────────────────────────
	env := s6.LinuxSessionEnv(c.HostUser)
	execEnv := map[string]string{
		"PATH": s6.LinuxExecPATH(env),
		"HOME": "/home/" + c.HostUser,
		"TERM": os.Getenv("TERM"),
	}
	for k, v := range extraEnv {
		execEnv[k] = v
	}
	execArgv := BuildExecArgv(ExecSpec{
		ContainerName: c.ContainerName,
		User:          c.HostUser,
		Binary:        binary,
		Args:          append(defaultFlags, userArgs...),
		TTY:           isatty.IsTerminal(os.Stdin.Fd()),
		Env:           execEnv,
	})
	cmd := exec.Command(execArgv[0], execArgv[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		for sig := range sigCh {
			if cmd.Process != nil {
				_ = cmd.Process.Signal(sig)
			}
		}
	}()

	if err := cmd.Start(); err != nil {
		if sess != nil {
			_ = sess.Finish(c.BaseDir, err)
		}
		return fmt.Errorf("exec %q: %w", binary, err)
	}

	waitErr := cmd.Wait()
	signal.Stop(sigCh)
	telemetry.TrackCommandFinish(filepath.Base(binary), time.Since(startTime).Milliseconds(), waitErr == nil)
	if sess != nil {
		if err := sess.Finish(c.BaseDir, waitErr); err != nil {
			ux.Debugf("cellrun finish: %v", err)
		}
	}

	// Auto-stop: if we started this container (not attached) and it's
	// labeled oneshot, stop it now so the user doesn't have to `cell stop`.
	// A second Ctrl+C during the stop skips it so the user isn't stuck.
	if !alreadyRunning && ContainerLabel(ctx, c.ContainerName, "devcell.lifecycle") == "oneshot" {
		ux.Debugf("auto-stopping oneshot container %s", c.ContainerName)
		if !opts.ACP {
			fmt.Printf("\n  Stopping container... (Ctrl+C to exit %s but keep this cell running)\n", binary)
		}
		stopCtx, stopCancel := context.WithCancel(context.Background())
		abortCh := make(chan os.Signal, 1)
		signal.Notify(abortCh, syscall.SIGINT, syscall.SIGTERM)
		go func() {
			select {
			case <-abortCh:
				stopCancel()
			case <-stopCtx.Done():
			}
		}()
		stopCmd := exec.CommandContext(stopCtx, "docker", "stop", c.ContainerName)
		stopCmd.Stdout = io.Discard
		stopCmd.Stderr = io.Discard
		if err := stopCmd.Run(); err != nil && stopCtx.Err() != nil && !opts.ACP {
			fmt.Print("  Skipped — container left running\n")
		}
		signal.Stop(abortCh)
		stopCancel()
	}
	cleanedUp = true

	if proxyEnabled && !ContainerRunning(ctx, c.ContainerName) {
		gwName := ProxySidecarName(c.CellName)
		ux.Debugf("proxy: cell container gone, removing gateway %s", gwName)
		_ = RemoveProxySidecar(ctx, gwName)
		_ = RemoveNetwork(ctx, InternalNetworkName(c.CellName))
	}

	return agentExit(waitErr)
}

// newRunSpec maps opts onto the RunSpec BuildArgv takes. Run fills in what
// its boot checklist resolves: the pinned image, prompt flags, agent env,
// secrets, git identity, boot dir, flake trust and TTY.
func newRunSpec(opts engine.RunOpts, c config.Config) RunSpec {
	var policy cfg.Policy
	if opts.Solitary {
		policy = cfg.SolitaryPolicy()
	} else {
		policy = cfg.OpenPolicy()
	}
	forceInsecure := opts.ForceInsecureNetwork && !opts.Solitary
	proxyEnabled := (cfg.NetworkProxyEnabled(opts.Cell.Config) || policy.ForceProxy()) && !forceInsecure
	return RunSpec{
		Config:       c,
		CellCfg:      opts.Cell.Config,
		Binary:       opts.Binary,
		DefaultFlags: opts.DefaultFlags,
		UserArgs:     opts.Args,
		Debug:        opts.Debug,
		NixDaemon:    opts.NixDaemon,
		NoPorts:      opts.NoPorts,
		ExtraEnv:     opts.Env,
		NixVolume:    true,
		Detach:       opts.Detach,
		NoSecrets:    opts.NoSecrets,
		ProxyEnabled: proxyEnabled,
		Policy:       policy,
	}
}

// policySummary returns human-readable descriptions of what the solitary
// policy will override in the given config, without mutating it.
func policySummary(c cfg.CellConfig) []string {
	dp := cfg.SolitaryPolicy().(cfg.DockerPolicy)
	var overrides []string
	if c.Docker.NetworkMode != "" {
		overrides = append(overrides, fmt.Sprintf("[docker] network_mode = %q will be ignored", c.Docker.NetworkMode))
	}
	if c.Docker.Privileged {
		overrides = append(overrides, "[docker] privileged will be ignored")
	}
	denied := dp.DeniedCaps()
	for _, raw := range c.Docker.CapAdd {
		name := strings.ToUpper(strings.TrimPrefix(strings.ToUpper(raw), "CAP_"))
		if denied[name] {
			overrides = append(overrides, fmt.Sprintf("[docker] cap_add %s will be ignored", name))
		}
	}
	for _, wg := range c.Wireguard {
		if wg.Enabled {
			name := wg.Name
			if name == "" {
				name = "(unnamed)"
			}
			overrides = append(overrides, fmt.Sprintf("[[wireguard]] %s will be disabled", name))
		}
	}
	if c.Cell.ResolvedKVM() {
		overrides = append(overrides, "[cell] kvm will be ignored")
	}
	for _, vol := range c.Volumes {
		if isDeniedByPolicyMount(vol.Mount, dp.DeniedMountPaths()) {
			overrides = append(overrides, fmt.Sprintf("[[volumes]] %s will be stripped", vol.Mount))
		}
	}
	return overrides
}

func isDeniedByPolicyMount(mount string, deniedPrefixes []string) bool {
	parts := strings.SplitN(mount, ":", 3)
	if len(parts) == 0 {
		return false
	}
	src := filepath.Clean(parts[0])
	for _, prefix := range deniedPrefixes {
		if src == prefix || strings.HasPrefix(src, prefix+"/") {
			return true
		}
	}
	return false
}

// agentExit is what Run returns once the agent's container exits: nil on
// success, *engine.ExitError for a non-zero status, else err.
func agentExit(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return &engine.ExitError{Code: exitErr.ExitCode()}
	}
	return err
}

// ensureRunning starts the container if it's not already running.
// checkRunning and start are injectable for testing.
func ensureRunning(name string, timeout time.Duration, checkRunning func() bool, start func() error) error {
	if checkRunning() {
		return nil
	}
	if err := start(); err != nil {
		return fmt.Errorf("start container: %w", err)
	}
	deadline := time.After(timeout)
	for {
		if checkRunning() {
			return nil
		}
		select {
		case <-deadline:
			return fmt.Errorf("container %s did not start in time", name)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// containerBooted checks if the container has completed boot by testing
// for the session-ready file inside the container.
func containerBooted(ctx context.Context, name string) bool {
	err := exec.CommandContext(ctx, "docker", "exec", name, "test", "-f", "/run/devcell-session-ready").Run()
	return err == nil
}

// resolveTrustFlake checks if the project has a flake.nix and whether the
// user has trusted it. On first encounter, prompts interactively and caches
// the answer in cellHome. Returns true if DEVCELL_FLAKE_TRUST=1 should be
// passed to the container.
// ResolveTrustFlake answers "install this project's flake.nix packages?"
// once per workspace: a recorded answer wins, otherwise the user is asked
// on the terminal. The cage calls it before opening its boot popup, since
// no prompt can be answered while the popup owns the keyboard.
func ResolveTrustFlake(baseDir, cellHome string) bool {
	flakePath := filepath.Join(baseDir, "flake.nix")
	if _, err := os.Stat(flakePath); err != nil {
		return false
	}

	trustFile := filepath.Join(cellHome, "flake-trust")
	if data, err := os.ReadFile(trustFile); err == nil {
		return strings.TrimSpace(string(data)) == "1"
	}

	if !isatty.IsTerminal(os.Stdin.Fd()) {
		ux.Debugf("project-flake: found flake.nix but stdin is not a terminal — skipping trust prompt")
		return false
	}

	fmt.Printf("\n Found flake.nix in %s\n", baseDir)
	fmt.Printf(" Install its packages into this cell? [Y/n] ")

	var answer string
	fmt.Scanln(&answer)
	answer = strings.TrimSpace(answer)

	trusted := answer == "" || strings.HasPrefix(strings.ToLower(answer), "y")

	_ = os.MkdirAll(cellHome, 0o755)
	if trusted {
		_ = os.WriteFile(trustFile, []byte("1\n"), 0o644)
	} else {
		_ = os.WriteFile(trustFile, []byte("0\n"), 0o644)
	}

	return trusted
}

func bootTimeoutError(containerName string, timeout time.Duration) error {
	return fmt.Errorf(
		"boot timed out after %s: container %s did not become ready\n"+
			"  troubleshoot with: docker logs %s",
		timeout, containerName, containerName,
	)
}

// configDrifted compares the running container's config hash label against
// the current config. Returns true + a human-readable reason when the
// container should be restarted. Containers without the label (created
// before this feature) are left alone.
func configDrifted(ctx context.Context, containerName string, current cfg.CellConfig) (bool, string) {
	haveHash := ContainerLabel(ctx, containerName, "devcell.config-hash")
	if haveHash == "" {
		return false, ""
	}
	wantHash := cfg.ConfigHash(current)
	if haveHash == wantHash {
		return false, ""
	}

	// Build a short reason from what we can read off the container.
	var reasons []string
	oldStack := ContainerLabel(ctx, containerName, "devcell.stack")
	newStack := current.Cell.ResolvedStack()
	if oldStack != "" && oldStack != newStack {
		reasons = append(reasons, fmt.Sprintf("stack: %s → %s", oldStack, newStack))
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "config changed")
	}
	return true, strings.Join(reasons, ", ")
}
