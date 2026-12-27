package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type choiceRetentionCall struct {
	pair  choiceExtCall
	texts []string
}

type choiceRetentionPeer struct {
	mu    sync.Mutex
	calls []choiceRetentionCall
}

// Record all requests, including those without a marked user message. The
// continuation or history might put its text in a different role.
func (p *choiceRetentionPeer) endpoint(t *testing.T, provider string, reply func(*http.Request, string, bool) (string, string, string)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string `json:"model"`
			Limit    int    `json:"max_tokens"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		} // not-wire-format: external provider wire fixture
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected provider request", http.StatusBadRequest)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode provider request: %v", err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		call := choiceRetentionCall{pair: choiceExtExpected(provider, req.Model, req.Limit)}
		lastUser, toolResult := "", false
		for _, msg := range req.Messages {
			text := string(msg.Content)
			if len(msg.Content) > 0 && msg.Content[0] == '"' {
				if err := json.Unmarshal(msg.Content, &text); err != nil {
					t.Errorf("decode provider message content: %v", err)
					http.Error(w, "invalid content", http.StatusBadRequest)
					return
				}
			}
			call.texts = append(call.texts, text)
			switch msg.Role {
			case "user":
				// The request can end in an unmarked, user-role clock note.
				// Script replies from the last marked input without dropping
				// any messages from the request recorded for assertions.
				if strings.Contains(text, "[scope2162:") {
					lastUser, toolResult = text, false
				}
			case "tool":
				toolResult = true
			}
		}
		p.mu.Lock()
		p.calls = append(p.calls, call)
		p.mu.Unlock()

		content, name, args := choiceAnswer, "", ""
		if reply != nil {
			content, name, args = reply(r, lastUser, toolResult)
		}
		if r.Context().Err() != nil {
			return
		}
		message := map[string]any{"role": "assistant", "content": content}
		finish := "stop"
		if name != "" {
			message["tool_calls"] = []any{map[string]any{
				"id": "scope-retained-tool", "type": "function",
				"function": map[string]any{"name": name, "arguments": args},
			}}
			finish = "tool_calls"
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"id": "scope-retained-reply", "choices": []any{map[string]any{"message": message, "finish_reason": finish}},
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		}); err != nil {
			t.Errorf("write provider response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func (p *choiceRetentionPeer) snapshot() []choiceRetentionCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]choiceRetentionCall(nil), p.calls...)
}

func newChoiceRetentionFixture(t *testing.T, reply func(*http.Request, string, bool) (string, string, string)) (*choiceExtFixture, *choiceRetentionPeer) {
	t.Helper()
	f := newChoiceExtFixture(t, &choiceExtPeer{})
	p := &choiceRetentionPeer{}
	f.stopLoop()
	for _, row := range f.cfg.Providers {
		row.APIBase = p.endpoint(t, row.Provider, reply)
	}
	f.open(t)
	return f, p
}

func choiceRetentionRefusal(t *testing.T, f *choiceExtFixture, p *choiceRetentionPeer, sid string, code LLMErrorCode, stage string, run func() error, wantMessage ...string) error {
	t.Helper()
	before := len(p.snapshot())
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	err := run()
	assert.Len(t, p.snapshot(), before, "refused turn must not call any configured provider")
	var visible []string
	for _, e := range drainEvents(sub.C) {
		if payload, ok := e.Payload.(ErrorPayload); ok && e.Kind == EventKindError &&
			payload.SessionID == sid && payload.Stage == stage &&
			strings.TrimSpace(payload.Message) != "" {
			visible = append(visible, payload.Code)
			if len(wantMessage) > 0 && payload.Code == string(code) {
				assert.Equal(t, wantMessage[0], payload.Message, "exact text of the scoped refusal")
			}
		}
	}
	assert.Contains(t, visible, string(code), "refusal must be visible in the affected chat at %s (turn error: %v)", stage, err)
	return err
}

func choiceRetentionNext(t *testing.T, f *choiceExtFixture, p *choiceRetentionPeer, sid, token string) {
	t.Helper()
	before := len(p.snapshot())
	f.turn(t, choiceChat(sid, "next-valid-message", choiceP1, choiceDefault))
	got := p.snapshot()[before:]
	require.Len(t, got, 1, "the next valid message must produce exactly one request")
	assert.Equal(t, choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit), got[0].pair, "next valid request: provider, model and answer limit")
	count := 0
	for _, content := range got[0].texts {
		count += strings.Count(content, token)
	}
	assert.Equal(t, 1, count, "next valid request must include the refused input %q exactly once", token)
}

func choiceRetentionSeed(t *testing.T, f *choiceExtFixture, p *choiceRetentionPeer) bus.InboundMessage {
	t.Helper()
	first := choiceChat(f.chatSession(t), "initial-pick", choiceP2, choiceX)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(first.SessionID, session.MetaPatch{WorkspaceID: &ws}))
	f.turn(t, first)
	got := p.snapshot()
	require.Len(t, got, 1, "person's initial model choice must reach the provider")
	require.Equal(t, choiceExtExpected(choiceP2, choiceX, choiceExtClamped), got[0].pair)
	return first
}

func choiceRetentionBackground(t *testing.T, f *choiceExtFixture, first bus.InboundMessage, token string) bus.InboundMessage {
	t.Helper()
	msg := drainNotify(t, f.al, f.bus, AsyncNotifyEvent{
		Channel: first.Channel, ChatID: first.ChatID, AgentID: choiceAgent,
		TranscriptSessionID: first.SessionID, SourceKind: "fixture_background_result", Content: "Result:\n" + token,
		Metadata: map[string]any{"workspace_id": testHarnessWorkspaceMembershipID},
	})
	require.Equal(t, first.SessionID, msg.AsyncTranscriptSessionID, "real background notifier bound the result to the original chat")
	require.Contains(t, msg.Content, token)
	return msg
}

func TestModelChoice2162Row27_UnavailablePickKeepsBackgroundResult(t *testing.T) {
	f, p := newChoiceRetentionFixture(t, nil)
	first := choiceRetentionSeed(t, f, p)
	f.stopLoop()
	f.cfg.Providers = f.cfg.Providers[:1]
	f.open(t)
	token := choicePrompt("removed-model-background-result")
	wake := choiceRetentionBackground(t, f, first, token)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	choiceRetentionRefusal(t, f, p, first.SessionID, CodeModelUnavailable, "model_switch", func() error {
		_, _, err := f.al.processMessage(ctx, wake)
		return err
	})
	choiceRetentionNext(t, f, p, first.SessionID, token)
}

func TestModelChoice2162Row27b_UnreadablePickKeepsBackgroundResult(t *testing.T) {
	t.Run("corrupt_metadata", func(t *testing.T) { choiceRetentionUnreadablePick(t, false) })
	t.Run("invalid_model_pick_only", func(t *testing.T) { choiceRetentionUnreadablePick(t, true) })
}

func choiceRetentionUnreadablePick(t *testing.T, onlyPick bool) {
	t.Helper()
	f, p := newChoiceRetentionFixture(t, nil)
	first := choiceRetentionSeed(t, f, p)
	sid := first.SessionID
	dir := filepath.Join(f.store.BaseDir(), sid)
	path := filepath.Join(dir, "meta.json")
	valid, err := os.ReadFile(path)
	require.NoError(t, err)
	invalid := []byte("{")
	if onlyPick {
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(valid, &fields))
		require.Contains(t, fields, "model_pick", "the original pick was persisted")
		// Leave all identity fields intact on disk. A type fault in just the
		// pick can still fail the typed decoder for the entire metadata file.
		fields["model_pick"] = json.RawMessage(`true`)
		invalid, err = json.Marshal(fields)
		require.NoError(t, err)
	}
	require.NoError(t, os.WriteFile(path, invalid, 0o600))
	t.Cleanup(func() { assert.NoError(t, os.WriteFile(path, valid, 0o600), "restore fixture identity") })
	if cached, cacheErr := f.store.GetMeta(sid); cacheErr == nil {
		require.Equal(t, session.ModelPick{Provider: choiceP2, Model: choiceX}, cached.ModelPick)
		t.Log("live metadata cache still serves the saved pick after the file became unreadable")
		// Rare: the read fault is exposed only when the chat is not cached.
		// A directory taken offline and listed is evicted by the real store;
		// put the same directory back with its damaged file, without restart.
		parked := filepath.Join(t.TempDir(), sid)
		require.NoError(t, os.Rename(dir, parked))
		_, listErr := f.store.ListSessions()
		require.NoError(t, os.Rename(parked, dir))
		require.NoError(t, listErr)
	}
	_, readErr := f.store.GetMeta(sid)
	require.ErrorContains(t, readErr, "meta.json", "the saved choice really cannot be read")
	token := choicePrompt("unreadable-model-background-result")
	wake := choiceRetentionBackground(t, f, first, token)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	before := len(p.snapshot())
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	readLog := captureLogFile(t, logger.ERROR)
	_, _, turnErr := f.al.processMessage(ctx, wake)
	assert.ErrorContains(t, turnErr, "couldn't read which model was picked", "refusal must come from the saved-pick read, not an earlier gate")
	assert.Len(t, p.snapshot(), before, "a chat with an unreadable pick must not call a provider")
	// D3: unlike a removed model in a readable chat, a chat with unreadable
	// identity has no verified audience, so its live error must not be sent.
	for _, event := range drainEvents(sub.C) {
		if payload, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError {
			assert.NotEqual(t, sid, payload.SessionID, "no live error may go to the chat while it is unreadable")
		}
	}
	const diagnostic = "the model picked for this chat could not be saved or read; no provider call made"
	var matching int
	for line := range strings.SplitSeq(strings.TrimSpace(readLog()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry), "captured server log must be structured JSON")
		if entry["message"] == diagnostic && entry["level"] == "error" && entry["session_id"] == sid {
			matching++
		}
	}
	assert.Equal(t, 1, matching, "server must log the model-pick read refusal with the affected session id")
	require.NoError(t, os.WriteFile(path, valid, 0o600))
	_, err = f.store.GetMeta(sid)
	require.NoError(t, err, "the original chat is readable again")
	choiceRetentionNext(t, f, p, sid, token)
}

func TestModelChoice2162Row27d_UnknownWindowKeepsBackgroundResult(t *testing.T) {
	installLiveWindowStub(t, nil) // Local endpoint reports no discovered window.
	f, p := newChoiceRetentionFixture(t, nil)
	first := choiceRetentionSeed(t, f, p)
	f.stopLoop()
	f.cfg.Context.DefaultContextWindow = nil
	// Keep the configured route usable but remove the only known window for X.
	f.cfg.Context.ModelOverrides = []config.ContextModelOverride{{Provider: choiceP1, Model: choiceDefault, ContextWindow: choiceExtLarge}}
	f.open(t)
	token := choicePrompt("unknown-window-background-result")
	wake := choiceRetentionBackground(t, f, first, token)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	turnErr := choiceRetentionRefusal(t, f, p, first.SessionID, CodeContextWindowUnknown, "context_window", func() error {
		_, _, err := f.al.processMessage(ctx, wake)
		return err
	})
	assert.ErrorIs(t, turnErr, ErrContextWindowUnknown, "the selected model exists but its context is unknown")
	choiceRetentionNext(t, f, p, first.SessionID, token)
}

func recoveredChoiceHelperWake(t *testing.T, report string) (*choiceExtFixture, *choiceRetentionPeer, bus.InboundMessage) {
	t.Helper()
	release := make(chan struct{})
	open := sync.OnceFunc(func() { close(release) })
	defer open()
	f, p := newChoiceRetentionFixture(t, func(r *http.Request, lastUser string, toolResult bool) (string, string, string) {
		switch {
		case strings.Contains(lastUser, choicePrompt("launch-helper")) && !toolResult:
			return "", "delegate", `{"action":"run","agent_id":"scope-helper","task":"[scope2162:real-child]","label":"Fixture helper"}`
		case strings.Contains(lastUser, choicePrompt("real-child")):
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return report, "", ""
		default:
			return choiceAnswer, "", ""
		}
	})
	f.al.SetSteerAudienceDeps(f.al.getSteerAudienceResolver(), steer.NopBoundaryObserver{}, choiceExtLostHandoff{f.al.getUpwardDeliverer()})
	sid := f.chatSession(t)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))
	f.turn(t, choiceChat(sid, "launch-helper", choiceP2, choiceX))
	open()
	joinGoalFixtureRuns(t, f.al)
	recs, err := f.al.GetSessionLifecycleStore().List(session.LifecycleFilter{SteeringSessionID: sid})
	require.NoError(t, err)
	require.Len(t, recs, 1, "one real helper produced the retained result")
	require.Equal(t, session.LifecycleCompleted, recs[0].State)
	require.NotNil(t, recs[0].FinalDelivery)
	f.stopLoop()
	f.cfg.Providers = f.cfg.Providers[:1]
	f.open(t)
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	r := SteerBootRecovery{Lifecycle: f.al.GetSessionLifecycleStore(), Sessions: f.store, Inbox: f.al.GetMessageInboxStore(), Classifier: NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.store), Deliverer: f.al.getUpwardDeliverer(), BootEpoch: f.boot, OperatorNotice: func(message string) { t.Log(message) }}
	require.NoError(t, r.Run(ctx))
	wake := choiceRetentionReceive(t, ctx, f.bus)
	require.Equal(t, sid, wake.AsyncTranscriptSessionID)
	require.Equal(t, recs[0].FinalDelivery.MessageID, wake.Metadata["steer_message_id"])
	return f, p, wake
}

func TestModelChoice2162Row18_RedeliveredHelperResultReachesNextTurnOnce(t *testing.T) {
	const report = "[scope2162:redelivered-helper-result]"
	f, p, wake := recoveredChoiceHelperWake(t, report)
	sid := wake.AsyncTranscriptSessionID
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	w := &sessionWorker{parent: f.al, scope: "agent:" + choiceAgent + ":session:" + sid}
	choiceRetentionRefusal(t, f, p, sid, CodeModelUnavailable, "model_switch", func() error {
		w.processTurn(ctx, wake)
		return nil
	})

	// Exercise at-least-once delivery at the bus boundary. It is the exact
	// envelope published from the committed result, not a second fabricated final.
	beforeRetry := len(p.snapshot())
	require.NoError(t, f.bus.PublishInbound(ctx, wake))
	redelivery := choiceRetentionReceive(t, ctx, f.bus)
	require.Equal(t, wake, redelivery)
	w.processTurn(ctx, redelivery)
	assert.Len(t, p.snapshot(), beforeRetry, "redelivery cannot borrow the configured provider")
	choiceRetentionNext(t, f, p, sid, report)
}

func TestModelChoice2162Row39_RefusedWakeDoesNotDuplicateAlreadySavedInput(t *testing.T) {
	const report = "[scope2162:already-saved-helper-result]"
	f, p, wake := recoveredChoiceHelperWake(t, report)
	sid := wake.AsyncTranscriptSessionID
	savedID := "saved-input-" + wake.Metadata["steer_message_id"]
	archive, err := session.NewArchiveDayStore(f.store.BaseDir(), sid)
	require.NoError(t, err)
	savedCopies := func() []session.ArchiveAddress {
		var addresses []session.ArchiveAddress
		// Count every model-bearing copy in the same chat, not just entries
		// with the expected id. Neither a display-only helper event nor an
		// archive reference to this payload carries a second model input body.
		require.NoError(t, archive.ScanAll(func(addr session.ArchiveAddress, record session.ArchiveRecord) bool {
			if record.ModelMessage != nil {
				for range strings.Count(record.ModelMessage.Content, report) {
					addresses = append(addresses, addr)
				}
			}
			return true
		}))
		return addresses
	}
	before := savedCopies()
	require.Len(t, before, 1, "instrument: the actual producer saved one copy in this chat before the wake ran")
	require.Equal(t, savedID, before[0].EntryID, "stored result is the one named by the wake")
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	worker := &sessionWorker{parent: f.al, scope: "agent:" + choiceAgent + ":session:" + sid}
	choiceRetentionRefusal(t, f, p, sid, CodeModelUnavailable, "model_switch", func() error {
		worker.processTurn(ctx, wake)
		return nil
	})
	assert.Equal(t, before, savedCopies(), "refusal must keep exactly the one already-saved payload, at its original address")
	choiceRetentionNext(t, f, p, sid, report)
	assert.Equal(t, before, savedCopies(), "placing the saved input must not append a second body")
}

func TestModelChoice2162Row28_SubmittedSecretContinuesOnPickedModel(t *testing.T) {
	f, p := newChoiceRetentionFixture(t, nil)
	first := choiceRetentionSeed(t, f, p)
	owner := first.GatewayUserID
	require.NoError(t, f.store.SetMeta(first.SessionID, session.MetaPatch{Owner: &owner}))
	vault := credentials.NewStore(filepath.Join(f.home, "credentials.json"))
	require.NoError(t, vault.UnlockWithKey(bytes.Repeat([]byte{0x39}, 32)))
	t.Cleanup(vault.Close)
	f.al.WireSysagentDeps(&systools.Deps{Home: f.home, GetCfg: f.al.GetConfig, CredStore: vault})

	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	reg := f.al.SecretRequests()
	card, err := reg.Create(ctx, first.SessionID, choiceAgent, first.ChatID, "", secretrequest.Input{Purpose: "Configure a fixture endpoint", Endpoint: "https://api.openai.com/v1"})
	require.NoError(t, err)
	require.Equal(t, "pending", card.Card.State)
	values := map[string]string{"api_key": secretWakeAcceptanceValue}
	submitted, err := reg.Submit(card.Card.RequestId, owner, generated.SecretSubmitRequest{Values: &values})
	require.NoError(t, err)
	require.Equal(t, "submitted", submitted.Card.State)
	wake := choiceRetentionReceive(t, ctx, f.bus)
	require.Equal(t, first.SessionID, wake.SessionID)
	require.Equal(t, card.Card.RequestId, wake.Metadata[secretResumeMetadataKey])
	before := len(p.snapshot())
	answer, _, err := f.al.processSecretResume(ctx, wake)
	require.NoError(t, err, "submitted card starts the real continuation")
	require.Equal(t, choiceAnswer, answer)
	got := choiceRetentionRequirePicked(t, p, before, "submitted secret card", "Secret request "+card.Card.RequestId+" was submitted.")
	for _, text := range got.texts {
		if strings.Contains(text, secretWakeAcceptanceValue) {
			t.Fatal("secret value must not appear in the model request")
		}
	}
}

func TestModelChoice2162Row29_GoalTeachingFollowUpsKeepPickedModel(t *testing.T) {
	for _, tc := range []struct {
		name, claim string
		busy        bool
		followUps   []string
	}{
		{name: "adjudication_in_progress", claim: "[goal:evidence] checked the fixture output\nGOAL_STATUS: met", busy: true,
			followUps: []string{"An adjudication for this goal is already running"}},
		{name: "first_and_repeated_bare_claim", claim: "GOAL_STATUS: met",
			followUps: []string{goalStatusBareClaimSteer, "A second bare completion claim cost a round"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := make(chan string, 1)
			f, p := newChoiceRetentionFixture(t, func(_ *http.Request, lastUser string, _ bool) (string, string, string) {
				if strings.Contains(lastUser, choicePrompt("ask-for-goal-claim")) {
					select {
					case claim := <-claims:
						return claim, "", ""
					default:
						// A follow-up may still carry the marked request in its history.
					}
				}
				return choiceAnswer, "", ""
			})
			first := choiceRetentionSeed(t, f, p)
			seedActiveGoalRecord(t, first.SessionID, "Report the fixture outcome", nil, nil)
			if tc.busy {
				pe := NewPlanEngine(f.al, plan.New(t.TempDir()), nil, nil)
				f.al.SetPlanEngine(pe)
				t.Cleanup(pe.Stop)
				require.NoError(t, pe.VerifierRegistry().Register(verifierUnitForGoal(first.SessionID), "fixture-active-verifier"))
			}
			for _, followUp := range tc.followUps {
				// The HTTP fixture's completion claim drives the real post-turn
				// producer. Neither the follow-up message nor its flags are made here.
				ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
				t.Cleanup(cancel)
				claim := choiceChat(first.SessionID, "ask-for-goal-claim", choiceP2, choiceX)
				before := len(p.snapshot())
				claims <- tc.claim
				_, _, err := f.al.processMessage(ctx, claim)
				require.NoError(t, err)
				require.Empty(t, claims, "the provider returned the scripted claim, rather than its ordinary answer")
				choiceRetentionRequirePicked(t, p, before, "person's goal turn", claim.Content)
				wake := choiceRetentionReceive(t, ctx, f.bus)
				require.Equal(t, first.SessionID, wake.SessionID)
				require.Contains(t, wake.Content, followUp, "expected the actual goal producer's message")
				before = len(p.snapshot())
				f.turn(t, wake)
				choiceRetentionRequirePicked(t, p, before, followUp, followUp)
			}
		})
	}
}

func TestModelChoice2162Row30_ServerReminderAndReplyNoticeUsePickedModel(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		produce    func(*testing.T, context.Context, *choiceExtFixture, string)
	}{
		{name: "unanswered_request", text: "Request fixture-unanswered is still unanswered", produce: func(t *testing.T, _ context.Context, f *choiceExtFixture, sid string) {
			const requestID = "fixture-unanswered"
			// Seed the pending request as admission does, then mark it delivered;
			// the production reminder owns the decision, content, and bus emission.
			f.al.pendingRequests.Store(requestID, sid)
			f.al.markRequestDelivered(sid, requestID)
			f.al.remindUnansweredRequests(sid)
		}},
		{name: "reply_not_delivered", text: "Your last reply was not delivered to anyone outside this conversation", produce: func(t *testing.T, ctx context.Context, f *choiceExtFixture, sid string) {
			ag, ok := f.al.GetRegistry().GetAgent(choiceAgent)
			require.True(t, ok)
			f.al.refuseMainConnectorDefaultSend(ctx, "telegram.fixture", sid, ag)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, p := newChoiceRetentionFixture(t, nil)
			main, err := f.store.GetOrCreateMainSession(testHarnessWorkspaceMembershipID, choiceAgent)
			require.NoError(t, err)
			first := choiceChat(main.ID, "main-with-choice", choiceP2, choiceX)
			f.turn(t, first)
			choiceRetentionRequirePicked(t, p, 0, "person's initial main chat turn", first.Content)
			ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
			defer cancel()
			tc.produce(t, ctx, f, main.ID)
			wake := choiceRetentionReceive(t, ctx, f.bus)
			require.Equal(t, main.ID, wake.SessionID)
			require.Contains(t, wake.Content, tc.text)
			before := len(p.snapshot())
			f.turn(t, wake)
			choiceRetentionRequirePicked(t, p, before, tc.name, tc.text)
		})
	}
}

func TestModelChoice2162Row32_FailedChoiceWriteRefusesNewAndJoiningMessages(t *testing.T) {
	// Founder ruling 2026-10-11 (translate_error.go::translateTurnFailure):
	// failure to store the person's own message is unknown/retryable inside
	// the runtime and carries this fixed sentence, not transcript_save_failed.
	const saveRefusal = "Sorry, I couldn't save your message — please try again later."
	for _, joining := range []bool{false, true} {
		name := "new_turn"
		if joining {
			name = "joining_running_answer"
		}
		t.Run(name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			signalEntered, open := sync.OnceFunc(func() { close(entered) }), sync.OnceFunc(func() { close(release) })
			f, p := newChoiceRetentionFixture(t, func(r *http.Request, lastUser string, _ bool) (string, string, string) {
				if strings.Contains(lastUser, "[scope2162:answer-in-progress]") {
					signalEntered()
					select {
					case <-release:
					case <-r.Context().Done():
					}
				}
				return choiceAnswer, "", ""
			})
			first := choiceRetentionSeed(t, f, p)
			newInput := choiceChat(first.SessionID, "choice-that-cannot-be-written", choiceP1, choiceDefault)
			ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
			defer cancel()
			if !joining {
				choiceRetentionBlockPickWrite(t, f, first.SessionID)
				turnErr := choiceRetentionRefusal(t, f, p, first.SessionID, CodeUnknown, "model_switch", func() error {
					_, _, processErr := f.al.processMessage(ctx, newInput)
					return processErr
				}, saveRefusal)
				require.ErrorContains(t, turnErr, "model pick", "the model-choice write itself failed")
				classified := TranslateTurnError(turnErr)
				assert.Equal(t, CodeUnknown, classified.Code)
				assert.Equal(t, saveRefusal, classified.Message)
				assert.True(t, classified.Retryable, "the runtime classification allows retry")
				return
			}
			live := choiceChat(first.SessionID, "answer-in-progress", choiceP2, choiceX)
			target, err := f.al.buildContinuationTarget(live)
			require.NoError(t, err)
			w := newSessionWorker(target.SessionKey, f.al, func() {})
			sub := f.al.SubscribeEvents(256)
			defer f.al.UnsubscribeEvents(sub.ID)
			require.True(t, w.enqueue(live))
			go w.runLoop()
			defer func() { open(); w.cancel(); <-w.done }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("original answer did not reach the provider barrier")
			}
			choiceRetentionRequirePicked(t, p, 1, "the already-running answer", live.Content)
			choiceRetentionBlockPickWrite(t, f, first.SessionID)
			w.enqueue(newInput)
			open()
			for {
				select {
				case e := <-sub.C:
					payload, ok := e.Payload.(ErrorPayload)
					if !ok || e.Kind != EventKindError || payload.SessionID != first.SessionID {
						continue
					}
					assert.Equal(t, string(CodeUnknown), payload.Code, "joining save failure uses the same message classification")
					assert.Equal(t, saveRefusal, payload.Message, "joining refusal is visible in the affected chat")
					w.cancel()
					<-w.done
					assert.Len(t, p.snapshot(), 2, "the failed joining input must not cause another provider request")
					for _, call := range p.snapshot() {
						assert.NotContains(t, strings.Join(call.texts, "\n"), newInput.Content, "the refused text must not be sent to a provider")
					}
					return
				case <-ctx.Done():
					t.Fatalf("no visible save refusal for the joining input; provider request count=%d", len(p.snapshot()))
				}
			}
		})
	}
}

// A directory at the lock-file path blocks the real write even as root, while
// leaving meta.json and other transcript files readable and intact.
func choiceRetentionBlockPickWrite(t *testing.T, f *choiceExtFixture, sid string) {
	t.Helper()
	path := fileutil.SidecarLockPath(filepath.Join(f.store.BaseDir(), sid, "meta.json"))
	original, blocked := path+".fixture-original", path+".fixture-blocked"
	require.NoError(t, os.Rename(path, original), "the initial pick has a real on-disk write lock")
	dirInstalled := false
	t.Cleanup(func() {
		if dirInstalled {
			assert.NoError(t, os.Rename(path, blocked), "move the fixture's directory out of the way")
		}
		assert.NoError(t, os.Rename(original, path), "restore the original lock path")
	})
	require.NoError(t, os.Mkdir(path, 0o700))
	dirInstalled = true
	meta, err := f.store.GetMeta(sid)
	require.NoError(t, err, "this is a saved-choice write fault, not a read fault")
	require.Equal(t, session.ModelPick{Provider: choiceP2, Model: choiceX}, meta.ModelPick)
}

func TestModelChoice2162Row33_BackgroundResultKeepsPickWithLightRoutingOn(t *testing.T) {
	const lightProvider, lightModel = "scope-retained-light-provider", "scope-retained-light-model"
	f, p := newChoiceRetentionFixture(t, nil)
	f.stopLoop()
	f.cfg.Providers = append(f.cfg.Providers, &config.ModelConfig{
		Provider: lightProvider, Protocol: "openai-compatible", Custom: true,
		APIBase: p.endpoint(t, lightProvider, nil), Model: lightModel, Models: []string{lightModel},
	})
	f.cfg.Agents.Defaults.Routing = &config.RoutingConfig{Enabled: true, LightModel: lightModel, Threshold: 0.99}
	f.open(t)
	control := choiceChat(f.chatSession(t), "light-control", "", "")
	f.turn(t, control)
	got := p.snapshot()
	require.Len(t, got, 1)
	require.Equal(t, choiceExtExpected(lightProvider, lightModel, choiceExtLimit), got[0].pair, "positive control: light routing selects a different provider when unpicked")
	first := choiceChat(f.chatSession(t), "light-with-choice", choiceP2, choiceX)
	f.turn(t, first)
	choiceRetentionRequirePicked(t, p, 1, "person picked a model with light routing on", first.Content)
	const token = "[scope2162:small-background-result]"
	wake := choiceRetentionBackground(t, f, first, token)
	f.turn(t, wake)
	choiceRetentionRequirePicked(t, p, 2, "background result must not fall through to the light provider", token)
}

func choiceRetentionRequirePicked(t *testing.T, p *choiceRetentionPeer, before int, label, content string) choiceRetentionCall {
	t.Helper()
	got := p.snapshot()[before:]
	require.Len(t, got, 1, "%s: exactly one provider request", label)
	assert.Equal(t, choiceExtExpected(choiceP2, choiceX, choiceExtClamped), got[0].pair, "%s: provider, model and answer limit", label)
	assert.Contains(t, strings.Join(got[0].texts, "\n"), content, "%s: actual producer input in the request", label)
	return got[0]
}

func choiceRetentionReceive(t *testing.T, ctx context.Context, b *bus.MessageBus) bus.InboundMessage {
	t.Helper()
	select {
	case msg := <-b.InboundChan():
		return msg
	case <-ctx.Done():
		t.Fatalf("expected the producer's actual inbound message: %v", ctx.Err())
		return bus.InboundMessage{}
	}
}
