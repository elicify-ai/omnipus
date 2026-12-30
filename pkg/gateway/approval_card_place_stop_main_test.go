package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestApprovalCardPlaceFirstMainStopPreservesTaskCard(t *testing.T) {
	for _, fromHelper := range []bool{false, true} {
		name := "run"
		if fromHelper {
			name = "helper"
		}
		t.Run(name, func(t *testing.T) {
			worker := l11263Script(l11263Write(), l11263Claim())
			asker := worker
			var helpers map[string]*l11263Provider
			hold := newL11263Latch()
			if fromHelper {
				worker = l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
				worker.steps[1].wait = hold.ch
				asker = l11263Script(l11263Write())
				helpers = map[string]*l11263Provider{l11263Leaf: asker}
			}
			f := newPlacementMainStopFixture(t, newPlacementStopHeldModel(), worker, helpers)
			t.Cleanup(hold.release)
			f.startMainChat(t)
			id, run := f.startTask(t)
			asking := run
			if fromHelper {
				placementReceipt(t, worker, "delegate-"+l11263Leaf)
				asking = l11263DelegateSession(t, worker, l11263Leaf)
				f.h.requireParent(t, asking, run)
			}
			card := f.readWriteCard(t, asker, asking, run)
			f.stop(t, f.main, "stop-main-first", nil, true)
			f.afterStop(t)
			f.awaitMainStop(t)
			require.True(t, f.h.reg.isPending(card.ApprovalId), "first Stop must leave the task's exact card pending")
			snapshot := f.attach(t, run)
			require.Len(t, snapshot.PendingApprovals, 1, "opening the run must still show one pending card")
			pending := snapshot.PendingApprovals[0]
			require.Equal(t, card.ApprovalId, pending.ApprovalId)
			require.Equal(t, card.SessionId, pending.SessionId)
			require.Equal(t, card.RootSessionId, pending.RootSessionId)
			require.Equal(t, card.ToolCallId, pending.ToolCallId)
			require.Contains(t, pending.OfferedActions, "allow_once")
			reply := f.browser.do(http.MethodPost, "/api/v1/tool-approvals/"+card.ApprovalId, map[string]string{"action": "allow_once"}, true)
			defer reply.Body.Close()
			laneCRequireStatus(t, reply, http.StatusOK, "answer the same card after Stop")
			var answer gen.ToolApprovalResponse
			require.NoError(t, json.Unmarshal([]byte(laneCReadBody(t, reply)), &answer))
			require.Equal(t, card.ApprovalId, answer.ApprovalId)
			require.Equal(t, "allow_once", string(answer.Action))
			f.readResolution(t, card, "approved")
			require.Equal(t, "File written: "+l11263File+"\nlink: omnipus://file/"+placementWorkspace+"/"+l11263File,
				placementReceipt(t, asker, card.ToolCallId), "the original caller must receive the approved tool result")
			hold.release()
			f.h.awaitTaskAnswered(t, id)
		})
	}
}

func TestApprovalCardPlaceSecondMainStopWithdrawsTaskCard(t *testing.T) {
	hold := newL11263Latch()
	afterAnswer := newL11263Latch()
	worker := l11263Script(l11263Write(), l11263Claim())
	worker.steps[0].wait = hold.ch
	worker.steps[1].wait = afterAnswer.ch
	f := newPlacementMainStopFixture(t, newPlacementStopHeldModel(), worker, nil)
	t.Cleanup(hold.release)
	t.Cleanup(afterAnswer.release)
	f.startMainChat(t)
	_, run := f.startTask(t)
	al := f.h.api.agentLoop
	require.Eventually(t, func() bool {
		return al.GetActiveTurnHookForSession(run) != nil
	}, placementMainStopWait, 10*time.Millisecond, "the task must already have a live turn before the first Stop")

	// Hold the model's first tool request until the first Stop completes. The
	// card then belongs to the second press alone, even on the earlier build.
	f.stop(t, f.main, "stop-main-first", nil, true)
	f.afterStop(t)
	f.awaitMainStop(t)
	require.Empty(t, f.h.reg.pendingApprovals(), "the model has not requested the tool yet")
	hold.release()
	card := f.readWriteCard(t, worker, run, run)

	f.stop(t, f.main, "stop-main-second", strPtr("tree"), false)
	f.readResolution(t, card, "denied_cancel")
	require.False(t, f.h.reg.isPending(card.ApprovalId), "Stop all must withdraw the run's pending card")
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(run)
		return err == nil && rec.State == session.LifecycleStopped
	}, placementMainStopWait, 10*time.Millisecond, "the second Stop must stop the task, not just withdraw its card")
}

