//go:build s1seams

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

// A fresh real listener, loop, and service/store graph on each invocation; the
// same disposable home (and fixture credential) are passed to both boots.
func imageReviewGatewayBoot(t *testing.T) func() *wu15RoomHarness {
	t.Helper()
	home, cfg := wu15PrepareHome(t)
	const ref = "SERVER_REVIEW_IMAGE_FIXTURE"
	cfg.Agents.Defaults.ImageCreationModel = &config.ImageCreationModel{Provider: imagefixture.Provider, Model: imagefixture.Model}
	cfg.Providers = []*config.ModelConfig{{Provider: imagefixture.Provider, Model: imagefixture.Model,
		APIKeyRef: ref, AuthMethod: config.AuthMethodAPIKey}}
	offerToolLevels(cfg, "create_image", "answer_request")
	cfg.Sandbox.ToolPolicies["create_image"] = "allow"
	return func() *wu15RoomHarness {
		return wu15BootUsingStore(t, home, cfg, func() *credentials.Store {
			store := credentials.NewStore(filepath.Join(home, "image-review-credentials.json"))
			require.NoError(t, store.UnlockWithKey(make([]byte, 32)))
			require.NoError(t, store.Set(ref, imageSocketFixtureAPIKey))
			// The harness starts at setupAndStartServices, after full gateway
			// boot would normally install this same provider dependency.
			previous := providers.DefaultCredentialStore
			providers.SetDefaultCredentialStore(store)
			t.Cleanup(func() {
				providers.SetDefaultCredentialStore(previous)
				store.Close()
			})
			return store
		})
	}
}

// Replace the paid chat model, not the turn, group allocation or picture tool.
// A control and a refused-picture turn report identical usage at this edge.
type imageReviewChatModel struct {
	calls  atomic.Int32
	tools  []providers.ToolCall
	answer string
}

func (*imageReviewChatModel) GetDefaultModel() string { return "gpt-4o" }

func (p *imageReviewChatModel) Chat(_ context.Context, messages []providers.Message, offered []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	switch p.calls.Add(1) {
	case 1:
		for _, call := range p.tools {
			found := false
			for _, def := range offered {
				found = found || def.Function.Name == call.Name
			}
			if !found {
				return nil, fmt.Errorf("fixture: tool %s not offered", call.Name)
			}
		}
		return &providers.LLMResponse{FinishReason: "tool_calls", ToolCalls: p.tools,
			Usage: &providers.UsageInfo{PromptTokens: 3000, TotalTokens: 3000}}, nil
	case 2:
		for _, call := range p.tools {
			found := false
			for _, msg := range messages {
				found = found || msg.Role == "tool" && msg.ToolCallID == call.ID
			}
			if !found {
				return nil, fmt.Errorf("fixture: no result for %s", call.ID)
			}
		}
		return &providers.LLMResponse{FinishReason: "stop", Content: p.answer, Usage: &providers.UsageInfo{}}, nil
	default:
		return nil, fmt.Errorf("fixture: extra chat-model call")
	}
}

func imageReviewPictureCall(id, filename string) providers.ToolCall {
	return providers.ToolCall{ID: id, Type: "function", Name: "create_image", Arguments: map[string]any{"prompt": id, "name": filename}}
}

func imageReviewConnect(t *testing.T, h *wu15RoomHarness, sid string) (*websocket.Conn, [][]byte) {
	t.Helper()
	peer := h.connect()
	require.NoError(t, peer.WriteJSON(gen.AttachSessionFrame{Type: "attach_session", SessionId: sid}))
	var replay [][]byte
	require.NoError(t, peer.SetReadDeadline(time.Now().Add(imageHistoryWait)))
	for {
		_, raw, err := peer.ReadMessage()
		require.NoError(t, err, "gateway must finish attach to the same chat")
		kind := historyD16Type(t, raw)
		require.NotEqual(t, "error", kind, "%s", raw)
		if kind == "catch_up_complete" {
			return peer, replay
		}
		replay = append(replay, raw)
	}
}

type imageReviewTurn struct {
	done    gen.DoneFrame
	media   []gen.MediaFrame
	results map[string]gen.ToolCallResultFrame
}

func readImageReviewTurn(t *testing.T, peer *websocket.Conn, sid string) imageReviewTurn {
	t.Helper()
	observed := imageReviewTurn{results: make(map[string]gen.ToolCallResultFrame)}
	require.NoError(t, peer.SetReadDeadline(time.Now().Add(imageHistoryWait)))
	for {
		_, raw, err := peer.ReadMessage()
		require.NoError(t, err, "live picture or control turn must finish")
		kind := historyD16Type(t, raw)
		switch kind {
		case "error":
			t.Fatalf("gateway refused the fixture chat: %s", raw)
		case "media":
			var f gen.MediaFrame
			require.NoError(t, json.Unmarshal(raw, &f))
			require.Equal(t, sid, f.SessionId)
			observed.media = append(observed.media, f)
		case "tool_call_result":
			var f gen.ToolCallResultFrame
			require.NoError(t, json.Unmarshal(raw, &f))
			require.NotContains(t, observed.results, f.CallId, "one live result for each call")
			observed.results[f.CallId] = f
		case "done":
			var f gen.DoneFrame
			require.NoError(t, json.Unmarshal(raw, &f))
			if f.SessionId == sid && f.TurnId != nil && f.Stats != nil && f.Stats.Tokens != nil {
				require.False(t, f.Stats.TurnFailed != nil && *f.Stats.TurnFailed, "the priced turn completed")
				observed.done = f
				return observed
			}
		}
	}
}

