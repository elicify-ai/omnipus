package gateway

// Live and reload must show the same finished result for the tool call behind
// a parked card (AskUserQuestion and request_secret): asking is the tool's
// work and has happened, so the result frame carries status success and the
// saved park-time text, and the chip reads Done. Whether the person answered
// is the card's job. This holds while the card is waiting and after it is
// answered or submitted.
//
// Calls saved pending or running are still in progress and keep no result
// frame after a reload. A saved duration of 0 (or absent) carries no
// duration_ms, so the chip reads Done and never 0ms; a positive saved duration
// is carried as saved.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	lrpAskArgsJSON    = `{"questions":[{"header":"Scope","question":"Single or multiplayer?","options":[{"label":"Single","description":"one player"},{"label":"Multi","description":"two players"}]}]}`
	lrpSecretArgsJSON = `{"purpose":"OpenAI key","endpoint":"https://api.openai.com/v1"}`
	lrpSecretSentinel = "SENTINEL-LRP-SECRET-VALUE"
)

// lrpStreamingProvider adds the streaming interface to the scripted provider:
// the same response for each step, its text delivered as one accumulated chunk.
// The two live/reload card tests use it because a provider that streams ends
// the waiting turn with "done" (contracts/asyncapi.yaml, DoneFrame: exactly one
// done frame per turn). Without streaming a parked turn sends no "done"; that
// is a known fault, and these two tests do not cover it.
type lrpStreamingProvider struct {
	*testutil.ScenarioProvider
}

var _ providers.StreamingProvider = lrpStreamingProvider{}

func (p lrpStreamingProvider) ChatStream(
	ctx context.Context,
	messages []providers.Message,
	defs []providers.ToolDefinition,
	model string,
	options map[string]any,
	onChunk func(accumulated string),
	_ providers.OnToolCallProgress,
) (*providers.LLMResponse, error) {
	resp, err := p.Chat(ctx, messages, defs, model, options)
	if err == nil && resp.Content != "" && onChunk != nil {
		onChunk(resp.Content)
	}
	return resp, err
}

// newLRPTurn wires the production live path for both parked-card tools: the
// real agent loop, the real gateway WS handler with its session hub, the real
// pending-question registry and the real secret-request registry.
func newLRPTurn(t *testing.T, provider providers.LLMProvider) (*effortProductionTurn, *askuser.Registry) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	work := filepath.Join(home, "workspace")
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080, DevModeBypass: true},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              work,
				DefaultModel:      config.DefaultModel{Model: "scripted-model"},
				MaxTokens:         1024,
				MaxToolIterations: 4,
			},
			List: []config.AgentConfig{{
				ID:    "mia",
				Name:  "Mia",
				Type:  config.AgentTypeCore,
				Home:  work,
				Model: &config.AgentModelConfig{Primary: "scripted-model"},
			}},
		},
	}
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	cfg.Sandbox.ToolPolicies[tools.AskUserQuestionToolName] = "allow"
	cfg.Sandbox.ToolPolicies["request_secret"] = "allow"
	offerToolLevels(cfg, tools.AskUserQuestionToolName, "request_secret")

	seedAgentEntities(t, config.OmnipusHomeDir(), cfg.Agents.List)
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, provider)
	al.WireSysagentDeps(&systools.Deps{Home: cfg.Agents.Defaults.Home, GetCfg: al.GetConfig})
	handler := newWSHandler(msgBus, al, "")
	handler.webchatCh = newWebchatChannel(handler)
	msgBus.SetStreamDelegate(handler)
	meta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	require.NoError(t, al.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID:      meta.ID,
		Generation:     1,
		State:          session.LifecycleRunning,
		Origin:         &session.Origin{Kind: session.OriginKindChat},
		AgentID:        "mia",
		WorkspaceID:    testHarnessWorkspaceMembershipID,
		OwnerScopeKind: session.OwnerScopeHuman,
	}))
	wc := makeTestConn()
	wc.sendCh = make(chan []byte, 1024)
	t.Cleanup(wc.close)
	bindTestConnToSession(handler, "lrp-chat", meta.ID, wc)

	sink := &askUserCardSink{h: handler}
	reg := askuser.NewRegistry(al.GetSessionStore(), &askUserResumeDispatcher{msgBus: msgBus}, askuser.Options{Sink: sink})
	sink.delayFn = reg.EffectiveDefaultSafeDelay
	handler.askUserReg = reg
	al.SetAskUserRegistry(reg)
	t.Cleanup(reg.Quiesce)

	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- al.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-done)
	})
	return &effortProductionTurn{
		al:      al,
		api:     &restAPI{agentLoop: al, homePath: config.OmnipusHomeDir(), allowedOrigin: "http://localhost:3000"},
		handler: handler,
		msgBus:  msgBus,
		wc:      wc,
		sid:     meta.ID,
	}, reg
}

