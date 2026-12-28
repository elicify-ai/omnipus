//go:build linux

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

func cacheToolFixture(t *testing.T) (home, work, agentHome string) {
	t.Helper()
	root, err := os.MkdirTemp("/var/tmp", "cache-tools-")
	if err != nil {
		t.Fatal(err)
	}
	home = filepath.Join(root, "data")
	work = filepath.Join(home, "workspaces", "alpha", "work")
	agentHome = filepath.Join(home, "agents", "self")
	for _, dir := range []string{work, agentHome} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(config.EnvHome, home)
	return home, work, agentHome
}

func cacheToolContext(work string) context.Context {
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "cache-tools-session")
	return WithTurnWorkspaceDir(WithWorkspaceID(ctx, "alpha"), work)
}

func cacheToolWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func cacheToolBytes(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Errorf("file bytes=%q, want %q; path=%s err=%v", data, want, path, err)
	}
}

func TestMcpCacheFileToolsRefuseWritesWithWorkspaceControls(t *testing.T) {
	home, work, agentHome := cacheToolFixture(t)
	ctx := cacheToolContext(work)
	for _, restricted := range []bool{false, true} {
		for _, tool := range []Tool{NewWriteFileTool(agentHome, restricted), NewEditFileTool(agentHome, restricted), NewAppendFileTool(agentHome, restricted)} {
			t.Run(fmt.Sprintf("%s/restricted-%t", tool.Name(), restricted), func(t *testing.T) {
				args := func(path string) map[string]any {
					return map[string]any{"path": path, "content": "changed", "overwrite": true, "old_text": "before", "new_text": "changed"}
				}
				control := filepath.Join(work, fmt.Sprintf("%s-%t", tool.Name(), restricted))
				cacheToolWrite(t, control, "before")
				result := tool.Execute(ctx, args(control))
				if result == nil || result.IsError {
					t.Fatalf("workspace control must succeed: %+v", result)
				}
				want := "changed"
				if tool.Name() == "append_file" {
					want = "beforechanged"
				}
				cacheToolBytes(t, control, want)
				for _, leaf := range []string{"npm", "uv-cache", "uv-tools", "uv-python"} {
					t.Run(leaf, func(t *testing.T) {
						target := filepath.Join(home, "cache", "mcp", "catalog", leaf, "program")
						cacheToolWrite(t, target, "before")
						result := tool.Execute(ctx, args(target))
						if result == nil || !result.IsError {
							t.Fatalf("cache write must be refused: %+v", result)
						}
						var payload map[string]any
						if err := json.Unmarshal([]byte(result.ForLLM), &payload); err != nil {
							t.Fatalf("want structured permission refusal: %v, %s", err, result.ForLLM)
						}
						if payload["error"] != "permission_denied" || payload["tool"] != tool.Name() || payload["permanent"] != true {
							t.Errorf("wrong refusal: %v", payload)
						}
						cacheToolBytes(t, target, "before")
					})
				}
			})
		}
	}
}

func TestMcpCacheBashWritesAreRefusedByKernel(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	home, work, agentHome := cacheToolFixture(t)
	linkRuleRegisterBase(t, home)
	tool, err := NewExecToolWithDeps(agentHome, true, nil, ExecToolDeps{})
	if err != nil {
		t.Fatal(err)
	}
	for _, leaf := range []string{"npm", "uv-cache", "uv-tools", "uv-python"} {
		t.Run(leaf, func(t *testing.T) {
			target := filepath.Join(home, "cache", "mcp", "catalog", leaf, "program")
			control := filepath.Join(work, "sub", "control-"+leaf)
			cacheToolWrite(t, target, "before")
			cacheToolWrite(t, control, "before")
			script := fmt.Sprintf("if (printf changed > %q) 2>/dev/null; then printf 'CACHE_WRITE=allowed\\n'; else printf 'CACHE_WRITE=denied\\n'; fi\nprintf changed > %q\n", target, control)
			name := "probe-" + leaf + ".sh"
			cacheToolWrite(t, filepath.Join(work, name), script)
			result := tool.ExecuteAsync(cacheToolContext(work), map[string]any{"command": "sh " + name, "timeout_seconds": float64(30)}, nil)
			if result == nil || result.IsError {
				t.Fatalf("script must execute before the kernel refusal is judged: %+v", result)
			}
			if !strings.Contains(result.ForLLM, "CACHE_WRITE=denied") || strings.Contains(result.ForLLM, "CACHE_WRITE=allowed") {
				t.Errorf("kernel cache write must be denied: %s", result.ForLLM)
			}
			cacheToolBytes(t, target, "before")
			cacheToolBytes(t, control, "changed")
		})
	}
}
