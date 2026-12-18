//go:build darwin || linux

package agent

// P8 gate fix contract R1/R2; design §3.2–3.4. These are real startup/tool
// wiring tests, not native Python certification. The inert executable only
// supplies a fingerprinted component identity. No resolver, writer callback,
// setup storage, or tool implementation is replaced.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const p8GateAgent = "p8-wired-agent"

func TestP8StartupDocumentRefusalReachesTools(t *testing.T) {
	for _, state := range []string{"damaged", "configured-writer", "missing"} {
		t.Run(state, func(t *testing.T) {
			p8GateIsolatedStartup(t, state, func(t *testing.T, root string) {
				logPath := filepath.Join(root, "gateway.log")
				require.NoError(t, logger.EnableFileLogging(logPath))
				t.Cleanup(logger.DisableFileLogging)
				al := p8GateLoop(t, root, state == "configured-writer")
				ag, ok := al.registry.GetAgent(p8GateAgent)
				require.True(t, ok, "real agent registration must succeed")
				require.NotNil(t, ag.DocumentRuntime, "unrelated commands keep their provisioned runtime layout")
				assert.True(t, ag.DocumentRuntime.Packaged.IsZero(), "refused or missing bundle must not be selected")
				if state == "missing" {
					resolver, err := component.NewResolver(config.OmnipusHomeDir())
					require.NoError(t, err)
					_, problem := resolver.Resolve(component.KindDocuments)
					require.NotNil(t, problem, "missing control must actually have no installed component")
					require.Equal(t, component.StatusMissing, problem.Status,
						"a damaged or unsafe fixture is not evidence for the missing-component control")
				}

				results := p8GateRunBothTools(t, ag)
				for tool, result := range results {
					t.Run(tool, func(t *testing.T) {
						p8GateAssertPath(t, result, filepath.Join(root, "documents", "bin"), false)
						if state == "missing" {
							assert.NotRegexp(t, `(?i)document python[^\n]*(?:rejected|damaged|disabled)`, result,
								"genuinely missing component must not masquerade as a rejected installation")
							return
						}
						assert.Regexp(t, `(?i)document python[^\n]*(?:rejected|disabled)`, result,
							"R1: real tool result must identify the installed document Python as rejected")
						assert.NotContains(t, strings.ToLower(result), "document python is not installed",
							"R1: a startup refusal is not the plain missing-component notice")
						for _, cause := range p8GateStartupCause(state, root) {
							assert.Contains(t, result, cause, "R1: startup refusal cause was lost before the real tool result")
						}
					})
				}
				logger.DisableFileLogging()
				logs, err := os.ReadFile(logPath)
				require.NoError(t, err)
				if state != "missing" {
					assert.Contains(t, string(logs), "Document Python", "R1: keep the gateway startup diagnostic")
					for _, cause := range p8GateStartupCause(state, root) {
						assert.Contains(t, string(logs), cause, "R1: gateway diagnostic must retain the original refusal cause")
					}
				}
			})
		})
	}
}

