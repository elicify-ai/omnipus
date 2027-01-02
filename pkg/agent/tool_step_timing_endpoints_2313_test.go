//go:build darwin || linux

package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #2313 AC-9/F6: carry the actual admitted start across settlement, and
// mark the duration measured only when the invocation actually finishes.
func Test2313ToolStepTimingEndpoints(t *testing.T) {
	const finished = "timing fixture turn complete"
	t.Run("completed_native_call_preserves_measured_endpoints", func(t *testing.T) {
		provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			autoToolCall(string(uat6cCall), "bash", `{"command":"printf endpoint-sync-2313"}`),
		}).WithText(finished)
		al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
			cfg.Sandbox.ToolPolicies = map[string]string{"bash": "allow"}
		})
		inst, ok := al.GetRegistry().GetAgent("mia")
		require.True(t, ok)
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{GlobalPolicies: map[string]config.ToolPolicy{"bash": "allow"}, Policies: map[string]config.ToolPolicy{"bash": "allow"}})
		realBash, ok := inst.Tools.Get("bash")
		require.True(t, ok)
		require.IsType(t, &tools.ExecTool{}, realBash)
		release := make(chan struct{})
		paused := &uat6cChiefPausedBash{Tool: realBash, entered: make(chan map[string]any, 1), release: release}
		inst.Tools.RegisterReplacing(paused)
		sub, unsubscribe := parityS022SubscribeCalls(al)
		defer unsubscribe()

		beforeTurn := time.Now()
		sid, result, unblock := uat6cChiefStartTurn(t, al, release)
		require.Equal(t, map[string]any{"command": "printf endpoint-sync-2313"}, uat6cReceive(t, paused.entered, "native bash invocation"))
		atDispatch := time.Now()
		store := al.GetSessionStore()
		_, running := uat6cOnlyToolSource(t, store, sid)
		admittedStart := uat6cStartWithin(t, running.ToolCalls, beforeTurn, atDispatch)
		require.Equal(t, "running", running.ToolCalls[0].Status)
		assert.False(t, running.ToolCalls[0].DurationMeasured, "a running call has no end yet")

		unblock()
		got := uat6cReceive(t, result, "native bash turn completion")
		require.NoError(t, got.err)
		require.Equal(t, finished, got.text)
		require.Contains(t, toolResultText(t, provider, string(uat6cCall)), "endpoint-sync-2313", "the real tool returned the command's output")
		end := timing2313LiveEnd(t, sub, sid, uat6cCall)
		require.False(t, end.IsError)
		require.False(t, end.Async)

		// The physical source remains the running record. Replay resolves the
		// durable settlement effect on that source into the completed receipt.
		uat6cOnlyToolSource(t, store, sid)
		settled := toolCallsFor(t, store, sid, uat6cCall)
		require.Len(t, settled, 1)
		saved := settled[0]
		require.Equal(t, "success", saved.Status)
		require.NotNil(t, saved.StartedAt)
		assert.True(t, admittedStart.Equal(*saved.StartedAt), "settled receipt must keep the exact admitted start: want %s, got %s", admittedStart, saved.StartedAt)
		assert.Equal(t, end.Duration.Milliseconds(), saved.DurationMS, "saved duration must match the same call's live end sample")
		assert.True(t, saved.DurationMeasured, "a completed synchronous invocation must save duration_measured=true")
	})

	t.Run("background_launch_ack_is_not_measured", func(t *testing.T) {
		// Keep the child running until the receipt has been checked. Polling
		// only observes the release file; the loop limit is a self-exit fallback
		// if cleanup cannot release the child, not a timing oracle.
		const releaseFile = "timing-2313-release"
		const completionMarker = "endpoint-background-2313-released"
		command := `i=0; while [ ! -f ` + releaseFile + ` ]; do
			[ "$i" -lt 200 ] || exit 1
			i=$((i + 1))
			sleep 0.1 || exit 1
		done; printf '%s\n' ` + completionMarker
		args, err := json.Marshal(map[string]any{"command": command, "run_in_background": true, "timeout_seconds": 30})
		require.NoError(t, err)
		provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			autoToolCall(string(uat6cCall), "bash", string(args)),
		}).WithText(finished)
		home := t.TempDir()
		t.Setenv(config.EnvHome, home)
		al, mb, bash := newBashAsyncTestLoop(t, provider)
		t.Cleanup(mb.Close)
		workDir, err := workspace.EnsureWorkDir(home, testHarnessWorkspaceMembershipID)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, os.WriteFile(filepath.Join(workDir, releaseFile), nil, 0o600), "release the background child")
			if child := bash.capturedSessionID(); child != "" {
				wake := uat6cReceive(t, mb.InboundChan(), "background child completion after release")
				assert.Equal(t, "async:bash", wake.Sender.CanonicalID)
				assert.Contains(t, wake.Content, "Background session "+child+" finished (exit code 0).")
				assert.Contains(t, wake.Content, completionMarker, "child must exit naturally after observing the release file")
			}
		})
		answer, err := al.processDirectWithChannelPrimaryForTest(context.Background(), "launch the timing fixture", "timing-2313-background", "telegram", "12345")
		require.NoError(t, err)
		require.Equal(t, finished, answer)
		var ack tools.ExecResponse
		require.NoError(t, json.Unmarshal([]byte(toolResultText(t, provider, string(uat6cCall))), &ack))
		require.Equal(t, "running", ack.Status, "the model received a launch, not the child's completion")
		require.NotEmpty(t, ack.SessionID)
		require.Equal(t, bash.capturedSessionID(), ack.SessionID, "the acknowledgment belongs to a real process")
		sid := bash.capturedOwnerTranscriptSessionID()
		require.NotEmpty(t, sid)
		calls := toolCallsFor(t, al.GetSessionStore(), sid, uat6cCall)
		require.Len(t, calls, 1, "the launched call has a saved receipt before the child's completion")
		require.Equal(t, "bash", calls[0].Tool)
		assert.False(t, calls[0].DurationMeasured, "a launch acknowledgment does not measure the child's completion interval")
	})

	t.Run("pre_invoke_refusal_is_not_measured", func(t *testing.T) {
		provider := testutil.NewScenario()
		al, inst, home := officeUATB10Loop(t, provider, false)
		target := officepreview.OwnRoot(t)
		officepreview.RegisteredRendererFixture(t, home, target, true)
		path, err := filepath.EvalSymlinks(target)
		require.NoError(t, err)
		args, err := json.Marshal(map[string]any{"host_path": path, "reason": "Timing endpoint refusal fixture"})
		require.NoError(t, err)
		provider.WithToolCall("ToolSearch", `{"names":["request_mount"]}`).WithToolCalls([]providers.ToolCall{
			autoToolCall(string(uat6cCall), "request_mount", string(args)),
		}).WithText(finished)
		realMount, ok := inst.Tools.Get("request_mount")
		require.True(t, ok)
		mount, ok := realMount.(*tools.RequestMountTool)
		require.True(t, ok)
		observed := &timing2313ObservedMount{RequestMountTool: mount}
		inst.Tools.RegisterReplacing(observed)
		approver := &autoRecordingApprover{approve: true}
		al.SetToolApprover(approver)
		store := al.GetSessionStore()
		meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		answer, err := al.runAgentLoop(context.Background(), inst, processOptions{
			SessionKey: "agent:mia:session:" + meta.ID, Channel: "webchat", ChatID: meta.ID,
			WorkspaceID: "office-uat", UserInitiated: true, UserMessage: "Try the supplied mount request.",
			TranscriptSessionID: meta.ID, TranscriptStore: store,
		})
		require.NoError(t, err)
		require.Equal(t, finished, answer)
		want := officepreview.ProgramMountRefusal("PDF renderer", path)
		require.Equal(t, want, toolResultText(t, provider, string(uat6cCall)))
		require.Empty(t, approver.requests(), "the refusal happened before an approval was requested")
		require.False(t, observed.invoked.Load(), "the tool's Execute was never entered")
		calls := toolCallsFor(t, store, meta.ID, uat6cCall)
		require.Len(t, calls, 1)
		require.Equal(t, "error", calls[0].Status)
		assert.Equal(t, want, calls[0].Error)
		assert.False(t, calls[0].DurationMeasured, "settling a refusal is not measuring an invocation")
	})
}

// Observe Execute without replacing the real tool's CheckBeforeApproval.
// Execute, if reached in a regression, still goes through the real tool.
type timing2313ObservedMount struct {
	*tools.RequestMountTool
	invoked atomic.Bool
}

func (m *timing2313ObservedMount) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	m.invoked.Store(true)
	return m.RequestMountTool.Execute(ctx, args)
}

func timing2313LiveEnd(t *testing.T, sub EventSubscription, sid string, callID session.ToolCallID) ToolExecEndPayload {
	t.Helper()
	// The turn has joined, and this fixture has only one call's events.
	for {
		select {
		case event, ok := <-sub.C:
			if !ok {
				t.Fatal("event subscription closed before the native tool's live end was found")
			}
			if end, ok := event.Payload.(ToolExecEndPayload); ok && end.SessionID == sid && end.ToolCallID == callID {
				return end
			}
		default:
			t.Fatal("missing live end for the completed native tool call")
		}
	}
}
