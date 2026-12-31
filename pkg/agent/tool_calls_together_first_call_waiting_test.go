package agent

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// #2486 R3 / Chief Architect's 2026-12-30 ruling: waiting input does not
// skip call one, but it does skip the rest of the answer. Stop still wins.
func TestToolCallsTogether_FirstCallRunsWithWaitingMessageUnlessStopped(t *testing.T) {
	const first, second, third = "first-write", "second-write", "third-write"
	const content = "first tool ran"
	const skipped = "Skipped due to queued user message."
	calls := []providers.ToolCall{
		autoToolCall(first, "write_file", `{"path":"first.txt","content":"first tool ran"}`),
		autoToolCall(second, "write_file", `{"path":"second.txt","content":"second tool ran"}`),
		autoToolCall(third, "write_file", `{"path":"third.txt","content":"third tool ran"}`),
	}
	for _, row := range []struct {
		name       string
		calls      []providers.ToolCall
		stop       bool
		wantStarts []string
	}{
		{name: "single_call_runs", calls: calls[:1], wantStarts: []string{first}},
		{name: "stop_prevents_first_call", calls: calls[:1], stop: true},
		{name: "three_calls_run_first_and_skip_rest", calls: calls, wantStarts: []string{first}},
	} {
		t.Run(row.name, func(t *testing.T) {
			provider := &truncationScriptedProvider{steps: []truncationScriptStep{
				{finishReason: "tool_calls", toolCalls: row.calls},
				{finishReason: "stop", content: "I received your follow-up."},
			}}
			al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
				cfg.Sandbox.ToolPolicies = map[string]string{"write_file": "allow"}
				offerToolLevels(cfg, "write_file")
			})
			inst, ok := al.GetRegistry().GetAgent("mia")
			require.True(t, ok, "fixture: chat agent registered")
			tool, found := inst.Tools.Get("write_file")
			require.True(t, found, "fixture: write_file registered")
			require.IsType(t, &tools.WriteFileTool{}, tool, "exercise the real file-writing body")
			require.Equal(t, "allow", al.ResolveApprovalToolPolicy(inst.ID, "write_file"))

			const channel = "webchat"
			ws := testHarnessWorkspaceMembershipID
			workDir, err := workspace.SafeWorkDir(omnipusHome(), ws)
			require.NoError(t, err)
			require.NoError(t, os.MkdirAll(workDir, 0o700))
			store := al.GetSessionStore()
			meta, err := store.NewSession(session.SessionTypeChat, channel, inst.ID)
			require.NoError(t, err)
			sid := meta.ID
			require.NoError(t, store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))

			var mu sync.Mutex
			var starts []string
			var queued bool
			al.SetEventSyncTap(func(event Event) {
				switch p := event.Payload.(type) {
				case ToolExecStartPayload:
					if p.SessionID == sid {
						mu.Lock()
						starts = append(starts, string(p.ToolCallID))
						mu.Unlock()
					}
				case LLMResponsePayload:
					if event.Meta.SessionKey != sid || p.ToolCalls == 0 {
						return
					}
					// The answer has arrived; the synchronous tap returns before
					// the real dispatcher can reserve or start any of its calls.
					require.False(t, queued, "fixture: exactly one tool-call answer")
					require.Equal(t, len(row.calls), p.ToolCalls, "fixture: the complete answer is ready")
					_, status, enqueueErr := al.enqueueHumanSteeringMessage(sid, inst.ID, providers.Message{Role: "user", Content: "Change course."}, "")
					require.NoError(t, enqueueErr)
					require.Equal(t, EnqueueStatusNormal, status)
					require.Equal(t, 1, al.pendingSteeringCountForScope(sid), "fixture: the new user message is waiting before dispatch")
					queued = true
					if row.stop {
						out, stopErr := al.RequestCancel(t.Context(), CancelScope{SessionID: sid, TurnOnly: true},
							CancelCanceller{UserID: "fixture-person", Channel: "web"}, CancelHooks{})
						require.NoError(t, stopErr)
						require.True(t, out.Fired, "fixture: Stop was accepted before the first call")
					}
				}
			})
			t.Cleanup(func() { al.SetEventSyncTap(nil) })

			_, err = al.runAgentLoop(t.Context(), inst, processOptions{
				SessionKey: sid, Channel: channel, ChatID: sid, WorkspaceID: ws,
				UserMessage: "Write the requested files.", DefaultResponse: defaultResponse,
				TranscriptSessionID: sid, TranscriptStore: store,
			})
			require.NoError(t, err)
			require.True(t, queued, "fixture: the message must have been queued during the answer")
			mu.Lock()
			gotStarts := append([]string(nil), starts...)
			mu.Unlock()
			require.Equal(t, row.wantStarts, gotStarts, "only the permitted calls may start, exactly once")

			firstBytes, err := os.ReadFile(filepath.Join(workDir, "first.txt"))
			if row.stop {
				require.ErrorIs(t, err, os.ErrNotExist, "Stop prevents the first call's filesystem effect")
				return
			}
			require.NoError(t, err, "waiting input must not prevent the first call from writing")
			require.Equal(t, content, string(firstBytes))
			if len(row.calls) == len(calls) {
				for _, file := range []string{"second.txt", "third.txt"} {
					_, err := os.Stat(filepath.Join(workDir, file))
					require.ErrorIs(t, err, os.ErrNotExist, "skipped call must not create %s", file)
				}
				requests := provider.Requests()
				require.Len(t, requests, 2, "one tool-call answer and one continuation")
				var later []providers.Message
				for _, msg := range requests[1] {
					if msg.Role == "tool" && msg.ToolCallID != first {
						later = append(later, msg)
					}
				}
				require.Equal(t, []providers.Message{
					{Role: "tool", ToolCallID: second, Content: skipped},
					{Role: "tool", ToolCallID: third, Content: skipped},
				}, later, "the model receives one steering skip per later call, in answer order")
			}
		})
	}
}