func TestP8ProductionDocumentWriterExclusion(t *testing.T) {
	p8GateIsolatedStartup(t, "live-grant", func(t *testing.T, root string) {
		al := p8GateLoop(t, root, false)
		ag, ok := al.registry.GetAgent(p8GateAgent)
		require.True(t, ok)
		require.NotNil(t, ag.DocumentRuntime)
		bundle := filepath.Join(root, "documents")
		bin := filepath.Join(bundle, "bin")
		require.Equal(t, bundle, ag.DocumentRuntime.Packaged.Root,
			"R2: real selectPackagedDocumentRuntime must select the healthy installed fixture")
		require.Equal(t, bin, ag.DocumentRuntime.Packaged.Bin)

		// This control detects unwired writer sources (which fail closed), absent
		// fixtures and an unrelated command failure before trusting exclusion.
		for tool, result := range p8GateRunBothTools(t, ag) {
			t.Run("before-grant/"+tool, func(t *testing.T) {
				p8GateAssertPath(t, result, bin, true)
				assert.NotContains(t, result, "approved write access to "+bundle)
			})
		}

		store := al.ApprovalGrants()
		require.NotNil(t, store, "production loop must supply its actual ApprovalGrantStore")
		grant := fspolicy.PathGrant{Path: bundle, Access: fspolicy.PathGrantAccessWrite}
		// A DIFFERENT agent's live approval is essential: the calling turn's
		// own grant list must not mask a broken global documentWriteRoots source.
		_, recorded := store.RecordPathGrantFor("p8-other-writer", grant, time.Hour)
		require.True(t, recorded, "one-hour approved write allowance must really enter the live store")
		require.Equal(t, []fspolicy.PathGrant{grant}, store.AllPathGrants())
		var matching []component.WriteRoot
		for _, writer := range al.documentWriteRoots() {
			if writer.Path == bundle {
				matching = append(matching, writer)
			}
		}
		assert.Equal(t, []component.WriteRoot{{Path: bundle, Grant: "approved write access to " + bundle}}, matching,
			"R2: real documentWriteRoots must include the other agent's approved writer")
		for tool, result := range p8GateRunBothTools(t, ag) {
			t.Run("after-grant/"+tool, func(t *testing.T) {
				p8GateAssertPath(t, result, bin, false)
				assert.Contains(t, result, "approved write access to "+bundle,
					"R2: production SetDocumentWriters call site must convey the live authority")
				assert.Regexp(t, `(?i)document python[^\n]*(?:rejected|disabled)`, result)
			})
		}
		assert.Equal(t, bundle, ag.DocumentRuntime.Packaged.Root,
			"per-use exclusion must not erase the cached installed identity")
	})
}

func p8GateStartupCause(state, root string) []string {
	if state == "damaged" {
		return []string{"bin/python3", "fingerprint mismatch"}
	}
	return []string{"sandbox allowed path", filepath.Join(root, "documents")}
}

// Selection uses sync.Once in production. The environment markers below are
// ONLY a self-exec test protocol, never a skip or product runtime override.
// Each parent case executes the entire assertion body in a genuine new process
// whose real os.Executable locates the adjacent component. No cache is reset.
func p8GateIsolatedStartup(t *testing.T, state string, check func(*testing.T, string)) {
	t.Helper()
	if child := os.Getenv("OMNIPUS_P8_GATE_CHILD"); child != "" {
		require.Equal(t, t.Name(), child, "isolated child must execute exactly the requested case")
		check(t, os.Getenv("OMNIPUS_P8_GATE_ROOT"))
		return
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	executable, err := os.Executable()
	require.NoError(t, err)
	binary, err := os.ReadFile(executable)
	require.NoError(t, err)
	child := filepath.Join(root, "bin", "agent-tests")
	require.NoError(t, os.MkdirAll(filepath.Dir(child), 0o755))
	require.NoError(t, os.WriteFile(child, binary, 0o755))
	if state != "missing" {
		p8GateWriteComponent(t, root, state == "damaged")
	}
	// This bounds a wedged test helper, not application behavior. Every real
	// shell/setup job is awaited below before the child test can return.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, child, "-test.v", "-test.run=^"+regexp.QuoteMeta(t.Name())+"$")
	cmd.Env = append(os.Environ(), "OMNIPUS_P8_GATE_CHILD="+t.Name(), "OMNIPUS_P8_GATE_ROOT="+root)
	output, runErr := cmd.CombinedOutput()
	t.Logf("isolated startup %s:\n%s", state, output)
	require.NoError(t, runErr, "isolated %s startup failed its behavioral assertions", state)
}

func p8GateWriteComponent(t *testing.T, install string, damage bool) {
	t.Helper()
	root := filepath.Join(install, "documents")
	executable := filepath.Join(root, "bin", "python3")
	require.NoError(t, os.MkdirAll(filepath.Dir(executable), 0o755))
	// It is never invoked: these tests run a shell builtin, not host Python.
	payload := []byte("#!/bin/sh\nprintf 'p8-inert-component-identity\\n'\n")
	require.NoError(t, os.WriteFile(executable, payload, 0o755))
	digest := sha256.Sum256(payload)
	files := map[string]string{"bin/python3": hex.EncodeToString(digest[:])}
	manifest := component.Manifest{
		Schema: component.ManifestSchema, Component: component.KindDocuments,
		Version: "p8-wiring-fixture", Platform: component.Platform(),
		Executable: "bin/python3", Files: files, FileListSHA256: component.FileListDigest(files),
		Trust: component.TrustPackaged,
	}
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, component.ManifestFile), raw, 0o644))
	if damage {
		// Valid manifest, wrong executable bytes: a real fingerprint refusal,
		// not an invalid JSON/schema fixture or a stubbed verification result.
		require.NoError(t, os.WriteFile(executable, append(payload, []byte("# damaged before startup\n")...), 0o755))
	}
}

