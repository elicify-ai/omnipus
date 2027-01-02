//go:build !windows

package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

var starts2486ThreeCalls = [3]string{"start-first", "start-second", "start-third"}

func starts2486ThreeHelpers(t *testing.T, limit int) *starts2486Rig {
	t.Helper()
	return newStarts2486Rig(t, limit,
		starts2486DelegateCall(starts2486ThreeCalls[0]),
		starts2486DelegateCall(starts2486ThreeCalls[1]),
		starts2486DelegateCall(starts2486ThreeCalls[2]),
	)
}

func starts2486Reply(t *testing.T, reply ToolExecEndPayload, callID, state string) generated.DelegateSessionResponse {
	t.Helper()
	require.Equal(t, callID, string(reply.ToolCallID), "delegate replies preserve call order")
	require.False(t, reply.IsError, "delegate %s rejected: %s", callID, reply.Result)
	header, _, _ := strings.Cut(reply.Result, "\n")
	var response generated.DelegateSessionResponse
	require.NoError(t, json.Unmarshal([]byte(header), &response))
	require.Equal(t, state, string(response.State), "reply for %s", callID)
	require.NotEmpty(t, response.SessionId, "reply must identify the launched helper")
	return response
}

// #2486 follow-on decision, case 1.
func TestParallelStarts2486_OtherCopiesRunWhileFirstGitCopyIsHeld(t *testing.T) {
	r := starts2486ThreeHelpers(t, 3)
	g := starts2486HoldFirstCopy(t, r.home)
	r.startParent(t)
	t.Cleanup(func() { _ = g.release("pass") })
	firstCopy := g.entered(t)
	var replies []ToolExecEndPayload
	deadline := time.NewTimer(starts2486Bound)
	defer deadline.Stop()
	for len(replies) < len(starts2486ThreeCalls) {
		select {
		case reply := <-r.replies:
			replies = append(replies, reply)
		case <-deadline.C:
			heldReplies := len(replies)
			require.NoError(t, g.release("pass"))
			for len(replies) < len(starts2486ThreeCalls) {
				replies = append(replies, starts2486Receive(t, r.replies, "delegate reply after releasing copy one"))
			}
			for i, reply := range replies {
				starts2486Reply(t, reply, starts2486ThreeCalls[i], "running")
			}
			t.Fatalf("first Git copy blocked the answer: %d/3 delegate replies while held; all 3 real calls reported running after releasing copy one", heldReplies)
		}
	}
	var helpers [3]string
	for i, reply := range replies {
		helpers[i] = starts2486Reply(t, reply, starts2486ThreeCalls[i], "running").SessionId
	}
	require.Equal(t, isolationCopyDir(r.home, "ws-1", helpers[0]), firstCopy, "the held Git call is for the first delegate")
	a := starts2486Receive(t, r.provider.helpers, "one unblocked helper model call")
	b := starts2486Receive(t, r.provider.helpers, "other unblocked helper model call")
	require.ElementsMatch(t, helpers[1:], []string{a, b}, "only the second and third helpers can run while the first copy is held")
	require.NoError(t, g.release("pass"))
	require.Equal(t, helpers[0], starts2486Receive(t, r.provider.helpers, "first helper after its Git copy"))
	r.endHelpers()
	starts2486WaitRuns(t, r.al)
}

