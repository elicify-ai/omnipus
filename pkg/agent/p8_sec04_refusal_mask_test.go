//go:build darwin || linux

package agent

// P8-GATE-SEC-04 (founder Q20 = A, 2026-12-06): the startup refusal reason of
// an installed document Python is masked by the registered-secret scrubber
// before it reaches a bash result or an environment_setup start/completion
// result, while an ordinary reason stays readable. Real startup in a fresh
// process (p8GateIsolatedStartup), real resolver, real bash and setup runs;
// the secret is an inert synthetic marker registered as a general credential
// only (not a connected-program token).
import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// p8Sec04Secret is a synthetic credential-shaped value; never a real secret.
const p8Sec04Secret = "sk-p8sec04-SYNTHETIC-7f3a9c2e5b1d4086"

// p8Sec04Mask is the registered-secret replacement text the gateway log uses
// (config.RegisterSensitiveValues → logger.SetSensitiveValueReplacer).
const p8Sec04Mask = "[FILTERED]"

func TestP8StartupRefusalReasonIsMaskedInToolResults(t *testing.T) {
	t.Run("secret-in-reason", func(t *testing.T) {
		// "missing" only means the shared helper writes no component: this
		// case writes its own manifest, whose trust field carries the secret
		// (an invalid value the parser quotes back in its error).
		p8GateIsolatedStartup(t, "missing", func(t *testing.T, root string) {
			p8Sec04WriteManifestWithTrust(t, root, p8Sec04Secret)
			logPath := filepath.Join(root, "gateway.log")
			require.NoError(t, logger.EnableFileLogging(logPath))
			t.Cleanup(logger.DisableFileLogging)
			al := p8Sec04Loop(t, root)
			ag, ok := al.registry.GetAgent(p8GateAgent)
			require.True(t, ok)
			require.NotNil(t, ag.DocumentRuntime)
			require.True(t, ag.DocumentRuntime.Packaged.IsZero(), "an invalid manifest must not be selected")

			results := p8Sec04RunBothTools(t, ag)
			for name, text := range results {
				assert.NotContains(t, text, p8Sec04Secret, "SEC-04: %s carries the raw registered secret", name)
			}
			for _, name := range []string{"bash.ForLLM", "setup.ForLLM"} {
				// The refusal stays visible and identifiable; only the secret goes.
				assert.Regexp(t, `Document Python is damaged \([^\n]*manifest trust`, results[name],
					"SEC-04: %s must still say the installed runtime was refused and why", name)
				assert.Contains(t, results[name], p8Sec04Mask, "SEC-04: %s must show where the secret was masked", name)
			}
			logger.DisableFileLogging()
			logs, err := os.ReadFile(logPath)
			require.NoError(t, err)
			assert.NotContains(t, string(logs), p8Sec04Secret, "the gateway log stays masked")
			assert.Contains(t, string(logs), "Document Python is damaged", "the gateway log keeps the diagnostic")
		})
	})
	t.Run("ordinary-reason-stays-readable", func(t *testing.T) {
		// A registered secret that does not occur in the reason must leave a
		// normal "damaged" refusal word for word.
		p8GateIsolatedStartup(t, "damaged", func(t *testing.T, root string) {
			al := p8Sec04Loop(t, root)
			ag, ok := al.registry.GetAgent(p8GateAgent)
			require.True(t, ok)
			results := p8Sec04RunBothTools(t, ag)
			for _, name := range []string{"bash.ForLLM", "setup.ForLLM"} {
				assert.Contains(t, results[name], "Document Python is damaged (", name)
				assert.Contains(t, results[name], "bin/python3", name)
				assert.Contains(t, results[name], "fingerprint mismatch", name)
				assert.Contains(t, results[name], "); disabled", name)
				assert.NotContains(t, results[name], p8Sec04Mask, "%s: nothing to mask in an ordinary reason", name)
			}
		})
	})
}

// p8Sec04WriteManifestWithTrust writes an otherwise well-formed documents
// manifest whose trust field is the given value.
func p8Sec04WriteManifestWithTrust(t *testing.T, install, trust string) {
	t.Helper()
	root := filepath.Join(install, "documents")
	executable := filepath.Join(root, "bin", "python3")
	require.NoError(t, os.MkdirAll(filepath.Dir(executable), 0o755))
	payload := []byte("#!/bin/sh\nprintf 'p8-inert-component-identity\\n'\n")
	require.NoError(t, os.WriteFile(executable, payload, 0o755))
	files := map[string]string{"bin/python3": "00"}
	manifest := component.Manifest{
		Schema: component.ManifestSchema, Component: component.KindDocuments,
		Version: "p8-sec04-fixture", Platform: component.Platform(),
		Executable: "bin/python3", Files: files, FileListSHA256: component.FileListDigest(files),
		Trust: trust,
	}
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, component.ManifestFile), raw, 0o644))
}

// p8Sec04Loop is p8GateLoop with the synthetic secret registered the way the
// gateway registers credentials (a general credential, not a program token):
// before the agent loop starts, as bootCredentials does ahead of
// NewAgentLoop, and again on the loop's own config so the set stays in force.
func p8Sec04Loop(t *testing.T, install string) *AgentLoop {
	t.Helper()
	t.Cleanup(logger.SetSensitiveValueReplacer(nil))
	config.DefaultConfig().RegisterSensitiveValues([]string{p8Sec04Secret})
	al := p8GateLoop(t, install, false)
	al.GetConfig().RegisterSensitiveValues([]string{p8Sec04Secret})
	require.Equal(t, p8Sec04Mask, logger.ScrubSensitiveValues(p8Sec04Secret),
		"precondition: the secret is registered with the process-wide scrubber")
	return al
}

// p8Sec04RunBothTools runs one real bash command and one real setup run to
// completion and returns every text field a person or the model can see.
func p8Sec04RunBothTools(t *testing.T, agent *AgentInstance) map[string]string {
	t.Helper()
	ctx := tools.WithAgentID(context.Background(), p8GateAgent)
	ctx = tools.WithTranscriptSessionID(ctx, "p8-sec04-session")
	const command = `printf 'p8-command-ok\n'`
	bash, found := agent.Tools.Get("bash")
	require.True(t, found)
	bashResult := bash.Execute(ctx, map[string]any{"command": command})
	require.NotNil(t, bashResult)
	require.False(t, bashResult.IsError, "real bash failed: %s", bashResult.ForLLM)

	rawSetup, found := agent.Tools.Get("environment_setup")
	require.True(t, found)
	setup, ok := rawSetup.(*tools.EnvironmentSetupTool)
	require.True(t, ok, "setup must be the production tool, got %T", rawSetup)
	done := make(chan *tools.ToolResult, 1)
	start := setup.ExecuteAsync(ctx, map[string]any{
		"command": command, "purpose": "inspect document runtime refusal masking", "scope": "workspace",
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
	return map[string]string{
		"bash.ForLLM": bashResult.ForLLM, "bash.ForUser": bashResult.ForUser,
		"setup.start.ForLLM": start.ForLLM, "setup.start.ForUser": start.ForUser,
		"setup.ForLLM": completion.ForLLM, "setup.ForUser": completion.ForUser,
	}
}