func lrpFramesMatching(frames []map[string]any, callID, frameType string) []map[string]any {
	var out []map[string]any
	for _, frame := range frames {
		if frame["type"] == frameType && frame["call_id"] == callID {
			out = append(out, frame)
		}
	}
	return out
}

func lrpHasFrameType(frames []map[string]any, frameType string) bool {
	for _, frame := range frames {
		if frame["type"] == frameType {
			return true
		}
	}
	return false
}

func lrpFrameStatus(frame map[string]any) string {
	status, _ := frame["status"].(string)
	return status
}

// lrpDurationOf reads an exact non-negative integer duration_ms from a
// decoded frame. A missing key is absent; a present null, a non-number, or a
// fractional/out-of-range number is an error, never silently absent or
// truncated.
func lrpDurationOf(frame map[string]any) (int64, bool, error) {
	raw, ok := frame["duration_ms"]
	if !ok {
		return 0, false, nil
	}
	if raw == nil {
		return 0, true, fmt.Errorf("duration_ms is present as null")
	}
	number, ok := raw.(json.Number)
	if !ok {
		return 0, true, fmt.Errorf("duration_ms has type %T, want an integer JSON number", raw)
	}
	value, err := number.Int64()
	if err != nil {
		return 0, true, fmt.Errorf("duration_ms %q is not an exact int64: %w", number.String(), err)
	}
	if value < 0 {
		return 0, true, fmt.Errorf("duration_ms %d is negative", value)
	}
	return value, true, nil
}

func lrpRequireDurationAbsent(t *testing.T, frame map[string]any, message string) {
	t.Helper()
	raw, present := frame["duration_ms"]
	if present {
		t.Fatalf("%s: duration_ms must be absent, never null or 0 (got %#v)", message, raw)
	}
}

// lrpResultText reads the tool text from either carrier: the live frame sends
// a string, the saved transcript replay sends the persisted { text } object.
func lrpResultText(t *testing.T, result any) string {
	t.Helper()
	switch v := result.(type) {
	case string:
		return v
	case map[string]any:
		text, ok := v["text"].(string)
		if !ok {
			t.Fatalf("tool result object carries no text field: %v", v)
		}
		return text
	default:
		t.Fatalf("unexpected tool result shape %T: %v", result, result)
		return ""
	}
}

func lrpLiveResultFrame(t *testing.T, frames []map[string]any, callID string) map[string]any {
	t.Helper()
	results := lrpFramesMatching(frames, callID, "tool_call_result")
	require.Len(t, results, 1,
		"live: exactly one tool_call_result frame for %s, showing the parked tool work as done (got %v)", callID, results)
	return results[0]
}

func lrpDecodeFrameStrict(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var frame map[string]any
	if err := dec.Decode(&frame); err != nil {
		return nil, fmt.Errorf("decode frame: %w", err)
	}
	if frame == nil {
		return nil, fmt.Errorf("frame is JSON null")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("frame has a trailing JSON value")
		}
		return nil, fmt.Errorf("frame has trailing bytes: %w", err)
	}
	if typ, ok := frame["type"].(string); !ok || typ == "" {
		return nil, fmt.Errorf("frame has no string type field")
	}
	return frame, nil
}