// #2486 follow-on decision, case 2.
func TestParallelStarts2486_QueuesThirdInCallOrderAtLimitTwo(t *testing.T) {
	r := starts2486ThreeHelpers(t, 2)
	r.startParent(t)
	first := starts2486Reply(t, starts2486Receive(t, r.replies, "first delegate reply"), starts2486ThreeCalls[0], "running")
	second := starts2486Reply(t, starts2486Receive(t, r.replies, "second delegate reply"), starts2486ThreeCalls[1], "running")
	third := starts2486Reply(t, starts2486Receive(t, r.replies, "third delegate reply"), starts2486ThreeCalls[2], "queued")
	require.NotNil(t, third.QueuePosition)
	require.Equal(t, 1, *third.QueuePosition)
	a := starts2486Receive(t, r.provider.helpers, "first granted place reaches a helper model")
	b := starts2486Receive(t, r.provider.helpers, "second granted place reaches a helper model")
	require.ElementsMatch(t, []string{first.SessionId, second.SessionId}, []string{a, b})
	stalled, err := r.al.GetSessionLifecycleStore().Load(third.SessionId)
	require.NoError(t, err)
	require.Equal(t, session.LifecycleQueued, stalled.State)
	require.Equal(t, 2, r.al.steerAdmission().activeCount())
	require.Equal(t, 1, r.al.steerAdmission().queueLen())
	_, err = os.Lstat(isolationCopyDir(r.home, "ws-1", third.SessionId))
	require.ErrorIs(t, err, os.ErrNotExist, "queued third helper cannot create a copy yet")

	reached, err := r.al.StopDelegatedTree(first.SessionId, w1hOwner("qa-owner"))
	require.NoError(t, err)
	require.Equal(t, []string{first.SessionId}, reached)
	require.Equal(t, third.SessionId, starts2486Receive(t, r.provider.helpers, "automatic promotion into the first freed place"))
	require.True(t, wake1979SlotHeld(r.al, second.SessionId), "promotion cannot take the second helper's place")
	require.True(t, wake1979SlotHeld(r.al, third.SessionId))
	require.Equal(t, 2, r.al.steerAdmission().activeCount())
	require.Zero(t, r.al.steerAdmission().queueLen())
	t.Log("limit two: running, running, queued in place one; third entered its model after the first place was stopped")
	r.endHelpers()
	starts2486WaitRuns(t, r.al)
}

// #2486 follow-on decision, case 4.
func TestParallelStarts2486_StopAllDuringAnsweredCopyReleasesEverything(t *testing.T) {
	const callID = "held-copy-to-stop"
	r := newStarts2486Rig(t, 1, starts2486DelegateCall(callID))
	g := starts2486HoldFirstCopy(t, r.home)
	r.startParent(t)
	t.Cleanup(func() { _ = g.release("fail") })
	copyPath := g.entered(t)
	child := filepath.Base(copyPath)
	var answered bool
	select {
	case reply := <-r.replies:
		response := starts2486Reply(t, reply, callID, "running")
		require.Equal(t, child, response.SessionId)
		answered = true
	case <-time.After(starts2486Bound):
		// Stop the real child anyway, to distinguish a late reply from any cleanup defect.
	}
	require.True(t, wake1979SlotHeld(r.al, child), "a held copy was granted a place before Stop")
	inst, ok := r.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	tool, ok := inst.Tools.Get("delegate")
	require.True(t, ok)
	ctx := tools.WithWorkspaceID(tools.WithAgentID(tools.WithTranscriptSessionID(t.Context(), r.parent), testDefaultAgentID), "ws-1")
	stop := tool.Execute(ctx, map[string]any{"action": "stop_all", "session_id": child})
	require.False(t, stop.IsError, "real Stop all declined: %s", stop.ForLLM)
	if !answered {
		late := starts2486Receive(t, r.replies, "delegate reply after Stop all")
		require.Equal(t, callID, string(late.ToolCallID))
		t.Errorf("the delegate call was still waiting with Git held; it answered only after Stop all, with error=%t result=%q; want its running reply before Stop", late.IsError, late.Result)
	}
	starts2486WaitRuns(t, r.al)
	record, err := r.al.GetSessionLifecycleStore().Load(child)
	require.NoError(t, err)
	require.Equal(t, session.LifecycleStopped, record.State)
	require.Nil(t, r.al.getActiveTurnState(child), "no helper turn must remain registered")
	require.Zero(t, r.al.steerAdmission().activeCount(), "no slot can remain reserved")
	require.Zero(t, len(r.provider.helpers), "the held helper must never reach the model")
	_, err = os.Lstat(copyPath)
	require.ErrorIs(t, err, os.ErrNotExist, "the interrupted copy must leave no partial directory")
	t.Logf("Stop all settled the held copy: answered before Stop=%t, state=%s, active places=%d, no partial copy", answered, record.State, r.al.steerAdmission().activeCount())
}
