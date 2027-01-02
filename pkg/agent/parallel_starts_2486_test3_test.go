//go:build !windows

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

const (
	starts2486Repo        = "work/proj"
	starts2486GitReason   = "qa controlled copy failure"
	starts2486CopyFailure = `The isolated copy of work/proj could not be created: "qa controlled copy failure". The helper stopped before starting; nothing was delegated.`
	starts2486Bound       = 12 * time.Second
)

type starts2486GitGate struct {
	marker, fifo string
}

func starts2486HoldFirstCopy(t *testing.T, home string) starts2486GitGate {
	t.Helper()
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	dir := t.TempDir()
	g := starts2486GitGate{marker: filepath.Join(dir, "entered"), fifo: filepath.Join(dir, "release")}
	require.NoError(t, unix.Mkfifo(g.fifo, 0o600))
	prefix := filepath.Dir(isolationCopyDir(home, "ws-1", "fixture"))
	script := fmt.Sprintf(`#!/bin/sh
set -eu
if [ "$#" -eq 4 ] && [ "$1" = init ] && [ "$2" = -q ] && [ "$3" = --template= ]; then
  case "$4" in
    '%s'/*)
      if mkdir '%s' 2>/dev/null; then
        exec 3<>'%s'
        printf '%%s\n' "$4" > '%s'
        IFS= read -r command <&3
        exec 3>&-
        if [ "$command" = fail ]; then
          printf '%%s\n' '%s' >&2
          exit 42
        fi
        [ "$command" = pass ]
      fi
    ;;
  esac
fi
exec '%s' "$@"
`, prefix, filepath.Join(dir, "claim"), g.fifo, g.marker, starts2486GitReason, realGit)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return g
}

func (g starts2486GitGate) entered(t *testing.T) string {
	t.Helper()
	var target string
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(g.marker)
		if err != nil || len(data) == 0 || data[len(data)-1] != '\n' {
			return false
		}
		target = strings.TrimSuffix(string(data), "\n")
		return true
	}, starts2486Bound, 10*time.Millisecond, "instrument: Git init must reach the fixture's copy gate")
	return target
}

func (g starts2486GitGate) release(command string) error {
	fd, err := unix.Open(g.fifo, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), g.fifo)
	_, err = fmt.Fprintln(file, command)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}

type starts2486Provider struct {
	parent          string
	calls           []providers.ToolCall
	firstParent     sync.Once
	finishParent    chan struct{}
	helpers         chan string
	releaseHelper   chan struct{}
	afterParentTurn <-chan struct{}
	wokenInputs     chan []providers.Message
}