func TestApprovalCardPlaceStopInTaskWithdrawsItsCard(t *testing.T) {
	worker := l11263Script(l11263Write(), l11263Claim())
	f := newPlacementMainStopFixture(t, newPlacementStopHeldModel(), worker, nil)
	_, run := f.startTask(t)
	card := f.readWriteCard(t, worker, run, run)
	f.attach(t, run)

	f.stop(t, run, "stop-task-first", nil, true)
	f.readResolution(t, card, "denied_cancel")
	require.False(t, f.h.reg.isPending(card.ApprovalId), "Stop in the run must withdraw that run's pending card")
}

func TestApprovalCardPlaceFirstMainStopWithdrawsChatHelperCards(t *testing.T) {
	for _, depth := range []int{1, 2} {
		t.Run(fmt.Sprintf("depth-%d", depth), func(t *testing.T) {
			leaf := l11263Script(l11263Write())
			main := newPlacementStopHeldModel()
			helper := l11263Leaf
			models := map[string]*l11263Provider{l11263Leaf: leaf}
			hold := newL11263Latch()
			if depth == 2 {
				helper = l11263Middle
				middle := l11263Script(l11263Delegate(l11263Leaf))
				middle.finalGate = hold.ch
				models[l11263Middle] = middle
			}
			firstCall := l11263Delegate(helper)
			main.beforeHold = &firstCall
			f := newPlacementMainStopFixture(t, main, nil, models)
			t.Cleanup(hold.release)
			entered := f.startMainChat(t)
			var launch gen.DelegateSessionResponse
			require.NoError(t, json.Unmarshal([]byte(entered.toolResults[firstCall.ID]), &launch), "the chat must receive a helper launch receipt")
			require.NotEmpty(t, launch.SessionId)
			asking := launch.SessionId
			f.h.requireParent(t, asking, f.main)
			if depth == 2 {
				middle := models[l11263Middle]
				placementReceipt(t, middle, "delegate-"+l11263Leaf)
				grandchild := l11263DelegateSession(t, middle, l11263Leaf)
				f.h.requireParent(t, grandchild, asking)
				asking = grandchild
			}
			card := f.readWriteCard(t, leaf, asking, f.main)
			f.stop(t, f.main, "stop-main-first", nil, true)
			f.readResolution(t, card, "denied_cancel")
			f.awaitMainStop(t)
			require.False(t, f.h.reg.isPending(card.ApprovalId), "first Stop must withdraw the chat helper's card")
		})
	}
}

// Characterizes how Stop treats a scheduled check in the standing chat.
func TestApprovalCardPlaceFirstMainStopEndsScheduledCheck(t *testing.T) {
	main := newPlacementStopHeldModel()
	write := l11263Write()
	main.beforeHold = &write
	f := newPlacementMainStopFixture(t, main, nil, nil)
	al := f.h.api.agentLoop
	runner := newScheduledRunner(al, agentCheckerFunc(func(id string) bool { return id == "mia" }), f.h.ws.msgBus, nil, al.GetConfig)
	runner.home = f.h.api.homePath
	job := &cron.CronJob{
		ID: "main-stop-check", Name: heartbeatJobName(placementWorkspace, "mia"), AgentID: "mia", CreatedBy: "mia",
		SessionMode: cron.SessionModeMain, Payload: cron.CronPayload{Kind: heartbeatJobKind, Message: "Run the scheduled check."},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var finishedID string
	var runErr error
	go func() {
		defer close(done)
		finishedID, runErr = runner.RunScheduled(ctx, job)
	}()
	t.Cleanup(func() {
		cancel()
		main.release.release()
		placementStopWait(t, done, "scheduled check did not join")
	})
	entered := f.awaitMainModel(t)
	var denial gen.PermissionDenied
	require.NoError(t, json.Unmarshal([]byte(entered.toolResults[write.ID]), &denial), "scheduled Ask must return a structured refusal")
	require.Equal(t, "permission_denied", denial.Error)
	require.Equal(t, "write_file", denial.Tool)
	require.Equal(t, "auto-denied: ask-policy tool not allowed in a headless scheduled run", denial.Reason)
	require.True(t, denial.Permanent)
	require.Empty(t, f.h.reg.pendingApprovals(), "scheduled Ask does not open a card")
	require.NoFileExists(t, filepath.Join(f.h.workDir, l11263File), "scheduled Ask did not execute the write")

	f.stop(t, f.main, "stop-scheduled-first", nil, true)
	f.afterStop(t)
	f.awaitMainStop(t)
	placementStopWait(t, done, "scheduled check must return after Stop")
	require.Equal(t, f.main, finishedID, "the completed check must identify its main chat (run error: %v)", runErr)
}

const placementMainStopWait = 15 * time.Second

type placementStopModelEntry struct {
	session     string
	sessionKey  string
	toolResults map[string]string
}

type placementStopHeldModel struct {
	beforeHold *providers.ToolCall
	release    *l11263Latch
	entered    chan placementStopModelEntry
	stopped    chan struct{}
	first      sync.Once
	finish     sync.Once
	stop       sync.Once
}

func newPlacementStopHeldModel() *placementStopHeldModel {
	return &placementStopHeldModel{
		release: newL11263Latch(), entered: make(chan placementStopModelEntry, 1), stopped: make(chan struct{}),
	}
}

func (*placementStopHeldModel) GetDefaultModel() string { return "test-model" }

func (p *placementStopHeldModel) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	first := false
	p.first.Do(func() { first = true })
	if first && p.beforeHold != nil {
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{*p.beforeHold}}, nil
	}
	p.finish.Do(func() {
		observed := placementStopModelEntry{
			session: tools.ToolTranscriptSessionID(ctx), sessionKey: tools.ToolSessionKey(ctx), toolResults: map[string]string{},
		}
		for _, msg := range msgs {
			if msg.Role == "tool" {
				observed.toolResults[msg.ToolCallID] = msg.Content
			}
		}
		p.entered <- observed
	})
	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			p.stop.Do(func() { close(p.stopped) })
		}
		return nil, ctx.Err()
	case <-p.release.ch:
		return &providers.LLMResponse{Content: "Check finished."}, nil
	}
}