func TestCreateImageGatewayRestartKeepsPicturesWithTheirAnswers(t *testing.T) {
	first := imageReviewPictureCall("restart-first-picture", "restart-first.png")
	second := imageReviewPictureCall("restart-second-picture", "restart-second.png")
	firstBytes := imagefixture.Picture(t, color.NRGBA{B: 87, A: 255})
	secondBytes := imagefixture.Picture(t, color.NRGBA{R: 191, A: 255})
	provider := imagefixture.NewServer(t, func(req imagefixture.Request) imagefixture.Reply {
		var picture []byte
		switch req.Fields["prompt"] {
		case first.ID:
			picture = firstBytes
		case second.ID:
			picture = secondBytes
		default:
			return imagefixture.Reply{Status: http.StatusBadRequest}
		}
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return provider.URL })
	boot := imageReviewGatewayBoot(t)
	old := boot()
	sid := old.main("mia")
	firstTurn := imageReviewRunPicture(t, old, sid, first, "First completed answer.", firstBytes)
	old.shutdown()

	fresh := boot()
	require.Equal(t, old.home, fresh.home, "restart uses the same durable data folder")
	require.NotSame(t, old.al.GetSessionStore(), fresh.al.GetSessionStore(), "reopened store, not merely a new socket")
	_, replay := imageReviewConnect(t, fresh, sid)
	assertA2HistoryMediaIdentifiers(t, sid, replay, map[string]string{"restart-first.png": first.ID}, "history immediately after restart")
	secondTurn := imageReviewRunPicture(t, fresh, sid, second, "Second completed answer.", secondBytes)
	// Turn IDs can repeat after restart. The two person-message boundaries
	// and the live answer receipts below identify the actual message groups.
	_, replay = imageReviewConnect(t, fresh, sid)
	assertA2HistoryMediaIdentifiers(t, sid, replay, map[string]string{"restart-first.png": first.ID, "restart-second.png": second.ID}, "history after both picture turns")
	status, body := fresh.http(http.MethodGet, "/api/v1/sessions/"+sid+"/messages?limit=20", nil)
	require.Equal(t, http.StatusOK, status, "public history after restart")
	var page gen.SessionHistoryResponse
	require.NoError(t, json.Unmarshal(body, &page))
	assertImageReviewOwners(t, page.Entries, map[string]gen.DoneFrame{first.ID: firstTurn, second.ID: secondTurn})
	requests := provider.Requests()
	require.Len(t, requests, 2, "exactly one paid request per turn across the restart")
	require.Equal(t, first.ID, requests[0].Fields["prompt"])
	require.Equal(t, second.ID, requests[1].Fields["prompt"])
}

func imageReviewRunPicture(t *testing.T, h *wu15RoomHarness, sid string, call providers.ToolCall, answer string, picture []byte) gen.DoneFrame {
	t.Helper()
	model := &imageReviewChatModel{tools: []providers.ToolCall{call}, answer: answer}
	h.pricedProvider("mia", model)
	peer, _ := imageReviewConnect(t, h, sid)
	h.startLoop()
	h.sendMain(peer, "mia", "Make "+call.ID)
	turn := readImageReviewTurn(t, peer, sid)
	h.waitMainSettled("mia")
	require.EqualValues(t, 2, model.calls.Load())
	require.Equal(t, "success", turn.results[call.ID].Status)
	require.Len(t, turn.media, 1, "this live answer carries only its own picture")
	frame := turn.media[0]
	require.NotNil(t, frame.ToolCallId)
	require.Equal(t, call.ID, *frame.ToolCallId)
	require.Len(t, frame.Parts, 1)
	require.Equal(t, call.Arguments["name"], frame.Parts[0].Filename)
	status, body := h.http(http.MethodGet, frame.Parts[0].Url, nil)
	require.Equal(t, http.StatusOK, status, "published picture is downloadable")
	require.Equal(t, picture, body, "downloaded bytes belong to this answer")
	require.NotNil(t, turn.done.MessageId)
	return turn.done
}