func lrpFrameTypes(frames []map[string]any) []string {
	types := make([]string, 0, len(frames))
	for _, frame := range frames {
		typ, _ := frame["type"].(string)
		types = append(types, typ)
	}
	return types
}

// lrpCollectLiveFramesUntil reads live frames from wc with strict JSON
// decoding and stops only when the named boundary frame arrives, never after a
// fixed quiet period. An unreadable frame or a timeout is a test failure.
func lrpCollectLiveFramesUntil(t *testing.T, wc *wsConn, boundary, phase string) []map[string]any {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	frames := make([]map[string]any, 0)
	for {
		select {
		case raw, ok := <-wc.sendCh:
			if !ok {
				t.Fatalf("%s: live frame channel closed before %s; received %v", phase, boundary, lrpFrameTypes(frames))
			}
			frame, err := lrpDecodeFrameStrict(raw)
			if err != nil {
				t.Fatalf("%s: unreadable live frame %q: %v", phase, string(raw), err)
			}
			frames = append(frames, frame)
			if frame["type"] == boundary {
				return frames
			}
		case <-timer.C:
			t.Fatalf("%s: timed out waiting for %s frame; received %v", phase, boundary, lrpFrameTypes(frames))
		}
	}
}

func lrpReopenFrames(t *testing.T, turn *effortProductionTurn, chatID, phase string) []map[string]any {
	t.Helper()
	wc := makeTestConn()
	wc.sendCh = make(chan []byte, 1024)
	t.Cleanup(wc.close)
	turn.handler.handleAttachSession(context.Background(), chatID, turn.sid, nil, wc)
	return lrpCollectLiveFramesUntil(t, wc, "catch_up_complete", phase)
}

func lrpSessionState(t *testing.T, frames []map[string]any, phase string) gen.SessionStateFrame {
	t.Helper()
	var states []map[string]any
	for _, frame := range frames {
		if frame["type"] == "session_state" {
			states = append(states, frame)
		}
	}
	require.Len(t, states, 1, "%s: one session_state snapshot describes the reopened chat", phase)
	raw, err := json.Marshal(states[0])
	require.NoError(t, err)
	var state gen.SessionStateFrame
	require.NoError(t, json.Unmarshal(raw, &state))
	return state
}

func lrpResultFrameFromFrames(t *testing.T, frames []map[string]any, callID, phase string) map[string]any {
	t.Helper()
	starts := lrpFramesMatching(frames, callID, "tool_call_start")
	results := lrpFramesMatching(frames, callID, "tool_call_result")
	require.Len(t, starts, 1, "%s: the chip must exist: exactly one tool_call_start for %s", phase, callID)
	require.Len(t, results, 1,
		"%s: exactly one tool_call_result frame for %s, showing the parked tool work as done (got %v)", phase, callID, results)
	return results[0]
}

// lrpReplayFrames runs the real replay over the transcript and returns raw
// decoded frames, keeping absence of the optional duration_ms key visible.
func lrpReplayFrames(t *testing.T, entries []session.TranscriptEntry, terminal *askuser.PendingSet) []map[string]any {
	t.Helper()
	sink := &sliceSink{}
	rs := computeReplayStats(entries)
	_, err := streamReplay(context.Background(), "lrp-replay-session", entries, rs, sink.emit, nil, nil, terminal, nil)
	require.NoError(t, err)
	sink.mu.Lock()
	rawFrames := append([][]byte(nil), sink.frames...)
	sink.mu.Unlock()
	out := make([]map[string]any, 0, len(rawFrames))
	for _, raw := range rawFrames {
		frame, err := lrpDecodeFrameStrict(raw)
		require.NoError(t, err, "replay frame is strict JSON: %s", raw)
		out = append(out, frame)
	}
	return out
}

