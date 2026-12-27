package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const choiceRejectedZ = "chat-z-model"

func TestModelChoice2162Row35_RejectedReplacementLeavesWorkingHelperPick(t *testing.T) {
	choiceRefusedWorkingHelper(t, choiceP2, choiceY)
}

func TestModelChoice2162Row35b_RejectedOmissionLeavesWorkingHelperPick(t *testing.T) {
	choiceRefusedWorkingHelper(t, "", "")
}

func choiceRefusedWorkingHelper(t *testing.T, provider, model string) {
	t.Helper()
	const aggregateCap = 256
	for _, tc := range []struct {
		name   string
		queued int
		body   string
		cause  error
	}{
		{name: "full_queue", queued: MaxQueueSize, body: choicePrompt("rejected-by-full-queue"), cause: errSteeringQueueFull},
		{name: "oversized_text", body: strings.Repeat("a", aggregateCap+1), cause: errSteeringAggregateFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			signal, open := sync.OnceFunc(func() { close(entered) }), sync.OnceFunc(func() { close(release) })
			f, p, helper := choiceRejectedHelper(t, func(r *http.Request, lastUser string, _ bool) (string, string, string) {
				if strings.Contains(lastUser, choicePrompt("helper-working-with-x")) {
					signal()
					select {
					case <-release:
					case <-r.Context().Done():
					}
				}
				return choiceAnswer, "", ""
			})
			defer open()
			ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
			defer cancel()
			before := len(p.snapshot())
			live := choiceChat(helper.SessionID, "helper-working-with-x", choiceP2, choiceX)
			require.True(t, f.al.deliverHumanHelperInput(live))
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("the real helper did not reach its HTTP request on X")
			}
			choiceRetentionRequirePicked(t, p, before, "working helper's current request", live.Content)
			current, err := f.al.GetSessionLifecycleStore().Load(helper.SessionID)
			require.NoError(t, err)
			require.Equal(t, session.LifecycleRunning, current.State)
			if tc.queued == 0 {
				f.al.steering.SetAggregateCap(aggregateCap)
				require.Greater(t, len(tc.body), aggregateCap)
			}
			for range tc.queued {
				require.NoError(t, f.al.steering.pushScope(helper.SessionID, providers.Message{Role: "user", Content: "queue-filler"}))
			}
			require.Equal(t, tc.queued, f.al.steering.lenScope(helper.SessionID))
			require.ErrorIs(t, f.al.steering.pushScope(helper.SessionID, providers.Message{Role: "user", Content: tc.body}), tc.cause, "the queue itself rejects for the intended limit")
			bad := choiceChat(helper.SessionID, "rejected-helper-message", provider, model)
			bad.Content = tc.body
			choiceObserveHelperRefusal(t, f, p, bad)
			_, queued := f.al.steering.drainAllScope(helper.SessionID)
			assert.Len(t, queued, tc.queued, "only the fixture's queued filler is present; refused input never joined it")
			choiceAssertHelperPick(t, f, helper.SessionID, choiceP2, choiceX)
			open()
			joinGoalFixtureRuns(t, f.al)
			assert.Len(t, p.snapshot(), before+1, "refused text never started a second request after the working helper settled")
			choiceContinueRejectedHelper(t, f, p, helper, choiceX, choiceExtClamped)
		})
	}
}

func TestModelChoice2162Row37_RefusedStoppedHelperReplacementLeavesPreviousPick(t *testing.T) {
	choiceRefusedStillStoppingHelper(t, choiceP2, choiceY)
}

func TestModelChoice2162Row37b_RefusedStoppedHelperOmissionLeavesPreviousPick(t *testing.T) {
	choiceRefusedStillStoppingHelper(t, "", "")
}