func p8GateLoop(t *testing.T, install string, configuredWriter bool) *AgentLoop {
	t.Helper()
	home := filepath.Join(install, "home")
	require.NoError(t, os.MkdirAll(home, 0o755))
	t.Setenv(config.EnvHome, home)
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Agents.List = []config.AgentConfig{{ID: p8GateAgent, Name: "P8 Wiring", Type: config.AgentTypeCore}}
	if configuredWriter {
		cfg.Sandbox.AllowedPaths = append(cfg.Sandbox.AllowedPaths, filepath.Join(install, "documents"))
	}
	// Explicit boot authorization avoids an unrelated approval dialog. This
	// tests diagnostics/PATH/writer wiring, not native kernel enforcement.
	SetGodModeAvailable(true)
	cfg.Sandbox.GodMode = true
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	al.SetAllowGodMode(true)
	t.Cleanup(al.Close)
	return al
}

func p8GateRunBothTools(t *testing.T, agent *AgentInstance) map[string]string {
	t.Helper()
	ctx := tools.WithAgentID(context.Background(), p8GateAgent)
	ctx = tools.WithTranscriptSessionID(ctx, "p8-wiring-session")
	// Shell builtins only; actual child PATH is observed, never a test-only
	// view/getter. No filesystem write, host interpreter or paid call occurs.
	const command = `printf 'p8-command-ok\np8-path=%s\n' "$PATH"`
	bash, found := agent.Tools.Get("bash")
	require.True(t, found, "real bash must be registered")
	bashResult := bash.Execute(ctx, map[string]any{"command": command})
	require.NotNil(t, bashResult)
	require.False(t, bashResult.IsError, "real bash failed: %s", bashResult.ForLLM)
	require.NotNil(t, bashResult.ExitCode, "a bash start/refusal stub is not a completed command")
	require.Equal(t, 0, *bashResult.ExitCode)
	require.Contains(t, bashResult.ForLLM, "p8-command-ok\n")

	rawSetup, found := agent.Tools.Get("environment_setup")
	require.True(t, found, "real setup must be registered")
	setup, ok := rawSetup.(*tools.EnvironmentSetupTool)
	require.True(t, ok, "setup must be the production tool, got %T", rawSetup)
	done := make(chan *tools.ToolResult, 1)
	start := setup.ExecuteAsync(ctx, map[string]any{
		"command": command, "purpose": "inspect installed document runtime wiring", "scope": "workspace",
	}, func(_ context.Context, result *tools.ToolResult) { done <- result })
	require.NotNil(t, start)
	require.False(t, start.IsError, "real setup did not start: %s", start.ForLLM)
	var completion *tools.ToolResult
	select {
	case completion = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("real setup command did not complete")
	}
	require.NotNil(t, completion)
	require.False(t, completion.IsError, "real setup command failed: %s", completion.ForLLM)
	require.Contains(t, completion.ForLLM, "finished (exit code 0)")
	require.Contains(t, completion.ForLLM, "p8-command-ok\n")
	return map[string]string{"bash": bashResult.ForLLM, "setup": completion.ForLLM}
}

func p8GateAssertPath(t *testing.T, result, bin string, present bool) {
	t.Helper()
	// Both completed tool results carry the actual child output as text.
	// No environment getter, JSON reinterpretation or source-text scan.
	var paths []string
	for _, line := range strings.Split(result, "\n") {
		if path, found := strings.CutPrefix(line, "p8-path="); found {
			paths = append(paths, path)
		}
	}
	require.Len(t, paths, 1, "completed real child must emit exactly one PATH marker: %s", result)
	assert.Equal(t, present, containsPathEntry(paths[0], bin),
		"packaged bin exposure in actual child PATH must match the write-authority decision: %s", result)
}

func containsPathEntry(path, target string) bool {
	for _, entry := range filepath.SplitList(path) {
		if entry == target {
			return true
		}
	}
	return false
}
