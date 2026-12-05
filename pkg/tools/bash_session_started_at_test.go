package tools

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Oracle: DECISION-fc.md D2/D4 T2. Exercise the real tool and OS process;
// checking a hand-built ExecResponse would never test any of the four writers.
func TestBash_BackgroundActionsPreserveStartedAt(t *testing.T) {
	tool, _ := newBashTool(t, false)
	ctx := WithTranscriptSessionID(bashCtx(t), t.Name())
	completed := make(chan struct{})
	started := false
	t.Cleanup(func() {
		// The manager is shared: kill only this test's owned process, never
		// other tests' sessions. Wait for actual process/pipe completion, not
		// just the early terminal-status publication.
		_, failed := tool.sessionManager.KillAllForSession(t.Name())
		assert.Zero(t, failed, "cleanup must terminate this test's background process")
		if started {
			select {
			case <-completed:
			case <-time.After(10 * time.Second):
				t.Error("cleanup: background completion callback did not settle after killing the owned session")
			}
		}
	})

	// Keep the process alive across all four actions; this is not a timing
	// performance assertion. Use the native sleep on every supported OS.
	command := "sleep 600"
	if runtime.GOOS == "windows" {
		command = "Start-Sleep -Seconds 600"
	}
	before := time.Now().Unix()
	dispatch := tool.ExecuteAsync(ctx, map[string]any{
		"command":           command,
		"run_in_background": true,
		"timeout_seconds":   float64(60),
	}, func(context.Context, *ToolResult) { close(completed) })
	after := time.Now().Unix()
	started = !dispatch.IsError
	require.False(t, dispatch.IsError, "real background dispatch must succeed: %s", dispatch.ForLLM)

	var launch map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(dispatch.ForLLM), &launch), "dispatch must be JSON")
	var sessionID string
	require.NoError(t, json.Unmarshal(launch["sessionId"], &sessionID))
	require.NotEmpty(t, sessionID, "instrument: dispatch really created a session we can poll/read/kill")

	// Cross a Unix-second boundary before later actions. Otherwise a broken
	// writer that substitutes time.Now().Unix() could accidentally equal the
	// dispatch stamp and survive this invariant test.
	timer := time.NewTimer(time.Until(time.Unix(after+1, 0)))
	<-timer.C

	outputs := make([]struct {
		action string
		result *ToolResult
		status string
	}, 0, 4)
	outputs = append(outputs, struct {
		action string
		result *ToolResult
		status string
	}{"dispatch", dispatch, "running"})
	for _, action := range []string{"poll", "read", "kill"} {
		result := tool.Execute(ctx, map[string]any{"action": action, "session_id": sessionID})
		status := "running"
		if action == "kill" {
			status = "killed"
		}
		outputs = append(outputs, struct {
			action string
			result *ToolResult
			status string
		}{action, result, status})
	}

	// Do not stop at the first missing stamp: all four real writer outputs
	// must be captured and checked independently on the pre-change code.
	var dispatchStart int64
	if raw, exists := launch["startedAt"]; exists {
		require.NoError(t, json.Unmarshal(raw, &dispatchStart), "dispatch startedAt must be integer Unix seconds")
	}
	for _, output := range outputs {
		t.Run(output.action, func(t *testing.T) {
			require.False(t, output.result.IsError, "%s must succeed: %s", output.action, output.result.ForLLM)
			var payload map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(output.result.ForLLM), &payload), "%s must be JSON", output.action)
			var gotID, gotStatus string
			require.NoError(t, json.Unmarshal(payload["sessionId"], &gotID))
			require.NoError(t, json.Unmarshal(payload["status"], &gotStatus))
			assert.Equal(t, sessionID, gotID, "%s must address the same real session", output.action)
			assert.Equal(t, output.status, gotStatus, "%s must report the session lifecycle, not just tool-call success", output.action)
			if output.status == "running" {
				assert.NotContains(t, payload, "exitCode", "D2 preserves omitempty: no exitCode while running")
				assert.NotContains(t, payload, "output", "D2 preserves omitempty: this sleeping process has no output")
			}
			require.Contains(t, payload, "startedAt", "DECISION-fc.md D2: %s must carry the actual command start; got %s", output.action, output.result.ForLLM)
			var start int64
			require.NoError(t, json.Unmarshal(payload["startedAt"], &start), "%s startedAt must be integer Unix seconds", output.action)
			assert.GreaterOrEqual(t, start, before, "%s start cannot precede dispatch", output.action)
			assert.LessOrEqual(t, start, after, "%s start cannot be regenerated at action time", output.action)
			assert.Equal(t, dispatchStart, start, "D2: every action must preserve exactly the dispatch start")
		})
	}

	t.Run("all_four_outputs_validate_against_contract", func(t *testing.T) {
		schema := fcBashSessionResultSchema(t)
		// Instrument: ensure we did not accidentally compile a permissive
		// catch-all or the enclosing frame instead of the new result schema.
		err := schema.Validate(map[string]any{"sessionId": sessionID, "status": "running", "startedAt": 0})
		var validationError *jsonschema.ValidationError
		require.ErrorAs(t, err, &validationError, "D1 minimum:1 must reject a zero timestamp")
		for _, output := range outputs {
			t.Run(output.action, func(t *testing.T) {
				var payload any
				require.NoError(t, json.Unmarshal([]byte(output.result.ForLLM), &payload))
				require.NoError(t, schema.Validate(payload), "%s ForLLM must satisfy BashSessionResult: %s", output.action, output.result.ForLLM)
			})
		}
	})
}

// Same real-contract fragment-validation boundary as the gateway's
// validateFixtureAgainstAsyncAPISchema. Register the parsed YAML resource
// directly; BashSessionResult has no external refs. net/url also keeps the
// file URL portable on Windows and on checkout paths containing spaces.
func fcBashSessionResultSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	require.True(t, ok, "locate the checked-out contract")
	path := filepath.Join(filepath.Dir(source), "..", "..", "contracts", "asyncapi.yaml")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var contract any
	require.NoError(t, yaml.Unmarshal(raw, &contract))
	path = filepath.ToSlash(path)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	resource := (&url.URL{Scheme: "file", Path: path}).String()
	compiler := jsonschema.NewCompiler()
	require.NoError(t, compiler.AddResource(resource, contract))
	schema, err := compiler.Compile(resource + "#/components/schemas/BashSessionResult")
	if err != nil {
		t.Fatalf("BLOCKED: BashSessionResult schema not implemented — required by DECISION-fc.md D1/D4 T2: %v", err)
	}
	return schema
}