func (p *starts2486Provider) Chat(ctx context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	id := tools.ToolTranscriptSessionID(ctx)
	if id == p.parent {
		first := false
		p.firstParent.Do(func() { first = true })
		if first {
			return &providers.LLMResponse{FinishReason: "tool_calls", ToolCalls: p.calls}, nil
		}
		select {
		case <-p.afterParentTurn:
			select {
			case p.wokenInputs <- append([]providers.Message(nil), messages...):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		default:
		}
		select {
		case <-p.finishParent:
			return &providers.LLMResponse{FinishReason: "stop", Content: "QA parent done"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	select {
	case p.helpers <- id:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-p.releaseHelper:
		return &providers.LLMResponse{FinishReason: "stop", Content: "QA helper done"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (*starts2486Provider) GetDefaultModel() string { return "qa-starts" }

type starts2486Rig struct {
	home, parent          string
	al                    *AgentLoop
	provider              *starts2486Provider
	replies               chan ToolExecEndPayload
	endParent, endHelpers func()
}

func newStarts2486Rig(t *testing.T, limit int, calls ...providers.ToolCall) *starts2486Rig {
	t.Helper()
	home, ws := iso1979Home(t)
	iso1979Repo(t, filepath.Join(ws, starts2486Repo))
	stubMemory(t, false, true)
	cfg, _ := baseLoopDenialTestConfig(t)
	cfg.Performance.MaxParallelAgents = limit
	cfg.Sandbox.ToolPolicies = map[string]string{"delegate": "allow"}
	offerToolLevels(cfg, "delegate")
	edges := workspace.SelfEdgeSeedRows([]string{testDefaultAgentID}, nil, cfg.SelfEdgeExcludeAgentIDSet(), delegationDepthBound(cfg.Performance, "parallel starts fixture"))
	require.Len(t, edges, 1, "fixture: ordinary workspace self-delegation rule")
	require.NoError(t, workspace.SaveDelegation(home, "ws-1", edges))
	p := &starts2486Provider{calls: calls, finishParent: make(chan struct{}), helpers: make(chan string, 8), releaseHelper: make(chan struct{})}
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustNewAgentLoop(t, cfg, msgBus, p)
	t.Cleanup(al.Close)
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(home, "session_messages")), session.NewLifecycleStore(filepath.Join(home, "session_lifecycle")))
	pwWireRuntime(t, al)
	parent := newTestSteeringSession(t, al, "ws-1")
	p.parent = parent
	require.Equal(t, "allow", al.ResolveApprovalToolPolicy(testDefaultAgentID, "delegate"), "fixture: normal delegate policy")
	replies := make(chan ToolExecEndPayload, 16)
	al.SetEventSyncTap(func(event Event) {
		if payload, ok := event.Payload.(ToolExecEndPayload); ok && payload.SessionID == parent {
			replies <- payload
		}
	})
	endParent := sync.OnceFunc(func() { close(p.finishParent) })
	endHelpers := sync.OnceFunc(func() { close(p.releaseHelper) })
	t.Cleanup(endHelpers)
	t.Cleanup(endParent)
	return &starts2486Rig{home: home, parent: parent, al: al, provider: p, replies: replies, endParent: endParent, endHelpers: endHelpers}
}

func (r *starts2486Rig) startParent(t *testing.T) <-chan error {
	t.Helper()
	inst, ok := r.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := r.al.runAgentLoop(ctx, inst, processOptions{
			SessionKey: r.parent, Channel: "webchat", ChatID: r.parent, WorkspaceID: "ws-1",
			UserMessage: "Start the requested work.", DefaultResponse: defaultResponse,
			TranscriptSessionID: r.parent, TranscriptStore: r.al.GetSessionStore(),
		})
		done <- err
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		r.endParent()
		starts2486Receive(t, done, "parent turn teardown")
	})
	return done
}

func starts2486Receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(starts2486Bound):
		t.Fatalf("deadlock bound: %s did not arrive", what)
		var zero T
		return zero
	}
}

func starts2486DelegateCall(id string) providers.ToolCall {
	return autoToolCall(id, "delegate", fmt.Sprintf(`{"action":"run","agent_id":%q,"task":%q,"isolation":{"repo":%q}}`, testDefaultAgentID, id, starts2486Repo))
}

func (r *starts2486Rig) occupyPlace(t *testing.T) string {
	t.Helper()
	launcher := NewSteerLauncher(r.al)
	launch, err := launcher.Launch(t.Context(), steer.LaunchRequest{
		SteeringSessionID: newTestSteeringSession(t, r.al, "ws-1"), TargetAgentID: testDefaultAgentID, Task: "occupy the place",
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "occupier"},
	})
	require.NoError(t, err)
	dispatch, err := launcher.Dispatch(t.Context(), launch.SessionID, launch.Generation)
	require.NoError(t, err)
	require.Equal(t, steer.DispatchRunning, dispatch.State)
	require.Equal(t, launch.SessionID, starts2486Receive(t, r.provider.helpers, "occupier model call"))
	return launch.SessionID
}

func starts2486WaitRuns(t *testing.T, al *AgentLoop) {
	t.Helper()
	done := make(chan struct{})
	go func() { al.steerAdmission().turns.Wait(); close(done) }()
	starts2486Receive(t, done, "steered run settlement")
}

