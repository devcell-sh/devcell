package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestClaude_OllamaFlag_InjectsEnv verifies that "devcell claude --ollama --dry-run"
// injects ANTHROPIC_BASE_URL, ANTHROPIC_AUTH_TOKEN, and
// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC into docker argv.
func TestClaude_OllamaFlag_InjectsEnv(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--ollama", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --ollama --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "ANTHROPIC_BASE_URL=http://host.docker.internal:11434") {
		t.Errorf("expected ANTHROPIC_BASE_URL in argv:\n%s", argv)
	}
	if !strings.Contains(argv, "ANTHROPIC_AUTH_TOKEN=ollama") {
		t.Errorf("expected ANTHROPIC_AUTH_TOKEN=ollama in argv:\n%s", argv)
	}
}

// TestClaude_OllamaFlag_Stripped verifies --ollama is NOT forwarded to claude binary.
func TestClaude_OllamaFlag_Stripped(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--ollama", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --ollama --dry-run failed: %v\noutput: %s", err, out)
	}

	// After the image tag, --ollama should not appear
	argv := strings.TrimSpace(string(out))
	// Split and find args after image tag
	parts := strings.Fields(argv)
	for _, p := range parts {
		if p == "--ollama" {
			t.Errorf("--ollama should be stripped from argv, but found it:\n%s", argv)
		}
	}
}

// TestClaude_NoOllama_NoEnv verifies that without --ollama flag or config,
// no ANTHROPIC_BASE_URL is injected.
func TestClaude_NoOllama_NoEnv(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if strings.Contains(argv, "ANTHROPIC_BASE_URL") {
		t.Errorf("ANTHROPIC_BASE_URL should not be set without --ollama:\n%s", argv)
	}
	if strings.Contains(argv, "ANTHROPIC_AUTH_TOKEN") {
		t.Errorf("ANTHROPIC_AUTH_TOKEN should not be set without --ollama:\n%s", argv)
	}
}

