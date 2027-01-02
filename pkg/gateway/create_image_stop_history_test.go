//go:build s1seams

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/media/mediatest"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

const (
	imageHistoryShownCall = "shown-before-stop"
	imageHistorySavedCall = "saved-after-stop"
	imageHistoryWait      = 15 * time.Second // Fixture watchdog, not the Stop grace period.
)

type imageHistoryModel struct{ calls atomic.Int32 }

func (*imageHistoryModel) GetDefaultModel() string { return "picture-history-script" }

func (m *imageHistoryModel) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition,
	_ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	switch m.calls.Add(1) {
	case 1:
		calls := make([]providers.ToolCall, 0, 2)
		for _, id := range []string{imageHistoryShownCall, imageHistorySavedCall} {
			call := providers.FunctionCall{Name: "create_image", Arguments: fmt.Sprintf(`{"prompt":%q,"name":%q}`, id, id+".png")}
			calls = append(calls, providers.ToolCall{ID: id, Type: "function", Name: call.Name, Function: &call})
		}
		return &providers.LLMResponse{FinishReason: "tool_calls", ToolCalls: calls}, nil
	case 2:
		return &providers.LLMResponse{FinishReason: "stop", Content: "I finished the picture requests."}, nil
	default:
		return nil, fmt.Errorf("picture history fixture: unexpected chat request")
	}
}

func imageHistoryFixture(t *testing.T) *attachFixture {
	t.Helper()
	const agentID, credName = "picture-history-agent", "IMAGE_HISTORY_FIXTURE"
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{DefaultModel: config.DefaultModel{Model: "picture-history-script"},
				MaxTokens: 4096, MaxToolIterations: 8,
				ImageCreationModel: &config.ImageCreationModel{Provider: imagefixture.Provider, Model: imagefixture.Model},
			},
			List: []config.AgentConfig{{ID: agentID, Name: "Picture History Agent", Type: config.AgentTypeCustom}},
		},
		Providers: []*config.ModelConfig{{Provider: imagefixture.Provider, Model: imagefixture.Model,
			APIKeyRef: credName, AuthMethod: config.AuthMethodAPIKey}},
		Sandbox: config.OmnipusSandboxConfig{ToolPolicies: map[string]string{"create_image": "allow"}},
	}
	offerToolLevels(cfg, "create_image")
	b := bus.NewMessageBus()
	t.Cleanup(b.Close)
	al := mustAgentLoop(t, cfg, b, &imageHistoryModel{})
	registered, ok := al.GetRegistry().GetAgent(agentID)
	require.True(t, ok)
	if _, present := registered.Tools.Get("create_image"); !present {
		t.Fatal("BLOCKED: create_image not registered in the loop — required by #2310 T-27 live, reconnect, reopen and older pages")
	}
	cred := credentials.NewStore(filepath.Join(t.TempDir(), "image-history-credentials.json"))
	require.NoError(t, cred.UnlockWithKey(make([]byte, 32)))
	t.Cleanup(cred.Close)
	require.NoError(t, cred.Set(credName, "noncredential-test-value"))
	al.SetSysagentDeps(&systools.Deps{CredStore: cred})
	ms := mediatest.NewFileMediaStore(t)
	al.SetMediaStore(ms)
	h := newWSHandler(b, al, "")
	h.home = config.OmnipusHomeDir()
	manager, err := channels.NewManager(cfg, nil, b, ms)
	require.NoError(t, err)
	h.webchatCh = newWebchatChannel(h)
	manager.SetStreamFallback(h)
	manager.RegisterChannel("webchat", h.webchatCh)
	al.SetChannelManager(manager)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		stopCtx, stop := context.WithTimeout(context.Background(), imageHistoryWait)
		defer stop()
		assert.NoError(t, manager.StopAll(stopCtx))
	})
	require.NoError(t, manager.StartAll(ctx))
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
	return &attachFixture{h: h, store: store, sid: meta.ID, loop: al}
}