// #2486 follow-on decision, case 3; delegation-isolated-workspace-spec.md D-A2.
func TestParallelStarts2486_CopyFailureAfterDelegateReply(t *testing.T) {
	for _, row := range []struct {
		name                                 string
		queued, endParent, refuseOutcomeSave bool
	}{
		{name: "admitted_parent_live"},
		{name: "admitted_parent_finished", endParent: true},
		{name: "queued_control_parent_finished", queued: true, endParent: true},
		{name: "queued_refusal_outcome_cannot_be_saved", queued: true, endParent: true, refuseOutcomeSave: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			starts2486CopyFailureRow(t, row.queued, row.endParent, row.refuseOutcomeSave)
		})
	}
}

func starts2486CopyFailureRow(t *testing.T, queued, endParent, refuseOutcomeSave bool) {
	t.Helper()
	const callID = "copy-failure-2486"
	r := newStarts2486Rig(t, 1, starts2486DelegateCall(callID))
	parentEnded := make(chan struct{})
	r.provider.afterParentTurn = parentEnded
	r.provider.wokenInputs = make(chan []providers.Message, 8)
	wake1979Run(t, r.al)
	g := starts2486HoldFirstCopy(t, r.home)
	var occupier string
	if queued {
		occupier = r.occupyPlace(t)
	}
	done := r.startParent(t)
	t.Cleanup(func() { _ = g.release("fail") })
	var reply ToolExecEndPayload
	var target string
	answeredWhileHeld := true
	if queued {
		reply = starts2486Receive(t, r.replies, "queued delegate reply")
		require.NoFileExists(t, g.marker, "the queued copy must not start with the only place occupied")
	} else {
		target = g.entered(t)
		select {
		case reply = <-r.replies:
		case <-time.After(starts2486Bound):
			// Unwind an inline dispatch without mistaking a timeout for proof.
			answeredWhileHeld = false
			require.NoError(t, g.release("fail"))
			reply = starts2486Receive(t, r.replies, "delegate reply after Git failure")
		}
	}
	require.Equal(t, callID, string(reply.ToolCallID))
	var response generated.DelegateSessionResponse
	header, suffix, _ := strings.Cut(reply.Result, "\n")
	require.NoError(t, json.Unmarshal([]byte(header), &response), "tool reply: %q", reply.Result)
	require.NotEmpty(t, response.SessionId)
	heldPlace := wake1979SlotHeld(r.al, response.SessionId)
	if !answeredWhileHeld {
		if reply.IsError && string(response.State) == "stopped" && suffix == starts2486CopyFailure {
			t.Errorf("delegate returned the injected D-A2 failure in its initial tool reply, state=%s error=%t suffix=%q; want a running reply before failure, then a separate exact parent notice", response.State, reply.IsError, suffix)
		} else {
			t.Errorf("no running reply before Git release (deadlock bound); after release state=%s error=%t suffix=%q; no confirmed inline D-A2 witness", response.State, reply.IsError, suffix)
		}
	} else if queued {
		require.False(t, reply.IsError, "%s", reply.Result)
		require.Equal(t, "queued", string(response.State))
		require.NotNil(t, response.QueuePosition)
		require.Equal(t, 1, *response.QueuePosition)
	} else {
		require.False(t, reply.IsError, "%s", reply.Result)
		require.Equal(t, "running", string(response.State))
		require.True(t, heldPlace, "the successful reply must refer to a taken place")
	}
	if endParent {
		r.endParent()
		require.NoError(t, starts2486Receive(t, done, "original parent turn completion"))
		require.Nil(t, r.al.getActiveTurnState(r.parent), "the original parent turn must have ended")
		close(parentEnded)
		require.Empty(t, r.provider.wokenInputs, "no new parent turn before Git is released")
	}
	if queued {
		reached, err := r.al.StopDelegatedTree(occupier, w1hOwner("qa-owner"))
		require.NoError(t, err)
		require.Equal(t, []string{occupier}, reached)
		target = g.entered(t)
	}
	require.Equal(t, isolationCopyDir(r.home, "ws-1", response.SessionId), target, "Git gate targeted the actual helper copy")
	if refuseOutcomeSave {
		starts2486RefuseIsolationOutcome(t, r.al, response.SessionId)
	}
	if answeredWhileHeld {
		if !endParent {
			require.NotNil(t, r.al.getActiveTurnState(r.parent), "parent must still be in its turn at failure injection")
		}
		require.NoError(t, g.release("fail"))
	}
	starts2486WaitRuns(t, r.al)
	record, err := r.al.GetSessionLifecycleStore().Load(response.SessionId)
	require.NoError(t, err)
	t.Logf("held reply=%t parent ended before injection=%t refused outcome save=%t child state=%s active places=%d", answeredWhileHeld, endParent && answeredWhileHeld, refuseOutcomeSave, record.State, r.al.steerAdmission().activeCount())
	assert.Equal(t, session.LifecycleFailed, record.State, "a first-copy refusal is not an intentional Stop")
	assert.Equal(t, starts2486CopyFailure, record.FailedReason, "store the exact D-A2 reason without dispatch_failed prefix")
	if refuseOutcomeSave {
		assert.Nil(t, record.Isolation, "the failure report must succeed even when there is no isolation field to save the outcome into")
	} else if assert.NotNil(t, record.Isolation) {
		assert.Equal(t, starts2486CopyFailure, record.Isolation.AdmissionOutcome, "normal outcome persistence records the exact D-A2 reason")
	}
	assert.Zero(t, r.al.steerAdmission().activeCount(), "the failed helper must give its place back")
	assert.Empty(t, r.provider.helpers, "the failed copy must never reach the helper model")
	_, err = os.Lstat(target)
	assert.ErrorIs(t, err, os.ErrNotExist, "failed partial copy must be removed")
	starts2486AssertFinalAdmissionFailure(t, r.al, r.parent, response.SessionId, starts2486CopyFailure)
	if endParent && answeredWhileHeld {
		select {
		case messages := <-r.provider.wokenInputs:
			count := 0
			for _, input := range messages {
				count += strings.Count(input.Content, starts2486CopyFailure)
			}
			require.Equal(t, 1, count, "the new parent turn must be woken with the unmodified D-A2 sentence exactly once")
			t.Log("new parent turn received the exact D-A2 reason from product wake, without a new user request")
		case <-time.After(starts2486Bound):
			t.Error("no new parent model turn arrived after the ended parent and the injected copy failure; no manual wake or user prompt was sent")
		}
	}
}