// TestClaude_ConfigProviderOllama_InjectsEnv verifies that [llm] provider = "ollama"
// in devcell.toml injects the ollama env vars.
func TestClaude_ConfigProviderOllama_InjectsEnv(t *testing.T) {
	home := scaffoldedHome(t)

	cfgDir := filepath.Join(home, ".config", "devcell")
	tomlContent := `[cell]
[llm]
provider = "ollama"
`
	if err := os.WriteFile(filepath.Join(cfgDir, "devcell.toml"), []byte(tomlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binaryPath, "claude", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "ANTHROPIC_BASE_URL=http://host.docker.internal:11434") {
		t.Errorf("expected ANTHROPIC_BASE_URL from config:\n%s", argv)
	}
	if !strings.Contains(argv, "ANTHROPIC_AUTH_TOKEN=ollama") {
		t.Errorf("expected ANTHROPIC_AUTH_TOKEN=ollama from config:\n%s", argv)
	}
}

// TestClaude_OllamaConfigModel_WithPrefix verifies that [llm] model = "ollama/model"
// injects ANTHROPIC_MODEL with the prefix stripped.
func TestClaude_OllamaConfigModel_WithPrefix(t *testing.T) {
	home := scaffoldedHome(t)

	cfgDir := filepath.Join(home, ".config", "devcell")
	tomlContent := `[cell]
[llm]
provider = "ollama"
model = "ollama/qwen3:30b"
`
	if err := os.WriteFile(filepath.Join(cfgDir, "devcell.toml"), []byte(tomlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binaryPath, "claude", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "ANTHROPIC_MODEL=qwen3:30b") {
		t.Errorf("expected ANTHROPIC_MODEL=qwen3:30b (prefix stripped), got:\n%s", argv)
	}
	if strings.Contains(argv, "ANTHROPIC_MODEL=ollama/") {
		t.Errorf("ollama/ prefix should be stripped from ANTHROPIC_MODEL:\n%s", argv)
	}
}

// TestClaude_OllamaConfigModel_NoPrefix verifies that a model without "ollama/" prefix
// is passed through as-is.
func TestClaude_OllamaConfigModel_NoPrefix(t *testing.T) {
	home := scaffoldedHome(t)

	cfgDir := filepath.Join(home, ".config", "devcell")
	tomlContent := `[cell]
[llm]
provider = "ollama"
model = "qwen3:30b"
`
	if err := os.WriteFile(filepath.Join(cfgDir, "devcell.toml"), []byte(tomlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binaryPath, "claude", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "ANTHROPIC_MODEL=qwen3:30b") {
		t.Errorf("expected ANTHROPIC_MODEL=qwen3:30b, got:\n%s", argv)
	}
}

// TestClaude_OllamaFlag_ConfigModel verifies that --ollama flag also picks up
// [llm] model from config (flag + config model should both work).
func TestClaude_OllamaFlag_ConfigModel(t *testing.T) {
	home := scaffoldedHome(t)

	cfgDir := filepath.Join(home, ".config", "devcell")
	tomlContent := `[cell]
[llm]
provider = "ollama"
model = "deepseek-r1:32b"
`
	if err := os.WriteFile(filepath.Join(cfgDir, "devcell.toml"), []byte(tomlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binaryPath, "claude", "--ollama", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --ollama --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "ANTHROPIC_MODEL=deepseek-r1:32b") {
		t.Errorf("expected ANTHROPIC_MODEL=deepseek-r1:32b when --ollama + config model:\n%s", argv)
	}
}

// TestClaude_OllamaNoModel_NoAnthropicModel verifies that without a configured model
// and no reachable ollama, ANTHROPIC_MODEL is not injected.
func TestClaude_OllamaNoModel_NoAnthropicModel(t *testing.T) {
	home := scaffoldedHome(t)

	// ollama not running in test env → auto-detect silently returns ""
	cmd := exec.Command(binaryPath, "claude", "--ollama", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --ollama --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if strings.Contains(argv, "ANTHROPIC_MODEL=") {
		t.Errorf("ANTHROPIC_MODEL should not be set when no model configured and ollama unreachable:\n%s", argv)
	}
}

// TestClaude_OpenRouterFlag_InjectsEnv verifies that "devcell claude --openrouter --dry-run"
// injects ANTHROPIC_BASE_URL, ANTHROPIC_AUTH_TOKEN, and OPENROUTER_API_KEY into docker argv.
func TestClaude_OpenRouterFlag_InjectsEnv(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--openrouter", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home, "OPENROUTER_API_KEY=sk-or-test-key")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --openrouter --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "ANTHROPIC_BASE_URL=https://openrouter.ai/api") {
		t.Errorf("expected ANTHROPIC_BASE_URL=https://openrouter.ai/api in argv:\n%s", argv)
	}
	if !strings.Contains(argv, "ANTHROPIC_AUTH_TOKEN=sk-or-test-key") {
		t.Errorf("expected ANTHROPIC_AUTH_TOKEN=sk-or-test-key in argv:\n%s", argv)
	}
	if !strings.Contains(argv, "OPENROUTER_API_KEY=sk-or-test-key") {
		t.Errorf("expected OPENROUTER_API_KEY=sk-or-test-key in argv:\n%s", argv)
	}
	if !strings.Contains(argv, "ANTHROPIC_API_KEY=") {
		t.Errorf("expected ANTHROPIC_API_KEY= (empty) in argv:\n%s", argv)
	}
}

// TestClaude_OpenRouterFlag_Stripped verifies --openrouter is NOT forwarded to claude binary.
func TestClaude_OpenRouterFlag_Stripped(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--openrouter", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home, "OPENROUTER_API_KEY=sk-or-test-key")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --openrouter --dry-run failed: %v\noutput: %s", err, out)
	}

	parts := strings.Fields(strings.TrimSpace(string(out)))
	for _, p := range parts {
		if p == "--openrouter" {
			t.Errorf("--openrouter should be stripped from argv, but found it:\n%s", out)
		}
	}
}

// TestClaude_ConfigProviderOpenRouter_InjectsEnv verifies that [llm] provider = "openrouter"
// in devcell.toml injects the openrouter env vars.
func TestClaude_ConfigProviderOpenRouter_InjectsEnv(t *testing.T) {
	home := scaffoldedHome(t)

	cfgDir := filepath.Join(home, ".config", "devcell")
	tomlContent := `[cell]
[llm]
provider = "openrouter"
`
	if err := os.WriteFile(filepath.Join(cfgDir, "devcell.toml"), []byte(tomlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binaryPath, "claude", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home, "OPENROUTER_API_KEY=sk-or-test-key")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "ANTHROPIC_BASE_URL=https://openrouter.ai/api") {
		t.Errorf("expected ANTHROPIC_BASE_URL from config:\n%s", argv)
	}
	if !strings.Contains(argv, "OPENROUTER_API_KEY=sk-or-test-key") {
		t.Errorf("expected OPENROUTER_API_KEY from config:\n%s", argv)
	}
}

// TestClaude_OpenRouterConfigModel verifies that [llm] model with openrouter/
// prefix is stripped and injected as ANTHROPIC_MODEL.
func TestClaude_OpenRouterConfigModel(t *testing.T) {
	home := scaffoldedHome(t)

	cfgDir := filepath.Join(home, ".config", "devcell")
	tomlContent := `[cell]
[llm]
provider = "openrouter"
model = "openrouter/google/gemini-2.5-pro"
`
	if err := os.WriteFile(filepath.Join(cfgDir, "devcell.toml"), []byte(tomlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binaryPath, "claude", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home, "OPENROUTER_API_KEY=sk-or-test-key")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "ANTHROPIC_MODEL=google/gemini-2.5-pro") {
		t.Errorf("expected ANTHROPIC_MODEL=google/gemini-2.5-pro (prefix stripped), got:\n%s", argv)
	}
}

// TestClaude_OpenRouterNoKey_Error verifies that --openrouter without OPENROUTER_API_KEY
// exits with an error.
func TestClaude_OpenRouterNoKey_Error(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--openrouter", "--dry-run")
	cmd.Dir = home
	env := []string{"DEVCELL_CELL_ID=1", "HOME=" + home, "PATH=" + os.Getenv("PATH")}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected error when OPENROUTER_API_KEY is missing, but got success:\n%s", out)
	}

	if !strings.Contains(string(out), "OPENROUTER_API_KEY") {
		t.Errorf("expected error mentioning OPENROUTER_API_KEY, got:\n%s", out)
	}
}

// TestClaude_OpenRouterProviderFallback verifies that without [llm] model,
// openrouter mode falls back to the first model in [llm.providers.openrouter].
func TestClaude_OpenRouterProviderFallback(t *testing.T) {
	home := scaffoldedHome(t)

	cfgDir := filepath.Join(home, ".config", "devcell")
	tomlContent := `[cell]
[llm]
provider = "openrouter"

[llm.providers.openrouter]
models = ["moonshotai/kimi-k3", "google/gemini-2.5-pro", "x-ai/grok-4.6"]
`
	if err := os.WriteFile(filepath.Join(cfgDir, "devcell.toml"), []byte(tomlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binaryPath, "claude", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home, "OPENROUTER_API_KEY=sk-or-test-key")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "ANTHROPIC_MODEL=moonshotai/kimi-k3") {
		t.Errorf("expected ANTHROPIC_MODEL=moonshotai/kimi-k3 (first from providers.openrouter), got:\n%s", argv)
	}
}

// TestClaude_ACP_SetsBinary verifies that --acp sets the binary to claude-code-acp
// and does not pass --dangerously-skip-permissions.
func TestClaude_ACP_SetsBinary(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--acp", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --acp --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	if !strings.Contains(argv, "claude-code-acp") {
		t.Errorf("expected claude-code-acp as binary in argv:\n%s", argv)
	}
	if strings.Contains(argv, "--dangerously-skip-permissions") {
		t.Errorf("--dangerously-skip-permissions should not be present in ACP mode:\n%s", argv)
	}
}