func choiceRefusedStillStoppingHelper(t *testing.T, provider, model string) {
	t.Helper()
	f, p, rec := choiceRejectedHelperWithPick(t)
	sid := rec.SessionID
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	entered := make(chan *turnState, 1)
	release := make(chan struct{})
	open := sync.OnceFunc(func() { close(release) })
	turnRegisteredTestHook = func(id string, ts *turnState) {
		if id == sid {
			entered <- ts
			<-release
		}
	}
	oldDone := make(chan error, 1)
	go func() {
		_, err := f.al.ReviveStoppedSession(ctx, sid, steer.Principal{Kind: steer.PrincipalKindAgent, ID: choiceAgent}, "Old helper turn")
		oldDone <- err
		close(oldDone)
	}()
	defer func() { open(); <-oldDone; turnRegisteredTestHook = nil }()
	var old *turnState
	select {
	case old = <-entered:
	case <-ctx.Done():
		t.Fatal("the old helper must reach its real turn registration")
	}
	by := steer.Principal{Kind: steer.PrincipalKindHuman, ID: "daniel"}
	stop, err := f.al.StopSession(ctx, StopRequest{SessionID: sid, By: by, Channel: "webchat"})
	require.NoError(t, err)
	require.NoError(t, stop.RootErr)
	require.Empty(t, stop.Report.Unreachable)
	selected, ok := stop.Selected[sid]
	require.True(t, ok, "the real Stop selected the old execution")
	// Land that accepted Stop through the real durable boundary while the
	// previous turn remains registered at its barrier, before deregistration.
	require.NoError(t, f.al.landSteeredStopReport(withStopSelection(ctx, selected), sid, selected.Effect.Target.Generation, steer.OutcomeInterrupted))
	stopped, err := f.al.GetSessionLifecycleStore().Load(sid)
	require.NoError(t, err)
	require.Equal(t, session.LifecycleStopped, stopped.State)
	require.Nil(t, stopped.Stop, "this is a landed Stop, not an earlier in-flight fence")
	require.Same(t, old, f.al.getActiveTurnState(sid), "the previous turn is still registered")
	bad := choiceChat(sid, "message-while-old-helper-exits", provider, model)
	refusal := choiceObserveHelperRefusal(t, f, p, bad)
	assert.Contains(t, refusal, "still stopping", "the refusal came from the late Stop check")
	choiceAssertHelperNotRevived(t, f, stopped)
	choiceAssertHelperPick(t, f, sid, choiceP2, choiceX)
	after, err := f.store.ReadTranscript(sid)
	require.NoError(t, err)
	for _, entry := range after {
		if entry.Role == "user" {
			assert.NotContains(t, entry.Content, bad.Content, "the rejected instruction never entered the helper archive")
		}
	}
	open()
	require.Error(t, <-oldDone, "the stopped old execution cannot start")
	turnRegisteredTestHook = nil
	choiceContinueRejectedHelper(t, f, p, stopped, choiceX, choiceExtClamped)
}

func TestModelChoice2162Row37f_RefusedOversizedReviveLeavesPreviousPick(t *testing.T) {
	f, p, rec := choiceRejectedHelperWithPick(t)
	bad := choiceChat(rec.SessionID, "finished-helper-input-too-large-to-store", choiceP2, choiceY)
	// The history archive rejects a model record larger than its encoded
	// boundary. The prefix plus the raw body already exceed it, before JSON.
	bad.Content += strings.Repeat("a", memory.EncodedLineBound)
	checked := false
	reviveAfterAvailabilityTestHook = func(id string) { checked = id == rec.SessionID }
	defer func() { reviveAfterAvailabilityTestHook = nil }()
	choiceObserveHelperRefusal(t, f, p, bad)
	require.True(t, checked, "the finished helper accepted the restart checks before the history refusal")
	reviveAfterAvailabilityTestHook = nil
	choiceAssertHelperNotRevived(t, f, rec)
	choiceAssertHelperPick(t, f, rec.SessionID, choiceP2, choiceX)
	choiceContinueRejectedHelper(t, f, p, rec, choiceX, choiceExtClamped)
}

func TestModelChoice2162Row37c_FailedReviveRestoresPreviousPick(t *testing.T) {
	f, p, rec := choiceRejectedHelperWithPick(t)
	bad := choiceChat(rec.SessionID, "failed-after-revive-checks", choiceP2, choiceY)
	var restore func()
	reviveAfterAvailabilityTestHook = func(id string) {
		require.Equal(t, rec.SessionID, id)
		// Fail the next history append regardless of when the pick is saved.
		restore = choiceBlockHelperFile(t, filepath.Join(f.store.BaseDir(), id, "transcript.day"))
	}
	defer func() { reviveAfterAvailabilityTestHook = nil }()
	choiceObserveHelperRefusal(t, f, p, bad)
	require.NotNil(t, restore, "the existing after-readiness barrier must install the real write fault")
	reviveAfterAvailabilityTestHook = nil
	restore()
	choiceAssertHelperNotRevived(t, f, rec)
	choiceAssertHelperPick(t, f, rec.SessionID, choiceP2, choiceX)
	choiceContinueRejectedHelper(t, f, p, rec, choiceX, choiceExtClamped)
}