func assertImageReviewOwners(t *testing.T, entries []gen.Message, want map[string]gen.DoneFrame) {
	t.Helper()
	groupByCall, answerByGroup := make(map[string]string), make(map[string]string)
	var group string
	for _, entry := range entries {
		if entry.Role != nil && *entry.Role == "user" && entry.Content != nil {
			group = *entry.Content
		}
		if entry.Role != nil && *entry.Role == "assistant" && entry.Content != nil && *entry.Content != "" {
			answerByGroup[group] = entry.Id
		}
		if entry.ToolCalls == nil {
			continue
		}
		for _, call := range *entry.ToolCalls {
			if call.Tool != "create_image" {
				continue
			}
			require.NotContains(t, groupByCall, call.Id, "one saved picture row per call")
			require.Contains(t, want, call.Id, "no extra created picture in the reloaded chat")
			require.NotNil(t, entry.TurnId)
			require.Equal(t, *want[call.Id].TurnId, *entry.TurnId)
			require.NotNil(t, call.Media)
			require.Len(t, *call.Media, 1)
			groupByCall[call.Id] = group
		}
	}
	wantGroupByCall := make(map[string]string)
	for id, answer := range want {
		personMessage := "Make " + id
		wantGroupByCall[id] = personMessage
		require.Equal(t, *answer.MessageId, answerByGroup[personMessage], "the actual live answer is present in its reopened message group")
	}
	require.Equal(t, wantGroupByCall, groupByCall, "each picture row must keep its original answer across restart")
}

// FR-43 / S-37: the public room allocation follows only matched chat usage,
// whether the same room makes no picture request or makes one that is refused.
func TestRefusedPictureLeavesSameShownGroupCost(t *testing.T) {
	provider := imagefixture.NewServer(t, func(_ imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusInternalServerError,
			Body: []byte(`{"error":{"message":"fixture refused the picture"},"usage":{"total_tokens":900000}}`)}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return provider.URL })
	h := imageReviewGatewayBoot(t)()
	room := h.create("squad", "Price comparison", "mia", "jim")
	before := h.snapshot(room.Id).AllocatedCostMicroUsd
	baseline, control := imageReviewRunRoom(t, h, room.Id, "same-room-control", nil)
	require.Empty(t, provider.Requests(), "control chat doesn't call the picture provider")
	require.Greater(t, baseline.AllocatedCostMicroUsd, before, "the public room receives a nonzero chat-model charge")
	require.False(t, baseline.AllocatedCostUnpriced)
	picture := imageReviewPictureCall("same-room-refused-picture", "refused.png")
	after, refused := imageReviewRunRoom(t, h, room.Id, "same-room-refusal", &picture)
	require.Equal(t, "error", refused.results[picture.ID].Status, "the real provider refused the picture")
	require.Empty(t, refused.media, "a refused picture produced no media")
	requests := provider.Requests()
	require.Len(t, requests, 1, "one confirmed refusal, not an unsent fixture")
	require.Equal(t, picture.ID, requests[0].Fields["prompt"])
	want := baseline.AllocatedCostMicroUsd - before
	require.Equal(t, want, after.AllocatedCostMicroUsd-baseline.AllocatedCostMicroUsd, "the refused picture must not change the shown group cost versus the same chat without a picture")
	require.False(t, after.AllocatedCostUnpriced)
	require.NotNil(t, control.done.Stats.Cost)
	require.NotNil(t, refused.done.Stats.Cost)
	require.Positive(t, *control.done.Stats.Cost)
	require.Equal(t, *control.done.Stats.Cost, *refused.done.Stats.Cost, "visible turn cost also excludes the refused picture")
}

func imageReviewRunRoom(t *testing.T, h *wu15RoomHarness, room, id string, picture *providers.ToolCall) (gen.RoomSnapshotFrame, imageReviewTurn) {
	t.Helper()
	// Stop and settle the main before staging the next room input, so it cannot
	// race provider installation or consume that input in a previous turn.
	// Use the harness's warm-up provider directly, not the previous priced route.
	inst, ok := h.al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.Candidates = nil
	inst.StoreProviderPool(nil)
	h.stopMain("mia")
	h.post(room, id, "@Mia compare the same chat work")
	request := wu15Delivery(t, wu15FindEntry(t, h.snapshot(room), id), "mia")
	h.waitState(room, request.RequestId, "held")
	answer := providers.ToolCall{ID: "answer-" + id, Type: "function", Name: "answer_request",
		Arguments: map[string]any{"request_id": request.RequestId, "text": "Finished the comparison."}}
	calls := []providers.ToolCall{answer}
	if picture != nil {
		calls = append([]providers.ToolCall{*picture}, calls...)
	}
	model := &imageReviewChatModel{tools: calls, answer: "Finished the comparison."}
	h.pricedProvider("mia", model)
	sid := h.main("mia")
	peer, _ := imageReviewConnect(t, h, sid)
	// In both measured turns: one room input plus the same one web input.
	h.sendMain(peer, "mia", "Continue the comparison.")
	turn := readImageReviewTurn(t, peer, sid)
	h.waitMainSettled("mia")
	require.EqualValues(t, 2, model.calls.Load(), "two equal-usage chat-model calls, with no reminder or retry")
	return h.waitState(room, request.RequestId, "answered"), turn
}
