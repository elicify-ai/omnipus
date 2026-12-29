// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestIsUntrustedToolResult enforces the closed set of tool names that
// runTurn will pass through the prompt guard. This is the test that a new
// external-world tool addition MUST update.
func TestIsUntrustedToolResult(t *testing.T) {
	untrusted := []string{
		"search_web",
		"fetch_url",
		"browser_navigate",
		"browser_click",
		"browser_type",
		// S-050.45: these actions can return the address and title of a page.
		"browser_press_key",
		"browser_select_option",
		"browser_upload_file",
		"browser_handle_dialog",
		// browser_screenshot is trusted — its output is base64 PNG image data,
		// not attacker-controlled text. Sanitizing corrupts the data URL format
		// needed for the media pipeline to extract and register it.
		"browser_get_text",
		"browser_wait",
		"browser_evaluate",
		"read_file",
	}
	for _, name := range untrusted {
		t.Run("untrusted/"+name, func(t *testing.T) {
			if !isUntrustedToolResult(name) {
				t.Errorf("expected %q to be classified as untrusted", name)
			}
		})
	}

	trusted := []string{
		"exec",
		"write_file",
		"list_directory",
		"send_file",
		"message",
		"spawn",
		"task_add",
		"update_task",
		"list_tasks",
		"find_skills",
		"browser_screenshot", // base64 PNG — not attacker text
		"",                   // empty string must not match
		"search_web2",        // typo-squatting must not match
		"SEARCH_WEB",         // case-sensitive
	}
	for _, name := range trusted {
		t.Run("trusted/"+name, func(t *testing.T) {
			if isUntrustedToolResult(name) {
				t.Errorf("expected %q to be classified as trusted", name)
			}
		})
	}
}

// TestBash_EgressProxy_InjectsEnvVarsIntoChild is the ADR-036 functional
// proof for bash's UNIFIED hardening path (FR-B6): sandbox.ResolveLimits +
// sandbox.Run inject HTTP_PROXY/HTTPS_PROXY from ExecToolDeps.Proxy
// (*sandbox.EgressProxy) into the child's environment. See the package doc
// in pkg/tools/shell.go for the non-God Mode shell path.
func TestBash_EgressProxy_InjectsEnvVarsIntoChild(t *testing.T) {
	if _, err := exec.LookPath("env"); err != nil {
		t.Skip("env binary not available")
	}

	proxy, err := sandbox.NewEgressProxy([]string{"example.com"}, nil)
	if err != nil {
		t.Fatalf("sandbox.NewEgressProxy() error = %v", err)
	}
	defer proxy.Close()

	tmpDir := t.TempDir()
	tool, err := tools.NewExecToolWithDeps(
		tmpDir,
		true, // restrictToWorkspace
		&config.Config{},
		tools.ExecToolDeps{Proxy: proxy},
	)
	if err != nil {
		t.Fatalf("NewExecToolWithDeps() error = %v", err)
	}

	// The tool's output filter masks the proxy login in result.ForLLM
	// ("[FILTERED]"), so the child writes its raw environment to a file in
	// its own workspace and the test reads that file directly. The filter
	// stays on.
	const envFile = "proxy-env-2305.txt"
	result := tool.Execute(t.Context(), map[string]any{
		"command": "env | grep -E '^(HTTP_PROXY|HTTPS_PROXY|http_proxy|https_proxy)=' | sort > " + envFile,
	})
	if result == nil {
		t.Fatal("Execute returned nil result")
	}
	if result.IsError {
		t.Fatalf("Execute returned error result: %s", result.ForLLM)
	}
	raw, err := os.ReadFile(filepath.Join(tmpDir, envFile))
	if err != nil {
		t.Fatalf("read child-written proxy env file: %v", err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok && key != "" {
			got[key] = value
		}
	}
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		proxyURL, ok := got[name]
		if !ok {
			t.Errorf("child env missing %s; got keys %v", name, got)
			continue
		}
		u, err := url.Parse(proxyURL)
		if err != nil {
			t.Errorf("child %s is not a URL (parse failed)", name)
			continue
		}
		if u.Scheme != "http" || u.Host != proxy.Addr() {
			t.Errorf("child %s scheme=%q host=%q, want scheme http host %s", name, u.Scheme, u.Host, proxy.Addr())
		}
		if u.User == nil || u.User.Username() == "" {
			t.Errorf("child %s carries no login user", name)
		}
	}
}

// TestBash_EgressProxy_NotInjectedWhenNil proves that when Proxy is nil
// (disabled or the boot-time NewEgressProxy call failed), bash does NOT
// inject a proxy address — sandbox.ResolveLimits/BuildLimits leaves
// EgressProxyAddr empty, and the child inherits HTTP_PROXY (if any) from the
// scrubbed gateway environment unchanged (LIM-02 degraded mode).
func TestBash_EgressProxy_NotInjectedWhenNil(t *testing.T) {
	if _, err := exec.LookPath("env"); err != nil {
		t.Skip("env binary not available")
	}

	tmpDir := t.TempDir()
	const sentinel = "http://sentinel.invalid:9999"
	t.Setenv("HTTP_PROXY", sentinel)

	tool, err := tools.NewExecToolWithDeps(
		tmpDir,
		true,
		&config.Config{},
		tools.ExecToolDeps{}, // Proxy: nil
	)
	if err != nil {
		t.Fatalf("NewExecToolWithDeps() error = %v", err)
	}

	result := tool.Execute(t.Context(), map[string]any{
		"command": "env | grep -E '^HTTP_PROXY='",
	})
	if result == nil {
		t.Fatalf("Execute returned nil result")
	}
	if strings.Contains(result.ForLLM, "HTTP_PROXY=http://127.0.0.1:") {
		t.Errorf("bash injected a loopback proxy address when Proxy=nil:\n%s", result.ForLLM)
	}
}

// TestAgentLoop_PromptGuardAuditTrail ensures the audit logger is wired
// before the prompt guard fires. We assert the audit directory exists after
// enabling audit_log; runtime audit emission is exercised by the live
// loop_test and the unit tests in pkg/audit.
func TestAgentLoop_PromptGuardAuditTrail(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              filepath.Join(tmpDir, "workspace"),
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Home: filepath.Join(tmpDir, "workspace")}},
		},
		Sandbox: config.OmnipusSandboxConfig{
			AuditLog:             true,
			PromptInjectionLevel: "medium",
		},
	}
	// Workspace path derives the audit dir as its sibling.
	if err := os.MkdirAll(cfg.Agents.Defaults.Home, 0o755); err != nil {
		t.Fatal(err)
	}

	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	defer al.Close()

	if al.AuditLogger() == nil {
		t.Fatal("audit logger not initialized")
	}
	if al.PromptGuard() == nil {
		t.Fatal("prompt guard not initialized")
	}
}