// lrpAssertSameResult asserts the reload frame shows the same finished result
// as the live frame: status success (never error), the same text, and the same
// duration. A zero saved duration must leave duration_ms out of the frame.
func lrpAssertSameResult(t *testing.T, phase string, live, reload map[string]any) {
	t.Helper()
	liveStatus := lrpFrameStatus(live)
	reloadStatus := lrpFrameStatus(reload)
	require.Equal(t, "success", liveStatus, "%s: live parked call shows the tool work as done (success)", phase)
	assert.NotEqual(t, "error", liveStatus, "%s: live parked call is never error", phase)
	assert.Equal(t, liveStatus, reloadStatus, "%s: reload status equals live status", phase)
	assert.NotEqual(t, "error", reloadStatus, "%s: reload parked call is never error", phase)

	liveText := lrpResultText(t, live["result"])
	reloadText := lrpResultText(t, reload["result"])
	assert.NotEmpty(t, liveText, "%s: live parked call carries its park-time tool result text", phase)
	assert.Equal(t, liveText, reloadText, "%s: reload text equals live text", phase)

	liveDuration, liveHasDuration, err := lrpDurationOf(live)
	require.NoError(t, err, "%s: live duration_ms is an exact integer", phase)
	reloadDuration, reloadHasDuration, err := lrpDurationOf(reload)
	require.NoError(t, err, "%s: reload duration_ms is an exact integer", phase)
	assert.Equal(t, liveHasDuration, reloadHasDuration, "%s: live and reload agree on duration_ms presence", phase)
	assert.Equal(t, liveDuration, reloadDuration, "%s: reload duration_ms equals live duration_ms", phase)
	if liveDuration == 0 {
		lrpRequireDurationAbsent(t, reload,
			phase+": a saved duration of 0 carries no duration_ms, so the chip reads Done and never 0ms")
	}
}

func lrpAwaitPendingQuestion(t *testing.T, turn *effortProductionTurn, reg *askuser.Registry) *askuser.PendingSet {
	t.Helper()
	var pending *askuser.PendingSet
	require.Eventually(t, func() bool {
		set, ok := reg.PendingForSession(turn.sid)
		if !ok {
			return false
		}
		pending = set
		return turn.al.GetActiveTurnHookForSession(turn.sid) == nil
	}, 8*time.Second, 10*time.Millisecond, "the live AskUserQuestion call must park the turn with a pending question")
	require.NotNil(t, pending)
	return pending
}

func lrpAwaitPendingSecret(t *testing.T, turn *effortProductionTurn) gen.SessionStateSecretRequest {
	t.Helper()
	var card gen.SessionStateSecretRequest
	require.Eventually(t, func() bool {
		for _, candidate := range turn.al.SecretRequests().Snapshot("", turn.sid) {
			if candidate.State == "pending" {
				card = candidate
				return turn.al.GetActiveTurnHookForSession(turn.sid) == nil
			}
		}
		return false
	}, 8*time.Second, 10*time.Millisecond, "the live request_secret call must park the turn with a pending secret card")
	require.NotEmpty(t, card.RequestId)
	require.NotEmpty(t, card.Fields, "the secret card carries at least one field")
	return card
}