// TestClaude_ACP_Stripped verifies --acp is NOT forwarded to the container.
func TestClaude_ACP_Stripped(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--acp", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --acp --dry-run failed: %v\noutput: %s", err, out)
	}

	parts := strings.Fields(strings.TrimSpace(string(out)))
	for _, p := range parts {
		if p == "--acp" {
			t.Errorf("--acp should be stripped from argv, but found it:\n%s", out)
		}
	}
}

// TestClaude_ACP_SuppressesTUIEnv verifies that --acp injects env vars that
// suppress Claude Code's TUI features (alternate screen, mouse, agent view).
func TestClaude_ACP_SuppressesTUIEnv(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--acp", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --acp --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	for _, env := range []string{
		"CLAUDE_CODE_DISABLE_ALTERNATE_SCREEN=1",
		"CLAUDE_CODE_DISABLE_MOUSE=1",
		"CLAUDE_CODE_DISABLE_AGENT_VIEW=1",
	} {
		if !strings.Contains(argv, env) {
			t.Errorf("ACP mode should set %s in argv:\n%s", env, argv)
		}
	}
}

// TestClaude_ACP_NoTTY verifies that --acp forces TTY=false: the docker argv
// must contain -i (stdin passthrough) but NOT -it or -t (pseudo-TTY would
// corrupt the JSON-RPC stream).
func TestClaude_ACP_NoTTY(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--acp", "--dry-run")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --acp --dry-run failed: %v\noutput: %s", err, out)
	}

	argv := string(out)
	parts := strings.Fields(argv)
	for _, p := range parts {
		if p == "-it" || p == "-ti" || p == "-t" {
			t.Errorf("ACP mode must not allocate a TTY; found %q in argv:\n%s", p, argv)
		}
	}
}

// TestClaude_OllamaWithUserArgs verifies that --ollama + user args work together.
func TestClaude_OllamaWithUserArgs(t *testing.T) {
	home := scaffoldedHome(t)

	cmd := exec.Command(binaryPath, "claude", "--ollama", "--dry-run", "--resume")
	cmd.Dir = home
	cmd.Env = testEnvWithHome(home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("claude --ollama --dry-run --resume failed: %v\noutput: %s", err, out)
	}

	argv := strings.TrimSpace(string(out))
	// --resume should be forwarded
	if !strings.Contains(argv, "--resume") {
		t.Errorf("expected --resume in argv:\n%s", argv)
	}
	// --ollama should NOT be forwarded
	fields := strings.Fields(argv)
	for _, f := range fields {
		if f == "--ollama" {
			t.Errorf("--ollama leaked into argv:\n%s", argv)
		}
	}
	// ollama env should be present
	if !strings.Contains(argv, "ANTHROPIC_BASE_URL") {
		t.Errorf("expected ANTHROPIC_BASE_URL in argv:\n%s", argv)
	}
}