type placementMainStopRouter struct {
	mainID string
	main   *placementStopHeldModel
	task   *l11263Provider
}

func (*placementMainStopRouter) GetDefaultModel() string { return "test-model" }

func (p *placementMainStopRouter) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	if tools.ToolTranscriptSessionID(ctx) == p.mainID {
		return p.main.Chat(ctx, msgs, defs, model, opts)
	}
	if p.task == nil {
		return nil, errors.New("unexpected model request outside the standing chat")
	}
	return p.task.Chat(ctx, msgs, defs, model, opts)
}

type placementMainStopFixture struct {
	h                     *l11263Harness
	conn                  *websocket.Conn
	browser               *laneCBrowser
	main                  string
	mainEdge              *placementStopHeldModel
	mainTurnKey           string
	mainTurnID            string
	mainStopNoticePending bool
}

func newPlacementMainStopFixture(t *testing.T, model *placementStopHeldModel, taskModel *l11263Provider, helpers map[string]*l11263Provider) *placementMainStopFixture {
	t.Helper()
	h := newPlacementHarness(t, helpers)
	al := h.api.agentLoop
	main, err := h.api.ensureMainSession(placementWorkspace, "mia", "mia")
	require.NoError(t, err, "open the assignee's standing chat")
	meta, err := al.GetSessionStore().GetMeta(main)
	require.NoError(t, err)
	require.Equal(t, session.SessionTypeMain, meta.Type)
	require.Equal(t, "mia", meta.AgentID)
	require.Equal(t, placementWorkspace, meta.WorkspaceID)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.Provider = &placementMainStopRouter{mainID: main, main: model, task: taskModel}
	setGatewaySteerCanceller(al, agent.NewSteerCanceller(al.GetSessionLifecycleStore(), al.SteerGenerationCancel))
	t.Cleanup(func() { gatewaySteerCancellers.Delete(al) })

	cookie, signIn := laneCSeedStoreUser(t, h.api.homePath, "mia")
	mux := http.NewServeMux()
	mux.Handle(wsChatPath, h.ws)
	mux.HandleFunc("/api/v1/tool-approvals/", h.api.withAuth(h.api.HandleToolApprovals))
	server := httptest.NewServer(mux)
	t.Cleanup(h.ws.Wait)
	t.Cleanup(server.Close)
	dialer := websocket.Dialer{HandshakeTimeout: placementMainStopWait}
	header := http.Header{}
	header.Set("Origin", server.URL)
	header.Set("Cookie", middleware.SessionCookieName+"="+cookie)
	conn, resp, err := dialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+wsChatPath, header)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.NoError(t, err, "connect to the chat socket with the test sign-in")
	t.Cleanup(func() { _ = conn.Close() })
	f := &placementMainStopFixture{h: h, conn: conn, browser: laneCBrowserFromEntry(t, server, signIn), main: main, mainEdge: model}
	f.read(t, "session_state")
	f.attach(t, main)
	h.startPump(t)
	t.Cleanup(model.release.release)
	return f
}

