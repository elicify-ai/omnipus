package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// Observe the actual HTTP answer, durable task contents and the original
// waiter's outcome; no browser is needed to
// exercise this ordering boundary.
func TestLoginApproval2305_ClosedRequestDistinguishesSavedApproval(t *testing.T) {
	const saved = "The approval is saved for later runs of this task. This request was already closed."
	for _, tc := range []struct {
		name       string
		closeEarly bool
		want       string
		writes     int32
	}{
		{"closes_after_save", false, saved, 1},
		{"closed_before_save", true, "approval already resolved", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertClosedLoginApproval2305(t, tc.closeEarly, tc.want, tc.writes)
		})
	}
}

func assertClosedLoginApproval2305(t *testing.T, closeEarly bool, want string, wantWrites int32) {
	t.Helper()
	const sessionID = "approval-save-order-test"
	const closeReason = "session canceled"
	type saveBoundary struct {
		path string
		reg  *approvalRegistryV2
	}
	var target atomic.Pointer[saveBoundary]
	var writes, closedByWriter atomic.Int32
	original := gatewayTaskAtomicWriter
	require.NotNil(t, original)
	gatewayTaskAtomicWriter = func(path string, data []byte, mode os.FileMode) error {
		if err := original(path, data, mode); err != nil {
			return err
		}
		if fixture := target.Load(); fixture != nil && path == fixture.path {
			writes.Add(1)
			if !closeEarly {
				closedByWriter.Add(int32(fixture.reg.cancelAllPendingForSession(sessionID, closeReason)))
			}
		}
		return nil
	}
	t.Cleanup(func() { gatewayTaskAtomicWriter = original })

	h := loginWaitHarness2305(t, l11263Script())
	taskID := h.createTask(t, "").Id
	setting := patchTask(t, h.api, taskID, `{"ask_before_approval_steps":true}`)
	require.Equal(t, http.StatusOK, setting.Code, "setup: the task has Auto off: %s", setting.Body.String())
	site, err := credentials.WebsiteOf("https://login.example.test/")
	require.NoError(t, err)
	version := seedWaitLogin2305(t, h.api.credStore, l11263Agent, site, "close-order")
	entry, accepted := h.reg.requestApproval("save-order-call", "browser_type", loginBrowserScriptArgs2305(),
		l11263Agent, sessionID, "save-order-turn", approvalExtras{
			TaskRun: true,
			Login:   &agent.TaskLoginApproval{TaskID: taskID, Reference: version},
		})
	require.True(t, accepted)
	require.True(t, h.reg.isPending(entry.ApprovalID))
	target.Store(&saveBoundary{path: filepath.Join(h.api.taskStore.Dir(), taskID+".json"), reg: h.reg})
	if closeEarly {
		require.Equal(t, 1, h.reg.cancelAllPendingForSession(sessionID, closeReason))
	}

	response := answerLoginCard2305(h, entry.ApprovalID, "allow_once", false)
	require.Equal(t, http.StatusGone, response.Code)
	var reply gen.ErrorResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &reply))
	require.Equal(t, want, reply.Error)
	require.Equal(t, wantWrites, writes.Load(), "pre-save closure does not rewrite the task")
	require.Equal(t, wantWrites, closedByWriter.Load(), "post-save closure canceled the exact pending request")
	require.False(t, h.reg.isPending(entry.ApprovalID))
	select {
	case outcome := <-entry.resultCh:
		require.False(t, outcome.Approved, "the already closed call must not be approved")
		require.Equal(t, closeReason, outcome.Reason)
	default:
		t.Fatal("the waiting call did not get its cancellation")
	}
	select {
	case <-entry.resultCh:
		t.Fatal("the late answer delivered a second outcome to the closed call")
	default:
	}
	persisted, err := task.New(h.api.taskStore.Dir()).Get(taskID)
	require.NoError(t, err)
	if closeEarly {
		require.Empty(t, persisted.ApprovedLogins)
	} else {
		require.Len(t, persisted.ApprovedLogins, 1)
		require.True(t, persisted.ApprovedLogins[0].Reference == version, "the exact task approval is durable")
	}
}
