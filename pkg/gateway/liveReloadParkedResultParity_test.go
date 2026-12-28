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
	"context"
	"encoding/json"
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
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	lrpAskArgsJSON    = `{"questions":[{"header":"Scope","question":"Single or multiplayer?","options":[{"label":"Single","description":"one player"},{"label":"Multi","description":"two players"}]}]}`
	lrpSecretArgsJSON = `{"purpose":"OpenAI key","endpoint":"https://api.openai.com/v1"}`
	lrpSecretSentinel = "SENTINEL-LRP-SECRET-VALUE"
)

// newLRPTurn wires the production live path for both parked-card tools: the
// real agent loop, the real gateway WS handler with its session hub, the real
// pending-question registry and the real secret-request registry.
func newLRPTurn(t *testing.T, provider *testutil.ScenarioProvider) (*effortProductionTurn, *askuser.Registry) {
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

// lrpDurationOf reads duration_ms from a decoded frame. Absent and present
// with zero are distinct here, because the reload frame must omit the key for
// a zero saved duration.
func lrpDurationOf(frame map[string]any) (int64, bool) {
	raw, ok := frame["duration_ms"]
	if !ok || raw == nil {
		return 0, false
	}
	value, ok := raw.(float64)
	if !ok {
		return 0, false
	}
	return int64(value), true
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
		var frame map[string]any
		require.NoError(t, json.Unmarshal(raw, &frame), "replay frame is JSON: %s", raw)
		out = append(out, frame)
	}
	return out
}