func TestA2CreateImageStopPreservesMediaBeforeStopAcrossGatewayReads(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{B: 157, A: 255})
	release, flushed, exited := make(chan struct{}), make(chan error, 1), make(chan bool, 1)
	var once sync.Once
	finishReply := func() { once.Do(func() { close(release) }) }
	defer finishReply()
	server := imagefixture.NewServer(t, func(req imagefixture.Request) imagefixture.Reply {
		reply := imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
		if req.Fields["prompt"] == imageHistorySavedCall {
			reply.Release, reply.Flushed, reply.Exited = release, flushed, exited
		}
		return reply
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return server.URL })
	f := imageHistoryFixture(t)
	const chat, agentID = "picture-live-view", "picture-history-agent"
	view := f.newConn(chat)
	f.h.handleAttachSession(context.Background(), chat, f.sid, nil, view)
	initial := pagingDrain(t, view)
	require.GreaterOrEqual(t, indexOfType(initial, "session_snapshot"), 0, "first tab bound to the session before the turn")
	cursor := f.head()

	ctx, cancel := context.WithTimeout(context.Background(), imageHistoryWait)
	defer cancel()
	turn := make(chan error, 1)
	joined := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		imageHistoryAwait(t, joined, "turn goroutine exit")
	})
	go func() {
		defer close(joined)
		_, err := f.loop.ProcessScheduled(ctx, agentID, f.sid, "Make two pictures.", "webchat", chat)
		turn <- err
	}()
	require.NoError(t, imageHistoryAwait(t, flushed, "second answer held one byte short"))
	preStop := awaitImageHistoryMedia(t, ctx, view)
	assertImageHistoryMedia(t, f.sid, preStop, imageHistoryShownCall)
	out, err := f.loop.RequestCancel(ctx, agent.CancelScope{SessionID: f.sid, TurnOnly: true},
		agent.CancelCanceller{UserID: "fixture-person", Channel: "webchat"}, agent.CancelHooks{})
	require.NoError(t, err)
	require.True(t, out.Fired, "Stop must be accepted while the second response is incomplete")
	finishReply()
	require.False(t, imageHistoryAwait(t, exited, "last answer byte released in grace"))
	require.NoError(t, imageHistoryAwait(t, turn, "picture turn completion"))
	assertImageHistoryRequests(t, server.Requests(), imageHistoryShownCall, imageHistorySavedCall)
	assertImageReviewFiles(t, picture)
	postStop := pagingDrain(t, view)
	assertImageReloadMedia(t, f.sid, postStop) // No new picture frame after Stop.
	live := append(preStop, postStop...)
	assertImageHistoryFrames(t, f.sid, live)

	resume := f.newConn("picture-reconnect-view")
	f.h.handleAttachSession(ctx, "picture-reconnect-view", f.sid, f.cursorAt(cursor), resume)
	catchup := pagingDrain(t, resume)
	done := indexOfType(catchup, "catch_up_complete")
	require.GreaterOrEqual(t, done, 0)
	require.Equal(t, "incremental", catchup[done].Mode, "this is a cursor reconnect, not a second snapshot")
	assertImageHistoryFrames(t, f.sid, catchup)

	reopen := f.newConn("picture-reopen-view")
	f.h.handleAttachSession(ctx, "picture-reopen-view", f.sid, nil, reopen)
	snap := pagingDrain(t, reopen)
	require.GreaterOrEqual(t, indexOfType(snap, "session_snapshot"), 0)
	assertImageHistoryFrames(t, f.sid, snap)

	api := pagingAPIForAttach(f)
	assertImageHistoryPage(t, pagingRead(t, api, f.sid, ""))
	for i := 0; i < 20; i++ {
		_, err := f.store.AppendTranscriptAddressed(f.sid, session.TranscriptEntry{
			ID: fmt.Sprintf("picture-filler-%02d", i), Role: "user", Content: "later history control",
			Timestamp: time.Now().UTC().Add(time.Duration(i+1) * time.Second), ViewMembership: session.ViewMembershipChat,
		})
		require.NoError(t, err)
	}
	latest := pagingRead(t, api, f.sid, "limit=20")
	require.NotNil(t, latest.NextBefore, "the two calls must move to an older page")
	assertImageHistoryPage(t, pagingRead(t, api, f.sid, "limit=20&before="+*latest.NextBefore))
}

func imageHistoryAwait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(imageHistoryWait):
		t.Fatalf("fixture: waiting for %s", what)
		var zero T
		return zero
	}
}

// awaitImageHistoryMedia reads the live tab without touching the held provider
// reply. Keep the frames for the exact media check and the later live history check.
func awaitImageHistoryMedia(t *testing.T, ctx context.Context, view *wsConn) []wireFrame {
	t.Helper()
	var frames []wireFrame
	for {
		select {
		case raw := <-view.sendCh:
			frame := decodeWire(t, raw)
			frames = append(frames, frame)
			if frame.Type == "media" {
				return frames
			}
		case <-ctx.Done():
			t.Fatalf("first picture did not reach the live tab while the second reply was held: %v (frames: %v)", ctx.Err(), typesOf(frames))
			return nil
		}
	}
}

