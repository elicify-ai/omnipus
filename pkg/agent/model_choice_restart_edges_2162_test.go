package agent

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The helper's provider reply is held until the parent is idle. Stop the old
// loop only after the actual helper result is committed but before its
// publication. No fake handback or user message is delivered after reopening.
func choiceRestartWithReports(t *testing.T, modelRemoved, twoChats bool) {
	t.Helper()
	releaseA, releaseB := make(chan struct{}), make(chan struct{})
	openA, openB := sync.OnceFunc(func() { close(releaseA) }), sync.OnceFunc(func() { close(releaseB) })
	defer openA()
	defer openB()
	p := &choiceExtPeer{reply: func(r *http.Request, marker string, n int) (string, string, string) {
		switch {
		case (marker == "start-a" || marker == "start-b") && n == 1:
			return "", "delegate", fmt.Sprintf(`{"action":"run","agent_id":"scope-helper","task":"[scope2162:child-%s]","label":"Fixture helper"}`, marker[len(marker)-1:])
		case marker == "child-a":
			select {
			case <-releaseA:
			case <-r.Context().Done():
			}
			return choicePrompt("report-a") + " " + choiceExtHistory, "", ""
		case marker == "child-b":
			select {
			case <-releaseB:
			case <-r.Context().Done():
			}
			return choicePrompt("report-b"), "", ""
		}
		return choiceAnswer, "", ""
	}}
	f := newChoiceExtFixture(t, p)
	f.al.SetSteerAudienceDeps(f.al.getSteerAudienceResolver(), steer.NopBoundaryObserver{}, choiceExtLostHandoff{f.al.getUpwardDeliverer()})
	newChat := func() string {
		id := f.chatSession(t)
		ws := testHarnessWorkspaceMembershipID
		require.NoError(t, f.store.SetMeta(id, session.MetaPatch{WorkspaceID: &ws}))
		return id
	}
	idA := newChat()
	f.turn(t, choiceChat(idA, "start-a", choiceP2, choiceX))
	idB := ""
	if twoChats {
		idB = newChat()
		f.turn(t, choiceChat(idB, "start-b", "", ""))
	}
	openA()
	openB()
	joinGoalFixtureRuns(t, f.al)
	children := map[string]string{}
	for _, id := range []string{idA, idB} {
		if id == "" {
			continue
		}
		recs, err := f.al.GetSessionLifecycleStore().List(session.LifecycleFilter{SteeringSessionID: id})
		require.NoError(t, err)
		require.Len(t, recs, 1, "each chat launched one actual helper")
		require.Equal(t, session.LifecycleCompleted, recs[0].State)
		require.NotNil(t, recs[0].FinalDelivery)
		children[id] = recs[0].FinalDelivery.MessageID
	}
	f.stopLoop()
	if modelRemoved {
		f.cfg.Providers = f.cfg.Providers[:1]
	}
	f.open(t)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	r := SteerBootRecovery{Lifecycle: f.al.GetSessionLifecycleStore(), Sessions: f.store, Inbox: f.al.GetMessageInboxStore(), Classifier: NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.store), Deliverer: f.al.getUpwardDeliverer(), BootEpoch: f.boot, OperatorNotice: func(message string) { t.Log(message) }}
	require.NoError(t, r.Run(ctx))
	// Wakes can arrive in any order; each validated wake removes a pending entry.
	for len(children) > 0 {
		select {
		case msg := <-f.bus.InboundChan():
			id, isParent := children[msg.AsyncTranscriptSessionID]
			require.True(t, isParent)
			require.Equal(t, id, msg.Metadata["steer_message_id"])
			delete(children, msg.AsyncTranscriptSessionID)
			if modelRemoved {
				choiceRequireVisibleRefusal(t, f, msg.AsyncTranscriptSessionID, func() {
					// Use the worker's production response path, not just the
					// internal return error from processing the wake.
					w := &sessionWorker{parent: f.al, scope: "agent:" + choiceAgent + ":session:" + idA}
					w.processTurn(ctx, msg)
				})
			} else {
				f.turn(t, msg)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %d pending recovered helper results: %v", len(children), ctx.Err())
		}
	}
	// Retry recovery synchronously, then mark the end of the inbound stream it
	// could have published. The marker is never sent to any model.
	require.NoError(t, r.Run(ctx))
	const endOfRecovery = "fixture-end-of-recovery"
	require.NoError(t, f.bus.PublishInbound(ctx, bus.InboundMessage{Content: endOfRecovery}))
	gotNext := choiceRetentionReceive(t, ctx, f.bus)
	assert.Equal(t, endOfRecovery, gotNext.Content, "no second recovery wake after consuming every expected result; got session=%s message_id=%s", gotNext.AsyncTranscriptSessionID, gotNext.Metadata["steer_message_id"])
	if modelRemoved {
		p.assertCalls(t, "report-a")
		f.turn(t, choiceChat(idA, "recover-with-valid-model", choiceP1, choiceDefault))
		want := choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit)
		want.History = true
		p.assertCalls(t, "recover-with-valid-model", want)
		return
	}
	chosen := choiceExtExpected(choiceP2, choiceX, choiceExtClamped)
	chosen.History = true
	p.assertCalls(t, "report-a", chosen)
	p.assertCalls(t, "report-b", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
}

// Both the typed live error and the saved replay error are observable in the
// operator's chat. Diagnostics and bare internal return errors are not.
func choiceRequireVisibleRefusal(t *testing.T, f *choiceExtFixture, sid string, run func()) {
	t.Helper()
	sub := f.al.eventBus.Subscribe(256)
	defer f.al.eventBus.Unsubscribe(sub.ID)
	before, err := f.store.ReadTranscript(sid)
	require.NoError(t, err)
	existing := make(map[string]bool, len(before))
	for _, entry := range before {
		existing[entry.ID] = true
	}
	run()
	modelRefusal := func(code, text string) bool {
		return strings.TrimSpace(text) != "" && (code == string(CodeModelUnavailable) || code == string(CodeModelRouteUnavailable))
	}
	var visibleCodes []string
	accepted := false
live:
	for {
		select {
		case event := <-sub.C:
			if payload, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError && payload.SessionID == sid {
				visibleCodes = append(visibleCodes, payload.Code)
				accepted = accepted || modelRefusal(payload.Code, payload.Message)
			}
		default:
			break live
		}
	}
	after, err := f.store.ReadTranscript(sid)
	require.NoError(t, err)
	for _, entry := range after {
		if !existing[entry.ID] && entry.Status == "error" && entry.ViewMembership != session.ViewMembershipModel {
			visibleCodes = append(visibleCodes, entry.ErrorCode)
			accepted = accepted || modelRefusal(entry.ErrorCode, entry.Content)
		}
	}
	assert.Truef(t, accepted, "removed explicit choice must show a model availability error in the original chat; visible codes=%v", visibleCodes)
}

func TestModelChoice2162Row18_MissingPickRefusesButKeepsHelperResult(t *testing.T) {
	choiceRestartWithReports(t, true, false)
}