func (f *placementMainStopFixture) startMainChat(t *testing.T) placementStopModelEntry {
	t.Helper()
	require.NoError(t, f.conn.WriteJSON(gen.MessageFrame{
		Type: "message", SessionId: &f.main, AgentId: strPtr("mia"), ClientMessageId: strPtr("main-chat-message"),
		Content: "Please check the chat's work.", Origin: &gen.SendOrigin{Kind: "chat", SessionId: &f.main},
		Metadata: map[string]any{"workspace_id": placementWorkspace},
	}))
	return f.awaitMainModel(t)
}

func (f *placementMainStopFixture) awaitMainModel(t *testing.T) placementStopModelEntry {
	t.Helper()
	select {
	case current := <-f.mainEdge.entered:
		require.Equal(t, f.main, current.session, "the held model request must belong to this standing chat")
		require.NotEmpty(t, current.sessionKey)
		turn := f.h.api.agentLoop.GetActiveTurnBySession(current.sessionKey)
		require.NotNil(t, turn, "the model's held request must still be registered")
		require.Equal(t, current.sessionKey, turn.SessionKey)
		require.NotEmpty(t, turn.TurnID)
		f.mainTurnKey, f.mainTurnID = current.sessionKey, turn.TurnID
		return current
	case <-time.After(placementMainStopWait):
		t.Fatal("the model never reached the held request in the standing chat")
		return placementStopModelEntry{}
	}
}

func (f *placementMainStopFixture) awaitMainStop(t *testing.T) {
	t.Helper()
	placementStopWait(t, f.mainEdge.stopped, "Stop must cancel the standing chat's live model request")
	require.NotEmpty(t, f.mainTurnID, "the stopped turn must have been observed at the provider before Stop")
	require.Eventually(t, func() bool {
		turn := f.h.api.agentLoop.GetActiveTurnBySession(f.mainTurnKey)
		return turn == nil || turn.TurnID != f.mainTurnID
	}, placementMainStopWait, 10*time.Millisecond, "the exact stopped turn must leave the active registry")
}

func placementStopWait(t *testing.T, edge <-chan struct{}, why string) {
	t.Helper()
	select {
	case <-edge:
	case <-time.After(placementMainStopWait):
		t.Fatal(why)
	}
}

func (f *placementMainStopFixture) startTask(t *testing.T) (string, string) {
	t.Helper()
	created := postTaskForAgent(t, f.h.api, placementWorkspace, "mia")
	advanceTaskToNext(t, f.h.api, created.Id)
	enablePlacementTaskApprovals(t, f.h, created.Id)
	f.h.startBoard(t, created)
	run := f.h.awaitTaskRunSession(t, created.Id)
	al := f.h.api.agentLoop
	meta, err := al.GetSessionStore().GetMeta(run)
	require.NoError(t, err)
	require.Equal(t, "mia", meta.AgentID, "the chat agent must also own the task run")
	require.Equal(t, f.main, meta.ParentSessionID)
	rec, err := al.GetSessionLifecycleStore().Load(run)
	require.NoError(t, err)
	require.NotNil(t, rec.Origin)
	require.Equal(t, session.OriginKindTask, rec.Origin.Kind)
	require.NotNil(t, rec.SteeredBy)
	require.Equal(t, f.main, rec.SteeredBy.SteeringSessionID, "the run must hang from the very main that Stop targets")
	return created.Id, run
}

func (f *placementMainStopFixture) read(t *testing.T, kind string) []byte {
	t.Helper()
	require.NoError(t, f.conn.SetReadDeadline(time.Now().Add(placementMainStopWait)))
	for {
		frameType, raw, err := f.conn.ReadMessage()
		require.NoError(t, err, "waiting for %s on the authenticated chat socket", kind)
		require.Equal(t, websocket.TextMessage, frameType)
		var header wsTypeOnly
		require.NoError(t, json.Unmarshal(raw, &header))
		if header.Type == kind {
			return raw
		}
		if f.mainStopNoticePending && header.Type == "error" {
			// The first main-chat Stop can publish this notice before or after
			// the pong. It never substitutes for the frame being awaited.
			stopped := agent.UserMessageForCode(agent.CodeTurnCanceled)
			var notice gen.ErrorFrame
			require.NoError(t, json.Unmarshal(raw, &notice))
			require.Equal(t, &f.main, notice.SessionId)
			require.Nil(t, notice.ClientMessageId)
			require.Nil(t, notice.FirstMessageError)
			require.Equal(t, stopped, notice.Message)
			require.NotNil(t, notice.Payload)
			require.Equal(t, "turn_canceled", notice.Payload.LlmError.Code)
			require.Equal(t, stopped, notice.Payload.LlmError.Message)
			require.False(t, notice.Payload.LlmError.Retryable)
			f.mainStopNoticePending = false
			continue
		}
		require.NotContains(t, []string{"error", "send_refused"}, header.Type, "waiting for %s, got %s", kind, raw)
	}
}