func lrpReloadResultFrame(t *testing.T, turn *effortProductionTurn, callID string, terminal *askuser.PendingSet) map[string]any {
	t.Helper()
	entries, err := turn.al.GetSessionStore().ReadTranscript(turn.sid)
	require.NoError(t, err)
	frames := lrpReplayFrames(t, entries, terminal)
	starts := lrpFramesMatching(frames, callID, "tool_call_start")
	results := lrpFramesMatching(frames, callID, "tool_call_result")
	require.Len(t, starts, 1, "reload: the chip must exist: exactly one tool_call_start for %s", callID)
	require.Len(t, results, 1,
		"reload: exactly one tool_call_result frame for %s, showing the parked tool work as done (got %v)", callID, results)
	return results[0]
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

	liveDuration, _ := lrpDurationOf(live)
	reloadDuration, reloadHasDuration := lrpDurationOf(reload)
	assert.Equal(t, liveDuration, reloadDuration, "%s: reload duration_ms equals live duration_ms", phase)
	if liveDuration == 0 {
		assert.False(t, reloadHasDuration,
			"%s: a saved duration of 0 carries no duration_ms, so the chip reads Done and never 0ms", phase)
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
	require.Eventually(t, func() bool {
		entries, err := store.ReadTranscript(turn.sid)
		if err != nil {
			return false
		}
		found := false
		for _, entry := range entries {
			if strings.Contains(entry.Content, want) {
				found = true
				break
			}
		}
		return found && turn.al.GetActiveTurnHookForSession(turn.sid) == nil
	}, 10*time.Second, 20*time.Millisecond,
		"the resume turn after the card closed must record %q and finish", want)
}

func TestLiveAndReload_AskUserQuestionResultParity(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCall(tools.AskUserQuestionToolName, lrpAskArgsJSON).
		WithText("Sorted.")
	turn, reg := newLRPTurn(t, provider)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	turn.handler.handleChatMessage(ctx, "lrp-chat", turn.sid, "please ask me the scope question", "mia", nil, "", "", turn.wc)
	pending := lrpAwaitPendingQuestion(t, turn, reg)
	callID := tools.AskUserQuestionToolName + "-0"

	waitingFrames := chatLinksFrames(turn.wc)
	require.True(t, lrpHasFrameType(waitingFrames, "ask_user_question"),
		"instrument: the waiting question card reached the live connection")
	liveWaiting := lrpLiveResultFrame(t, waitingFrames, callID)
	assert.Contains(t, lrpResultText(t, liveWaiting["result"]), pending.CardID,
		"instrument: the live result text is the park-time result naming the card that was raised")
	reloadWaiting := lrpReloadResultFrame(t, turn, callID, loadTerminalAskRecord(turn.al.GetSessionStore(), turn.sid))
	lrpAssertSameResult(t, "while the question is waiting", liveWaiting, reloadWaiting)

	answerJSON, err := json.Marshal(map[string]any{
		"type":       string(gen.WsFrameTypeAskUserAnswer),
		"card_id":    pending.CardID,
		"session_id": turn.sid,
		"answers": []map[string]any{{
			"header":   pending.Questions[0].Header,
			"selected": []string{pending.Questions[0].Options[0].Label},
		}},
	})
	require.NoError(t, err)
	var answer gen.AskUserAnswerFrame
	require.NoError(t, json.Unmarshal(answerJSON, &answer))
	turn.handler.handleAskUserAnswer(turn.wc, answer)
	lrpAwaitTranscriptText(t, turn, "Sorted.")

	allLive := append(waitingFrames, chatLinksFrames(turn.wc)...)
	liveAfter := lrpLiveResultFrame(t, allLive, callID)
	reloadAfter := lrpReloadResultFrame(t, turn, callID, loadTerminalAskRecord(turn.al.GetSessionStore(), turn.sid))
	lrpAssertSameResult(t, "after the question was answered", liveAfter, reloadAfter)
}

func TestLiveAndReload_RequestSecretResultParity(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCall("request_secret", lrpSecretArgsJSON).
		WithText("Stored.")
	turn, _ := newLRPTurn(t, provider)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	turn.handler.handleChatMessage(ctx, "lrp-chat", turn.sid, "please ask for the API key", "mia", nil, "", "", turn.wc)
	card := lrpAwaitPendingSecret(t, turn)
	callID := "request_secret-0"

	waitingFrames := chatLinksFrames(turn.wc)
	require.True(t, lrpHasFrameType(waitingFrames, "secret_request"),
		"instrument: the waiting secret card reached the live connection")
	liveWaiting := lrpLiveResultFrame(t, waitingFrames, callID)
	assert.Contains(t, lrpResultText(t, liveWaiting["result"]), card.RequestId,
		"instrument: the live result text is the park-time result naming the card that was raised")
	reloadWaiting := lrpReloadResultFrame(t, turn, callID, nil)
	lrpAssertSameResult(t, "while the secret card is waiting", liveWaiting, reloadWaiting)

	values := map[string]string{card.Fields[0].Key: lrpSecretSentinel}
	body, err := json.Marshal(gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err)
	mux := http.NewServeMux()
	turn.api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/secret-requests/"+card.RequestId+"/submit", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = uniqueTestSourceIP()
	req = req.WithContext(context.WithValue(req.Context(), ctxkey.ConfigContextKey{}, turn.al.GetConfig()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "submit the secret card: %s", rec.Body.String())
	lrpAwaitTranscriptText(t, turn, "Stored.")

	allLive := append(waitingFrames, chatLinksFrames(turn.wc)...)
	liveAfter := lrpLiveResultFrame(t, allLive, callID)
	reloadAfter := lrpReloadResultFrame(t, turn, callID, nil)
	lrpAssertSameResult(t, "after the secret was submitted", liveAfter, reloadAfter)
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
			duration, present := lrpDurationOf(results[0])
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
			_, present := lrpDurationOf(results[0])
			assert.False(t, present,
				"a saved duration of 0 or none carries no duration_ms, so the chip reads Done, never 0ms")
		})
	}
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
	duration, present := lrpDurationOf(results[0])
	assert.True(t, present, "an ordinary tool call keeps its duration_ms field even when the saved duration is 0")
	assert.Equal(t, int64(0), duration, "the ordinary tool's duration_ms is its saved 0, not omitted")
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