func assertImageHistoryRequests(t *testing.T, requests []imagefixture.Request, want ...string) {
	t.Helper()
	prompts := make([]string, 0, len(requests))
	for _, req := range requests {
		prompt, ok := req.Fields["prompt"].(string)
		require.True(t, ok, "picture request must carry a string prompt")
		prompts = append(prompts, prompt)
	}
	require.ElementsMatch(t, want, prompts, "exactly one provider request per picture, in either arrival order")
}

func assertImageHistoryMedia(t *testing.T, sid string, frames []wireFrame, only string) {
	t.Helper()
	var names []string
	for _, f := range frames {
		if f.Type != "media" {
			continue
		}
		var m generated.MediaFrame
		require.NoError(t, json.Unmarshal(f.raw, &m))
		assert.Equal(t, sid, m.SessionId)
		require.NotNil(t, m.ToolCallId, "the already shown picture keeps its call id on every gateway read")
		assert.Equal(t, only, *m.ToolCallId)
		require.Len(t, m.Parts, 1)
		names = append(names, m.Parts[0].Filename)
		assert.Equal(t, "image/png", m.Parts[0].ContentType)
	}
	require.Equal(t, []string{only + ".png"}, names, "exactly the pre-Stop picture reaches the destination, never the active picture")
}

func assertImageHistoryFrames(t *testing.T, sid string, frames []wireFrame) {
	t.Helper()
	assertImageHistoryMedia(t, sid, frames, imageHistoryShownCall)
	statuses := map[string]string{}
	for _, f := range frames {
		if f.Type != "tool_call_result" {
			continue
		}
		var result generated.ToolCallResultFrame
		require.NoError(t, json.Unmarshal(f.raw, &result))
		require.Equal(t, sid, result.SessionId)
		require.Equal(t, "create_image", result.Tool)
		require.NotContains(t, statuses, result.CallId, "no duplicate result in a single view")
		statuses[result.CallId] = result.Status
		assertImageHistoryResult(t, result.Result, result.CallId, result.CallId == imageHistoryShownCall)
	}
	assert.Equal(t, map[string]string{imageHistoryShownCall: "success", imageHistorySavedCall: "success"}, statuses,
		"both calls finish; the one saved in grace never becomes an error or a cancelled call")
}

func assertImageHistoryPage(t *testing.T, page generated.SessionHistoryResponse) {
	t.Helper()
	statuses := map[string]string{}
	for _, entry := range page.Entries {
		if entry.ToolCalls == nil {
			continue
		}
		for _, call := range *entry.ToolCalls {
			require.Equal(t, "create_image", call.Tool)
			require.NotContains(t, statuses, call.Id)
			statuses[call.Id] = string(call.Status)
			require.NotNil(t, call.Result, "both successful calls preserve their result on the selected page")
			result := *call.Result
			if call.Id == imageHistoryShownCall {
				require.Contains(t, result, "media", "positive control: page retained the already-shown descriptor")
			} else {
				assert.NotContains(t, result, "media", "page must not manufacture a descriptor for the stopped picture")
			}
			assertImageHistoryResult(t, result, call.Id, call.Id == imageHistoryShownCall)
		}
	}
	require.Equal(t, map[string]string{imageHistoryShownCall: "success", imageHistorySavedCall: "success"}, statuses)
}

func assertImageHistoryResult(t *testing.T, result any, id string, shown bool) {
	t.Helper()
	text, _ := result.(string)
	if fields, ok := result.(map[string]any); ok {
		text, _ = fields["text"].(string)
	}
	for _, line := range strings.Split(text, "\n") {
		var shape map[string]json.RawMessage
		var parsed generated.CreateImageResult
		if json.Unmarshal([]byte(line), &shape) == nil && json.Unmarshal([]byte(line), &parsed) == nil &&
			parsed.Path != "" && (string(shape["shown"]) == "true" || string(shape["shown"]) == "false") {
			assert.Equal(t, "images/"+id+".png", parsed.Path)
			assert.Equal(t, shown, parsed.Shown)
			return
		}
	}
	t.Fatalf("call %s lacks the required path/shown line", id)
}