func TestModelChoice2162Row37d_FailedRevivePreservesNewerSavedPick(t *testing.T) {
	f, p, rec := choiceRejectedHelperWithPick(t)
	bad := choiceChat(rec.SessionID, "failed-while-starting-helper", choiceP2, choiceY)
	var restore func()
	dispatchStateWriteTestHook = func(id string, gen int) {
		require.Equal(t, rec.SessionID, id)
		require.Equal(t, rec.Generation+1, gen)
		// The restart is already trying to commit its running state. This
		// barrier is outside the archive and lifecycle locks and after the
		// part of admission that needs the choice, even if Y is saved after
		// the earlier availability hook. Use the real durable writer for Z.
		choiceRequireHelperPick(t, f, id, choiceP2, choiceY)
		in := choiceChat(id, "newer-person-saves-z", choiceP2, choiceRejectedZ)
		require.NoError(t, f.al.SavePersonModelPick(in.SessionID, in.Metadata))
		choiceRequireHelperPick(t, f, id, choiceP2, choiceRejectedZ)
		restore = choiceBlockHelperFile(t, filepath.Join(f.al.GetSessionLifecycleStore().Dir(), id+".jsonl"))
	}
	defer func() { dispatchStateWriteTestHook = nil }()
	choiceObserveHelperRefusal(t, f, p, bad)
	require.NotNil(t, restore, "the real dispatch must reach its running-state write after Z was saved")
	dispatchStateWriteTestHook = nil
	restore()
	choiceAssertHelperPick(t, f, rec.SessionID, choiceP2, choiceRejectedZ)
	current, err := f.al.GetSessionLifecycleStore().Load(rec.SessionID)
	require.NoError(t, err)
	if current.Terminal() || current.Stopped() {
		choiceContinueRejectedHelper(t, f, p, rec, choiceRejectedZ, choiceExtLimit)
		return
	}
	// If the failed dispatch left a live generation but no execution, retry
	// it after restoring storage, without a person changing the pick.
	require.Contains(t, []session.LifecycleState{session.LifecycleQueued, session.LifecycleRunning}, current.State)
	require.Nil(t, f.al.getActiveTurnState(rec.SessionID), "failed dispatch did not leave an active turn")
	before := len(p.snapshot())
	dispatched, err := NewSteerLauncher(f.al).Dispatch(t.Context(), rec.SessionID, current.Generation)
	require.NoError(t, err, "retry of the unstarted generation once its storage is available")
	require.Equal(t, steer.DispatchRunning, dispatched.State)
	joinGoalFixtureRuns(t, f.al)
	calls := p.snapshot()[before:]
	require.Len(t, calls, 1, "one real provider request from the later non-person retry")
	assert.Equal(t, choiceExtExpected(choiceP2, choiceRejectedZ, choiceExtLimit), calls[0].pair, "the later retry must use the newer Z, not restored X")
}

func choiceBlockHelperFile(t *testing.T, path string) func() {
	t.Helper()
	require.NoError(t, os.Rename(path, path+".fixture-original"), "the helper has a real persisted file at %s", path)
	installed := false
	restore := sync.OnceFunc(func() {
		if installed {
			assert.NoError(t, os.Rename(path, path+".fixture-obstruction"))
		}
		assert.NoError(t, os.Rename(path+".fixture-original", path))
	})
	t.Cleanup(restore)
	require.NoError(t, os.Mkdir(path, 0o700), "the file operation will fail even when run as root")
	installed = true
	return restore
}

func choiceRejectedHelper(t *testing.T, reply func(*http.Request, string, bool) (string, string, string)) (*choiceExtFixture, *choiceRetentionPeer, *session.LifecycleRecord) {
	t.Helper()
	f, p := newChoiceRetentionFixture(t, func(r *http.Request, lastUser string, toolResult bool) (string, string, string) {
		if strings.Contains(lastUser, choicePrompt("launch-helper-for-refusal")) && !toolResult {
			return "", "delegate", `{"action":"run","agent_id":"scope-helper","task":"[scope2162:initial-helper-instruction]","label":"Fixture helper"}`
		}
		if reply != nil {
			return reply(r, lastUser, toolResult)
		}
		return choiceAnswer, "", ""
	})
	f.stopLoop()
	f.cfg.Providers[1].Models = append(f.cfg.Providers[1].Models, choiceY, choiceRejectedZ)
	f.open(t)
	parent := f.chatSession(t)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(parent, session.MetaPatch{WorkspaceID: &ws}))
	f.turn(t, choiceChat(parent, "launch-helper-for-refusal", "", ""))
	joinGoalFixtureRuns(t, f.al)
	children, err := f.al.GetSessionLifecycleStore().List(session.LifecycleFilter{SteeringSessionID: parent})
	require.NoError(t, err)
	require.Len(t, children, 1, "the real delegate tool launched one helper")
	child := children[0]
	require.Equal(t, session.LifecycleCompleted, child.State)
	return f, p, &child
}

