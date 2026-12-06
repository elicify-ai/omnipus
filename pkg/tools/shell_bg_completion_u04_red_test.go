package tools

import (
	"context"
	"encoding/json"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// P6 hands-on U-04 (validator-confirmed FAIL). Oracle: DV-R4 and
// docs/using-omnipus-ui.md ("A completion saved as an error appears as the
// centred error notice ... An intentional cancellation is not marked as an
// error"; "an ending with a non-zero exit code, a timeout or a stop is
// delivered live as well, with its own outcome wording"). A session the agent
// ends on purpose with action=kill is an intentional cancellation: its
// completion result must not be an error, because IsError is what the
// transcript writer turns into the saved status "error" and the red notice.
// Non-zero exits and timeouts stay errors. Real tool, real OS process; only
// the completion callback is observed.

// runBackgroundToCompletion starts a real background command, optionally
// applies `act` once it is running, and returns the completion result the
// callback delivered plus the session id.
func runBackgroundToCompletion(t *testing.T, command string, timeout float64, act func(tool *ExecTool, ctx context.Context, sessionID string)) (*ToolResult, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell commands")
	}
	tool, _ := newBashTool(t, false)
	ctx := WithTranscriptSessionID(bashCtx(t), t.Name())
	done := make(chan *ToolResult, 1)
	t.Cleanup(func() { _, _ = tool.sessionManager.KillAllForSession(t.Name()) })

	dispatch := tool.ExecuteAsync(ctx, map[string]any{
		"command":           command,
		"run_in_background": true,
		"timeout_seconds":   timeout,
	}, func(_ context.Context, r *ToolResult) { done <- r })
	require.False(t, dispatch.IsError, "instrument: real background dispatch must succeed: %s", dispatch.ForLLM)
	var launch struct {
		SessionID string `json:"sessionId"`
	}
	require.NoError(t, json.Unmarshal([]byte(dispatch.ForLLM), &launch))
	require.NotEmpty(t, launch.SessionID)

	if act != nil {
		act(tool, ctx, launch.SessionID)
	}
	select {
	case r := <-done:
		require.NotNil(t, r)
		return r, launch.SessionID
	case <-time.After(30 * time.Second):
		t.Fatal("background completion callback never fired")
		return nil, ""
	}
}

func TestP6U04_AgentKilledBackgroundSessionIsNotAnErrorCompletion(t *testing.T) {
	completion, sid := runBackgroundToCompletion(t, "sleep 600", 120, func(tool *ExecTool, ctx context.Context, sid string) {
		kill := tool.Execute(ctx, map[string]any{"action": "kill", "session_id": sid})
		require.False(t, kill.IsError, "instrument: the kill action itself succeeds: %s", kill.ForLLM)
		var st struct {
			Status string `json:"status"`
		}
		require.NoError(t, json.Unmarshal([]byte(kill.ForLLM), &st))
		require.Equal(t, "killed", st.Status, "instrument: this is the intentional-kill path the tool card shows as Stopped")
	})
	assert.Contains(t, completion.ForUser, sid, "the notice names the session")
	assert.False(t, completion.IsError,
		"an intentional kill requested by the agent is not an error: IsError drives the saved status \"error\" and the red centred notice (DV-R4). got ForUser=%q", completion.ForUser)
}

// Guards: the documented error endings must stay errors.
func TestP6U04_NonZeroExitCompletionStaysAnError(t *testing.T) {
	completion, _ := runBackgroundToCompletion(t, "exit 3", 60, nil)
	assert.True(t, completion.IsError, "a non-zero exit stays an error (documented): %q", completion.ForUser)
	assert.Contains(t, completion.ForUser, "exit code 3")
}

func TestP6U04_TimeoutCompletionStaysAnError(t *testing.T) {
	completion, _ := runBackgroundToCompletion(t, "sleep 600", 1, nil)
	assert.True(t, completion.IsError, "a timeout stays an error (documented): %q", completion.ForUser)
	assert.Contains(t, completion.ForUser, "timed out")
}

// Control against an over-broad fix: a clean exit is still a plain success.
func TestP6U04_CleanExitCompletionIsNotAnError(t *testing.T) {
	completion, _ := runBackgroundToCompletion(t, "exit 0", 60, nil)
	assert.False(t, completion.IsError, "exit code 0 is a success: %q", completion.ForUser)
	assert.Contains(t, completion.ForUser, "exit code 0")
}