// #2486 follow-on decision, corrected case 3: a refusal write can be denied
// although reporting a failure for the same owner is still possible.
func starts2486RefuseIsolationOutcome(t *testing.T, al *AgentLoop, id string) {
	t.Helper()
	store := al.GetSessionLifecycleStore()
	before, err := store.Load(id)
	require.NoError(t, err)
	require.NotNil(t, before.Isolation, "fault must affect a real isolation attempt")
	claim := executionClaimFor1979(before)
	require.NoError(t, store.Mutate(id, func(cur *session.LifecycleRecord) error {
		cur.Isolation = nil
		return nil
	}))
	after, err := store.Load(id)
	require.NoError(t, err)
	require.True(t, claim.matches(after), "the same run must still own the failure")
	require.False(t, after.Terminal(), "the failed outcome is not already terminal")
	require.Nil(t, after.Stop, "the fixture does not inject a Stop")
	require.Nil(t, after.Isolation, "the outcome write has no isolation field to mutate")
}

func starts2486AssertFinalAdmissionFailure(t *testing.T, al *AgentLoop, parent, helper, want string) {
	t.Helper()
	messages := parentInbox1979(t, al, parent, helper)
	if !assert.Len(t, messages, 1, "exactly one separate, final parent message for the failed helper") {
		return
	}
	notice, err := messages[0].AsSessionMessageError()
	require.NoError(t, err)
	assert.Equal(t, generated.SessionMessageErrorKindError, notice.Kind)
	assert.Equal(t, helper, notice.SessionId)
	assert.True(t, notice.Fatal, "the message must be the final failure, not a lifecycle Stop notice")
	assert.Equal(t, want, notice.Text, "the parent final message must carry the exact refusal text")
}