func choiceRejectedHelperWithPick(t *testing.T) (*choiceExtFixture, *choiceRetentionPeer, *session.LifecycleRecord) {
	t.Helper()
	f, p, child := choiceRejectedHelper(t, nil)
	before := len(p.snapshot())
	in := choiceChat(child.SessionID, "person-picked-x-in-helper", choiceP2, choiceX)
	require.True(t, f.al.deliverHumanHelperInput(in))
	joinGoalFixtureRuns(t, f.al)
	choiceRetentionRequirePicked(t, p, before, "person's accepted previous choice", in.Content)
	choiceRequireHelperPick(t, f, child.SessionID, choiceP2, choiceX)
	finished, err := f.al.GetSessionLifecycleStore().Load(child.SessionID)
	require.NoError(t, err)
	require.Equal(t, child.Generation+1, finished.Generation)
	require.Equal(t, session.LifecycleCompleted, finished.State)
	return f, p, finished
}

func choiceObserveHelperRefusal(t *testing.T, f *choiceExtFixture, p *choiceRetentionPeer, in bus.InboundMessage) string {
	t.Helper()
	before := len(p.snapshot())
	out := f.bus.OutboundChan()
	// Direct fixture turns do not run the channel pump. Discard older completed
	// answers before this synchronous refusal so they cannot satisfy its oracle.
	for len(out) > 0 {
		<-out
	}
	require.True(t, f.al.deliverHumanHelperInput(in), "the real person-to-helper entry handled this input")
	var refusal string
	select {
	case msg := <-out:
		refusal = msg.Content
		assert.Equal(t, in.Channel, msg.Channel)
		assert.Equal(t, in.SessionID, msg.SessionID, "the refusal must appear in the affected helper's chat")
		assert.Equal(t, in.ChatID, msg.ChatID)
		assert.NotEmpty(t, strings.TrimSpace(msg.Content), "the person receives a visible refusal")
		assert.NotEqual(t, choiceAnswer, msg.Content, "the refused instruction was not answered")
	default:
		t.Error("no visible refusal was delivered to the helper's chat")
	}
	assert.Len(t, p.snapshot(), before, "the refused input cannot send any model request")
	return refusal
}

func choiceHelperPickOnDisk(t *testing.T, f *choiceExtFixture, sid string) session.ModelPick {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.store.BaseDir(), sid, "meta.json"))
	require.NoError(t, err)
	var meta session.UnifiedMeta
	require.NoError(t, json.Unmarshal(data, &meta))
	return meta.ModelPick
}

func choiceRequireHelperPick(t *testing.T, f *choiceExtFixture, sid, provider, model string) {
	t.Helper()
	require.Equal(t, session.ModelPick{Provider: provider, Model: model}, choiceHelperPickOnDisk(t, f, sid), "instrument: the instructed pick is saved in this chat")
}

func choiceAssertHelperPick(t *testing.T, f *choiceExtFixture, sid, provider, model string) {
	t.Helper()
	assert.Equal(t, session.ModelPick{Provider: provider, Model: model}, choiceHelperPickOnDisk(t, f, sid), "refused person input must leave the winning saved pick")
}

func choiceAssertHelperNotRevived(t *testing.T, f *choiceExtFixture, prev *session.LifecycleRecord) {
	t.Helper()
	current, err := f.al.GetSessionLifecycleStore().Load(prev.SessionID)
	require.NoError(t, err)
	assert.Equal(t, prev.Generation, current.Generation, "a refused message started no helper generation")
	assert.Equal(t, prev.State, current.State, "a refused message did not revive the finished helper")
}

func choiceContinueRejectedHelper(t *testing.T, f *choiceExtFixture, p *choiceRetentionPeer, helper *session.LifecycleRecord, model string, limit int) {
	t.Helper()
	before := len(p.snapshot())
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	const text = "[scope2162:non-person-helper-continuation-after-refusal]"
	ok, err := f.al.ReviveStoppedSession(ctx, helper.SessionID, steer.Principal{Kind: steer.PrincipalKindAgent, ID: choiceAgent}, text)
	require.NoError(t, err)
	require.True(t, ok, "non-person continuation must actually revive the helper")
	joinGoalFixtureRuns(t, f.al)
	calls := p.snapshot()[before:]
	require.Len(t, calls, 1, "one real provider request from the later non-person continuation")
	assert.Equal(t, choiceExtExpected(choiceP2, model, limit), calls[0].pair, "later continuation must use the still-valid pick, not the refused replacement or clear")
	assert.Contains(t, strings.Join(calls[0].texts, "\n"), text)
}