func lrpAwaitTranscriptText(t *testing.T, turn *effortProductionTurn, want string) {
	t.Helper()
	store := turn.al.GetSessionStore()
	deadline := time.Now().Add(10 * time.Second)
	var lastErr error
	var lastFound bool
	for {
		entries, err := store.ReadTranscript(turn.sid)
		if err != nil {
			lastErr = err
		}
		lastFound = false
		if err == nil {
			for _, entry := range entries {
				if strings.Contains(entry.Content, want) {
					lastFound = true
					break
				}
			}
			if lastFound && turn.al.GetActiveTurnHookForSession(turn.sid) == nil {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the resume turn after the card closed must record %q and finish; found=%v, last transcript read error: %v",
				want, lastFound, lastErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestLiveAndReload_AskUserQuestionResultParity(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCall(tools.AskUserQuestionToolName, lrpAskArgsJSON).
		WithText("Sorted.")
	turn, reg := newLRPTurn(t, lrpStreamingProvider{provider})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	turn.handler.handleChatMessage(ctx, "lrp-chat", turn.sid, "please ask me the scope question", "mia", nil, "", "", turn.wc)
	pending := lrpAwaitPendingQuestion(t, turn, reg)
	callID := tools.AskUserQuestionToolName + "-0"

	waitingFrames := lrpCollectLiveFramesUntil(t, turn.wc, "done", "question waiting turn")
	require.True(t, lrpHasFrameType(waitingFrames, "ask_user_question"),
		"instrument: the waiting question card reached the live connection")
	liveWaiting := lrpLiveResultFrame(t, waitingFrames, callID)
	assert.Contains(t, lrpResultText(t, liveWaiting["result"]), pending.CardID,
		"instrument: the live result text is the park-time result naming the card that was raised")

	reopenedWaiting := lrpReopenFrames(t, turn, "lrp-reopen-question-waiting", "reopen while question waiting")
	reloadWaiting := lrpResultFrameFromFrames(t, reopenedWaiting, callID, "reopen while question waiting")
	lrpAssertSameResult(t, "while the question is waiting", liveWaiting, reloadWaiting)
	waitingState := lrpSessionState(t, reopenedWaiting, "reopen while question waiting")
	var reopenedCard *gen.AskUserQuestionCard
	for i := range waitingState.PendingAsks {
		if waitingState.PendingAsks[i].CardId == pending.CardID {
			reopenedCard = &waitingState.PendingAsks[i]
			break
		}
	}
	require.NotNil(t, reopenedCard, "the reopened chat carries the pending question card")
	assert.Equal(t, "pending", reopenedCard.Status)
	require.NotEmpty(t, reopenedCard.Questions)
	require.NotEmpty(t, reopenedCard.Questions[0].Options)

	answerJSON, err := json.Marshal(map[string]any{
		"type":       string(gen.WsFrameTypeAskUserAnswer),
		"card_id":    reopenedCard.CardId,
		"session_id": turn.sid,
		"answers": []map[string]any{{
			"header":   reopenedCard.Questions[0].Header,
			"selected": []string{reopenedCard.Questions[0].Options[0].Label},
		}},
	})
	require.NoError(t, err)
	var answer gen.AskUserAnswerFrame
	require.NoError(t, json.Unmarshal(answerJSON, &answer))
	turn.handler.handleAskUserAnswer(turn.wc, answer)
	lrpAwaitTranscriptText(t, turn, "Sorted.")
	resumedFrames := lrpCollectLiveFramesUntil(t, turn.wc, "done", "question resumed turn")

	allLive := append(append([]map[string]any(nil), waitingFrames...), resumedFrames...)
	liveAfter := lrpLiveResultFrame(t, allLive, callID)
	reopenedAfter := lrpReopenFrames(t, turn, "lrp-reopen-question-after", "reopen after question answered")
	reloadAfter := lrpResultFrameFromFrames(t, reopenedAfter, callID, "reopen after question answered")
	lrpAssertSameResult(t, "after the question was answered", liveAfter, reloadAfter)
	afterState := lrpSessionState(t, reopenedAfter, "reopen after question answered")
	assert.Empty(t, afterState.PendingAsks, "after the answer, reopening the chat offers no pending question card")
}

func TestLiveAndReload_RequestSecretResultParity(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCall("request_secret", lrpSecretArgsJSON).
		WithText("Stored.")
	turn, _ := newLRPTurn(t, lrpStreamingProvider{provider})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	turn.handler.handleChatMessage(ctx, "lrp-chat", turn.sid, "please ask for the API key", "mia", nil, "", "", turn.wc)
	card := lrpAwaitPendingSecret(t, turn)
	callID := "request_secret-0"

	waitingFrames := lrpCollectLiveFramesUntil(t, turn.wc, "done", "secret waiting turn")
	require.True(t, lrpHasFrameType(waitingFrames, "secret_request"),
		"instrument: the waiting secret card reached the live connection")
	liveWaiting := lrpLiveResultFrame(t, waitingFrames, callID)
	assert.Contains(t, lrpResultText(t, liveWaiting["result"]), card.RequestId,
		"instrument: the live result text is the park-time result naming the card that was raised")

	reopenedWaiting := lrpReopenFrames(t, turn, "lrp-reopen-secret-waiting", "reopen while secret waiting")
	reloadWaiting := lrpResultFrameFromFrames(t, reopenedWaiting, callID, "reopen while secret waiting")
	lrpAssertSameResult(t, "while the secret card is waiting", liveWaiting, reloadWaiting)
	waitingState := lrpSessionState(t, reopenedWaiting, "reopen while secret waiting")
	var reopenedCard *gen.SessionStateSecretRequest
	for i := range waitingState.SecretRequests {
		if waitingState.SecretRequests[i].RequestId == card.RequestId && waitingState.SecretRequests[i].State == "pending" {
			reopenedCard = &waitingState.SecretRequests[i]
			break
		}
	}
	require.NotNil(t, reopenedCard, "the reopened chat carries the pending secret card")
	require.NotEmpty(t, reopenedCard.Fields)

	values := map[string]string{reopenedCard.Fields[0].Key: lrpSecretSentinel}
	body, err := json.Marshal(gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err)
	mux := http.NewServeMux()
	turn.api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/secret-requests/"+reopenedCard.RequestId+"/submit", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = uniqueTestSourceIP()
	req = req.WithContext(context.WithValue(req.Context(), ctxkey.ConfigContextKey{}, turn.al.GetConfig()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "submit the secret card: %s", rec.Body.String())
	var saved gen.SecretRequestState
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
	require.NotNil(t, saved.ReferenceNames, "the accepted submission names the saved reference")
	require.NotEmpty(t, *saved.ReferenceNames)
	lrpAwaitTranscriptText(t, turn, "Stored.")
	resumedFrames := lrpCollectLiveFramesUntil(t, turn.wc, "done", "secret resumed turn")

	allLive := append(append([]map[string]any(nil), waitingFrames...), resumedFrames...)
	liveAfter := lrpLiveResultFrame(t, allLive, callID)
	reopenedAfter := lrpReopenFrames(t, turn, "lrp-reopen-secret-after", "reopen after secret submitted")
	reloadAfter := lrpResultFrameFromFrames(t, reopenedAfter, callID, "reopen after secret submitted")
	lrpAssertSameResult(t, "after the secret was submitted", liveAfter, reloadAfter)
	afterState := lrpSessionState(t, reopenedAfter, "reopen after secret submitted")
	// omnipus-system-agent-spec.md FR-074: a submitted request is restored from
	// the snapshot after reload. One request was raised, so exactly one entry.
	require.Len(t, afterState.SecretRequests, 1, "reopening the chat restores exactly the one submitted request")
	restored := afterState.SecretRequests[0]
	assert.Equal(t, card.RequestId, restored.RequestId)
	assert.Equal(t, "submitted", restored.State, "the restored request is the receipt, not a pending card")
	assert.Equal(t, *saved.ReferenceNames, restored.ReferenceNames, "the receipt names the saved reference")
}

func TestReplay_ParkedToolResultCarriesSavedDurationAndText(t *testing.T) {
	const askText = `{"status":"pending","card_id":"card_dur","question_count":1}`
	const secretText = "Secret request pending (request_id=req_dur_1). Wait for the person to submit or cancel the secure card."

	positive := []struct {
		name       string
		tool       string
		text       string
		durationMS int64
		params     map[string]any
	}{
		{"ask_user_question", tools.AskUserQuestionToolName, askText, 37, parkedAskParams()},
		{"request_secret", "request_secret", secretText, 41, map[string]any{"purpose": "OpenAI key", "endpoint": "https://api.openai.com/v1"}},
	}
	for _, tc := range positive {
		t.Run(tc.name+"_positive_duration", func(t *testing.T) {
			call := toolCall("dur-positive", tc.tool, "parked", tc.durationMS, tc.params, map[string]any{"text": tc.text})
			frames := lrpReplayFrames(t, []session.TranscriptEntry{assistantEntry("asking", "mia", call)}, nil)
			starts := lrpFramesMatching(frames, "dur-positive", "tool_call_start")
			results := lrpFramesMatching(frames, "dur-positive", "tool_call_result")
			require.Len(t, starts, 1, "the parked chip must exist: exactly one tool_call_start")
			require.Len(t, results, 1, "a parked call replays exactly one tool_call_result frame")
			assert.Equal(t, "success", lrpFrameStatus(results[0]), "the parked result frame carries status success")
			assert.NotEqual(t, "error", lrpFrameStatus(results[0]), "the parked result frame is never error")
			assert.Equal(t, tc.text, lrpResultText(t, results[0]["result"]),
				"the result text is the saved park-time tool text, the same as live")
			duration, present, err := lrpDurationOf(results[0])
			require.NoError(t, err)
			require.True(t, present, "a positive saved duration is carried as duration_ms")
			assert.Equal(t, tc.durationMS, duration, "duration_ms equals the saved duration")
		})
	}

	// session.ToolCall.DurationMS has no pointer: a record saved without a
	// duration and one saved with 0 both arrive as 0, and both must omit the
	// wire field so the chip reads Done, never 0ms.
	for _, tool := range []string{tools.AskUserQuestionToolName, "request_secret"} {
		t.Run(tool+"_zero_duration", func(t *testing.T) {
			call := toolCall("dur-zero", tool, "parked", 0,
				map[string]any{"note": "saved parked with no duration"}, map[string]any{"text": "saved park-time text"})
			frames := lrpReplayFrames(t, []session.TranscriptEntry{assistantEntry("asking", "mia", call)}, nil)
			results := lrpFramesMatching(frames, "dur-zero", "tool_call_result")
			require.Len(t, results, 1, "a parked call with saved duration 0 still replays one tool_call_result frame")
			lrpRequireDurationAbsent(t, results[0],
				"a saved duration of 0 carries no duration_ms, so the chip reads Done, never 0ms")
		})
	}
}

// A waiting call on another tool follows the released parked-call behaviour:
// no result frame, so it has no duration either, even when its saved duration
// is zero. The ordinary finished call beside it stays a control that keeps its
// literal 0 duration_ms field.
func TestReplay_ParkedNonCardZeroDurationHasNoResultFrameBesideOrdinaryControl(t *testing.T) {
	for _, tool := range []string{"bash", "fetch_url"} {
		t.Run(tool, func(t *testing.T) {
			const callID = "dur-parked-non-card"
			call := toolCall(callID, tool, "parked", 0,
				map[string]any{"note": "waiting non-card call with zero duration"}, nil)
			frames := lrpReplayFrames(t, []session.TranscriptEntry{
				userEntry("please run it"),
				assistantEntry("Working on it.", "mia", call),
			}, nil)
			starts := lrpFramesMatching(frames, callID, "tool_call_start")
			results := lrpFramesMatching(frames, callID, "tool_call_result")
			require.Len(t, starts, 1, "a parked %s call keeps its chip: exactly one tool_call_start", tool)
			assert.Empty(t, results,
				"a parked %s call with zero duration replays as released: no tool_call_result frame", tool)
		})
	}

	control := toolCall("dur-ordinary-control", "bash", "success", 0,
		map[string]any{"command": "true"}, map[string]any{"text": "done"})
	controlFrames := lrpReplayFrames(t, []session.TranscriptEntry{
		userEntry("run it"),
		assistantEntry("Running it.", "mia", control),
	}, nil)
	controlResults := lrpFramesMatching(controlFrames, "dur-ordinary-control", "tool_call_result")
	require.Len(t, controlResults, 1, "the ordinary zero-duration call beside it still emits one result frame")
	duration, present, err := lrpDurationOf(controlResults[0])
	require.NoError(t, err)
	require.True(t, present, "the ordinary call keeps its literal duration_ms field")
	assert.Equal(t, int64(0), duration, "the ordinary call's saved zero is preserved exactly")
}

// The zero-duration omission is only for the parked question and secret cards.
// An ordinary finished tool call keeps its saved duration display, including
// a saved 0, so a change here cannot hide other tools' times.
func TestReplay_OrdinaryToolZeroDurationKeepsDurationField(t *testing.T) {
	call := toolCall("dur-ordinary", "bash", "success", 0,
		map[string]any{"command": "true"}, map[string]any{"text": "done"})
	frames := lrpReplayFrames(t, []session.TranscriptEntry{
		userEntry("run it"),
		assistantEntry("Running it.", "mia", call),
	}, nil)
	results := lrpFramesMatching(frames, "dur-ordinary", "tool_call_result")
	require.Len(t, results, 1, "an ordinary finished tool call replays exactly one tool_call_result frame")
	duration, present, err := lrpDurationOf(results[0])
	require.NoError(t, err)
	assert.True(t, present, "an ordinary tool call keeps its duration_ms field even when the saved duration is 0")
	assert.Equal(t, int64(0), duration, "the ordinary tool's duration_ms is its saved 0, not omitted")
}

func TestLRPDurationOfSeparatesMissingFromNullAndRejectsInexactNumbers(t *testing.T) {
	value, present, err := lrpDurationOf(map[string]any{})
	assert.NoError(t, err, "a missing field is not an error")
	assert.False(t, present, "a missing field is absent")
	assert.Zero(t, value)

	_, present, err = lrpDurationOf(map[string]any{"duration_ms": nil})
	assert.True(t, present, "null is present, not missing")
	assert.Error(t, err, "a present null is rejected, never treated as absent")

	_, present, err = lrpDurationOf(map[string]any{"duration_ms": json.Number("37.9")})
	assert.True(t, present)
	assert.Error(t, err, "a fractional duration is rejected, never truncated to 37")

	_, present, err = lrpDurationOf(map[string]any{"duration_ms": "37"})
	assert.True(t, present)
	assert.Error(t, err, "a string is not a numeric duration")

	value, present, err = lrpDurationOf(map[string]any{"duration_ms": json.Number("37")})
	assert.NoError(t, err)
	assert.True(t, present)
	assert.Equal(t, int64(37), value, "an exact integer keeps its exact value")
}

func TestReplay_PendingAndRunningCallsStillHaveNoResultFrame(t *testing.T) {
	for _, status := range []string{"pending", "running"} {
		for _, tool := range []string{"bash", tools.AskUserQuestionToolName, "request_secret"} {
			t.Run(status+"_"+tool, func(t *testing.T) {
				const callID = "still-active-1"
				call := toolCall(callID, tool, status, 6, map[string]any{"note": "still in progress"}, nil)
				entries := []session.TranscriptEntry{
					userEntry("please do it"),
					assistantEntry("Working on it.", "mia", call),
				}
				frames := lrpReplayFrames(t, entries, nil)
				starts := lrpFramesMatching(frames, callID, "tool_call_start")
				results := lrpFramesMatching(frames, callID, "tool_call_result")
				require.Len(t, starts, 1, "a %s %s call keeps its chip: exactly one tool_call_start", status, tool)
				assert.Empty(t, results,
					"a %s %s call has no outcome yet and must replay with no tool_call_result frame", status, tool)
			})
		}
	}
}