func (f *placementMainStopFixture) attach(t *testing.T, sessionID string) gen.SessionStateFrame {
	t.Helper()
	require.NoError(t, f.conn.WriteJSON(gen.AttachSessionFrame{Type: "attach_session", SessionId: sessionID}))
	var snapshot gen.SessionStateFrame
	require.NoError(t, json.Unmarshal(f.read(t, "session_state"), &snapshot))
	require.Equal(t, strPtr(sessionID), snapshot.SessionId, "the snapshot must describe the requested chat")
	var attached gen.CatchUpCompleteFrame
	require.NoError(t, json.Unmarshal(f.read(t, "catch_up_complete"), &attached))
	require.Equal(t, sessionID, attached.SessionId, "the socket must be attached to the intended chat")
	return snapshot
}

func (f *placementMainStopFixture) stop(t *testing.T, sessionID, clickID string, scope *string, freeze bool) {
	t.Helper()
	frame := gen.CancelFrame{
		Type: "cancel", SessionId: sessionID, ClientFrameId: &clickID, Scope: scope,
		Origin: &gen.SendOrigin{Kind: "chat", SessionId: &sessionID},
	}
	if sessionID == f.main && scope == nil {
		f.mainStopNoticePending = true
	}
	if freeze {
		// These scripted model turns have not displayed any answer text yet.
		frame.Shown = &struct {
			CodePoints int64   `json:"code_points"`
			MessageId  *string `json:"message_id,omitempty"`
			TurnId     *string `json:"turn_id,omitempty"`
		}{CodePoints: 0}
	}
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	t.Logf("Stop sent: %s", raw)
	require.NoError(t, f.conn.WriteMessage(websocket.TextMessage, raw))
	var ack gen.CommandReceivedFrame
	require.NoError(t, json.Unmarshal(f.read(t, "command_received"), &ack))
	require.Equal(t, gen.CommandReceivedFrame{Type: "command_received", Command: "cancel", ClientFrameId: clickID, SessionId: sessionID}, ack)
}

func (f *placementMainStopFixture) afterStop(t *testing.T) {
	t.Helper()
	// The same read loop handles this ping only after the preceding Stop
	// handler has returned. A command_received alone arrives too early.
	require.NoError(t, f.conn.WriteJSON(gen.PingFrame{Type: "ping"}))
	f.read(t, "pong")
}

func (f *placementMainStopFixture) readWriteCard(t *testing.T, model *l11263Provider, asking, shown string) gen.ToolApprovalRequiredFrame {
	t.Helper()
	entry := placementEntry(t, f.h, model, "approval-write", "write_file", asking)
	var card gen.ToolApprovalRequiredFrame
	require.NoError(t, json.Unmarshal(f.read(t, "tool_approval_required"), &card))
	require.Equal(t, entry.ApprovalID, card.ApprovalId)
	require.Equal(t, asking, card.SessionId)
	require.Equal(t, "approval-write", card.ToolCallId)
	require.Equal(t, "write_file", card.ToolName)
	require.Equal(t, strPtr(placementWorkspace), card.WorkspaceId)
	if asking == shown {
		require.Nil(t, card.RootSessionId)
	} else {
		require.Equal(t, strPtr(shown), card.RootSessionId)
	}
	return card
}

func (f *placementMainStopFixture) readResolution(t *testing.T, card gen.ToolApprovalRequiredFrame, state string) {
	t.Helper()
	var resolved gen.ToolApprovalResolvedFrame
	require.NoError(t, json.Unmarshal(f.read(t, "tool_approval_resolved"), &resolved))
	require.Equal(t, gen.ToolApprovalResolvedFrame{
		Type: "tool_approval_resolved", ApprovalId: card.ApprovalId, SessionId: &card.SessionId,
		RootSessionId: card.RootSessionId, State: state,
	}, resolved, "the gateway must resolve the same card in the same chat with the expected decision")
}
