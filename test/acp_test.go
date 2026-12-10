package container_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/pkg/stdcopy"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// startACPContainer starts a bare container suitable for ACP tests.
// It bypasses the full entrypoint (which needs s6 activation from the
// CLI) and sets PATH to include the nix profiles directly.
func startACPContainer(t *testing.T) testcontainers.Container {
	t.Helper()
	requireDockerSocket(t)
	requirePrebuiltImage(t)
	ctx := context.Background()

	req := testcontainers.ContainerRequest{
		Image:      image(),
		Entrypoint: []string{"bash"},
		Cmd:        []string{"-c", "sleep infinity"},
		User:       "0",
		WaitingFor: wait.ForExec([]string{"true"}).
			WithStartupTimeout(30 * time.Second),
	}
	if hasNixVolume() {
		req.Mounts = testcontainers.Mounts(
			testcontainers.VolumeMount(nixVolumeName(), "/nix"),
		)
	}

	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("start container: %v", err)
	}
	t.Cleanup(func() { _ = c.Terminate(ctx) })
	return c
}

// acpExec runs a command inside the ACP container with the nix profile on PATH.
func acpExec(t *testing.T, c testcontainers.Container, cmd string) (string, int) {
	t.Helper()
	ctx := context.Background()
	code, reader, err := c.Exec(ctx, []string{
		"bash", "-c",
		"export PATH=/nix/var/nix/profiles/devcell-tools/bin:/opt/devcell/.local/state/nix/profiles/profile/bin:$PATH; " + cmd,
	})
	if err != nil {
		t.Fatalf("exec %q: %v", cmd, err)
	}
	var stdout bytes.Buffer
	stdcopy.StdCopy(&stdout, io.Discard, reader)
	return strings.TrimSpace(stdout.String()), code
}

// TestACP_BinaryOnPath verifies claude-code-acp is installed and executable.
func TestACP_BinaryOnPath(t *testing.T) {
	t.Parallel()
	c := startACPContainer(t)

	out, code := acpExec(t, c, "which claude-code-acp")
	if code != 0 {
		t.Fatalf("claude-code-acp not on PATH (exit %d): %s", code, out)
	}
	if !strings.Contains(out, "claude-code-acp") {
		t.Errorf("unexpected which output: %s", out)
	}
}

// TestACP_InitializeHandshake sends a JSON-RPC 2.0 initialize request to
// claude-code-acp and verifies the bridge responds with a valid result
// containing agentInfo and capabilities.
func TestACP_InitializeHandshake(t *testing.T) {
	t.Parallel()
	c := startACPContainer(t)

	script := `printf '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{},"clientInfo":{"name":"devcell-test","version":"0.0.1"},"protocolVersion":1}}\n' | timeout 15 claude-code-acp 2>/dev/null`
	out, _ := acpExec(t, c, script)
	t.Logf("ACP response: %s", out)

	var resp struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Result  *struct {
			ProtocolVersion   int `json:"protocolVersion"`
			AgentCapabilities struct {
				PromptCapabilities struct {
					Image bool `json:"image"`
				} `json:"promptCapabilities"`
			} `json:"agentCapabilities"`
			AgentInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"agentInfo"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}

	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("response is not valid JSON: %v\nraw: %s", err, out)
	}
	if resp.JSONRPC != "2.0" {
		t.Errorf("jsonrpc = %q, want 2.0", resp.JSONRPC)
	}
	if resp.ID != 1 {
		t.Errorf("id = %d, want 1", resp.ID)
	}
	if resp.Error != nil {
		t.Fatalf("bridge returned error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	if resp.Result == nil {
		t.Fatal("bridge returned neither result nor error")
	}
	if resp.Result.ProtocolVersion != 1 {
		t.Errorf("protocolVersion = %d, want 1", resp.Result.ProtocolVersion)
	}
	if !strings.Contains(resp.Result.AgentInfo.Name, "claude-code-acp") {
		t.Errorf("agentInfo.name = %q, want *claude-code-acp*", resp.Result.AgentInfo.Name)
	}
	if resp.Result.AgentInfo.Version == "" {
		t.Error("agentInfo.version is empty")
	}
}
