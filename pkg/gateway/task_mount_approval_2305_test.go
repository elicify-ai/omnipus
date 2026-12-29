package gateway

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// S-81 / FR-036: the checked task connects a folder only after approval.
func TestTaskFolderApproval_ScheduledWithBoxOn(t *testing.T) {
	for _, row := range []struct {
		name, answer string
		connected    bool
	}{
		{"no", "deny", false},
		{"yes", "allow_once", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			const alias, file, contents = "project-notes", "notes.txt", "Project notes fixture\n"
			const mountCall, nextCall = "mount-folder", "read-run-task"
			folder := filepath.Join(t.TempDir(), alias)
			require.NoError(t, os.Mkdir(folder, 0o700))
			target, err := filepath.EvalSymlinks(folder)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(target, file), []byte(contents), 0o600))
			args := map[string]any{"host_path": target, "reason": "Edit the project's notes in this folder."}
			taskArgs := map[string]any{"fields": []any{"title"}} // The task ID is always in the projection.
			model := l11263Script(l11263Call(mountCall, "request_mount", args), l11263Call(nextCall, "get_task", taskArgs), l11263Claim())
			h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: model}, func(cfg *config.Config) {
				cfg.Sandbox.ToolPolicies["request_mount"] = "ask"
				cfg.Sandbox.ToolPolicies["get_task"] = "allow"
				offerToolLevels(cfg, "request_mount", "get_task")
				cfg.Gateway.Users = []config.UserConfig{{Username: "mia"}}
			})
			h.api.approvalReg = h.reg
			inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
			require.True(t, ok)
			mount, ok := inst.Tools.Get("request_mount")
			require.True(t, ok, "the assigned agent must have the registered mount tool")
			require.IsType(t, &tools.RequestMountTool{}, mount)
			id := checkedRecoveryTask2305(t, h)
			taskArgs["task_id"] = id
			assertTaskFolder2305(t, h, target, alias, file, contents, false)
			armLoginTask2305(t, h, id, newCalendarScheduler2305(t, h))
			runChat := h.awaitTaskRunSession(t, id)
			h.requireTaskOrigin(t, runChat)
			entry := awaitTaskCard2305(t, h, model, mountCall, "request_mount")
			var frames []gen.ToolApprovalRequiredFrame
			require.Eventually(t, func() bool {
				frames = append(frames, takeMountApprovalFrames2305(t, h)...)
				return len(frames) != 0
			}, 5*time.Second, 10*time.Millisecond, "the request must reach the run chat as a card")
			require.Len(t, frames, 1)
			frame := frames[0]
			require.Equal(t, entry.ApprovalID, frame.ApprovalId)
			require.Equal(t, mountCall, frame.ToolCallId)
			require.Equal(t, "request_mount", frame.ToolName)
			require.Equal(t, args, frame.Args, "the person sees the exact folder and reason")
			require.Equal(t, runChat, frame.SessionId)
			if frame.RootSessionId != nil {
				require.Equal(t, runChat, *frame.RootSessionId, "the card is not sent to another chat")
			}
			h.awaitApprovalWaits(t, entry)
			assertTaskFolder2305(t, h, target, alias, file, contents, false)
			stored, err := h.api.taskStore.Get(id)
			require.NoError(t, err)
			require.Equal(t, task.StatusInProgress, stored.Status)
			_, continued := model.result(mountCall)
			require.False(t, continued, "the call has not reached the model before the person's answer")
			answerTaskCard2305(t, h, entry.ApprovalID, row.answer, http.StatusOK)
			result := requireToolReceipt2305(t, model, mountCall)
			if !row.connected {
				requireUserDenied2305(t, result)
			}
			var next map[string]any
			require.NoError(t, json.Unmarshal([]byte(requireToolReceipt2305(t, model, nextCall)), &next))
			require.Equal(t, id, next["id"], "the original run continues")
			h.awaitTaskAnswered(t, id)
			h.requireOneApprovalEntryTotal(t)
			require.Empty(t, takeMountApprovalFrames2305(t, h), "no second card is sent for this run")
			assertTaskFolder2305(t, h, target, alias, file, contents, row.connected)
		})
	}
}

func takeMountApprovalFrames2305(t *testing.T, h *l11263Harness) []gen.ToolApprovalRequiredFrame {
	t.Helper()
	var frames []gen.ToolApprovalRequiredFrame
	for {
		select {
		case raw := <-h.tab.sendCh:
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(raw, &fields))
			var kind string
			require.NoError(t, json.Unmarshal(fields["type"], &kind))
			if kind == string(gen.WsFrameTypeToolApprovalRequired) {
				var frame gen.ToolApprovalRequiredFrame
				require.NoError(t, json.Unmarshal(raw, &frame))
				frames = append(frames, frame)
			}
		default:
			return frames
		}
	}
}

func assertTaskFolder2305(t *testing.T, h *l11263Harness, target, alias, file, contents string, connected bool) {
	t.Helper()
	listed := getWorkspaceMounts(t, h.api, testHarnessWorkspaceMembershipID)
	link := filepath.Join(h.workDir, alias)
	original, err := os.ReadFile(filepath.Join(target, file))
	require.NoError(t, err)
	require.Equal(t, contents, string(original))
	if !connected {
		require.Nil(t, listed.Mounts, "there is no folder in the mounted-folders list")
		_, statErr := os.Lstat(link)
		require.ErrorIs(t, statErr, fs.ErrNotExist, "not even a dangling workspace link may exist")
		return
	}
	require.NotNil(t, listed.Mounts)
	require.Len(t, *listed.Mounts, 1)
	folder := (*listed.Mounts)[0]
	require.Equal(t, alias, folder.Name)
	require.Equal(t, target, folder.HostPath)
	require.NotNil(t, folder.Status)
	require.Equal(t, gen.WorkspaceMountsStatusOk, *folder.Status)
	opened, err := filepath.EvalSymlinks(link)
	require.NoError(t, err)
	require.Equal(t, target, opened, "the workspace link points to the exact approved folder")
	viaLink, err := os.ReadFile(filepath.Join(link, file))
	require.NoError(t, err)
	require.Equal(t, contents, string(viaLink))
}
