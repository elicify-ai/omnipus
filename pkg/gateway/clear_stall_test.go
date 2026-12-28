// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Behaviour under test:
// after the agent narrates and opens a login card, cancelling the card and
// sending /clear must still deliver the /clear reply and the frame that ends
// "working" to the real browser connection. A slow outbound queue must not
// turn one streamed answer into two. The only fake is the model edge; the
// webchat channel, outbound Manager, WebSocket wire and card HTTP route are
// the production implementations.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

const (
	clearStallUser            = "clear-stall-browser-user"
	clearStallNewChatKey      = "K-clear-stall-origin1"
	clearStallNarration       = "Checking the login card first."
	clearStallSentMessage     = "Here is the answer you asked for."
	clearStallWaitReplyWindow = 6 * time.Second
	clearStallProbeText       = "clear-stall ordered probe"
	clearStallClearReply      = "Context cleared. The conversation and its history are kept; the assistant continues from here with a fresh context."
)

// clearStallProvider is the model edge only. Every call passes the start
// gate first so the test can finish browser attach and take its frame
// baseline before any model output exists.
type clearStallProvider struct {
	mu        sync.Mutex
	calls     int
	startGate chan struct{}
	startOnce sync.Once
	script    func(call int, onChunk func(string)) (*providers.LLMResponse, error)
	requests  [][]providers.Message // every model request, in call order
}

func newClearStallProvider(script func(call int, onChunk func(string)) (*providers.LLMResponse, error)) *clearStallProvider {
	return &clearStallProvider{startGate: make(chan struct{}), script: script}
}

func (p *clearStallProvider) releaseStart() {
	p.startOnce.Do(func() { close(p.startGate) })
}

func (p *clearStallProvider) GetDefaultModel() string { return "clear-stall-model" }

func (p *clearStallProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	return p.next(ctx, messages, nil)
}

func (p *clearStallProvider) ChatStream(
	ctx context.Context,
	messages []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
	onChunk func(string),
	_ providers.OnToolCallProgress,
) (*providers.LLMResponse, error) {
	return p.next(ctx, messages, onChunk)
}

func (p *clearStallProvider) next(ctx context.Context, messages []providers.Message, onChunk func(string)) (*providers.LLMResponse, error) {
	select {
	case <-p.startGate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	p.mu.Lock()
	call := p.calls
	p.calls++
	p.requests = append(p.requests, append([]providers.Message(nil), messages...))
	p.mu.Unlock()
	return p.script(call, onChunk)
}

// request returns the whole text of one model request.
func (p *clearStallProvider) request(call int) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if call >= len(p.requests) {
		return ""
	}
	var b strings.Builder
	for _, m := range p.requests[call] {
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	return b.String()
}

// holds says what one model request holds: whether a user message in it has
// newerQuestion, and whether a tool result is already there. A script decides by
// this, not by the number of the call: the loop asks again after an empty answer.
func (p *clearStallProvider) holds(call int, newerQuestion string) (newer, toolResult bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, m := range p.requests[call] {
		switch m.Role {
		case "user":
			newer = newer || strings.Contains(m.Content, newerQuestion)
		case "tool":
			toolResult = true
		}
	}
	return newer, toolResult
}

func (p *clearStallProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

var (
	_ providers.LLMProvider       = (*clearStallProvider)(nil)
	_ providers.StreamingProvider = (*clearStallProvider)(nil)
)

// clearStallSlowChannel sits only at the Manager's webchat registration. Its
// answer Send waits for the test's signal, then delegates to the real
// webchatChannel. handler.webchatCh stays unwrapped, so streamer bookkeeping
// is the production path.
type clearStallSlowChannel struct {
	*webchatChannel
	holdContent string
	entered     chan struct{}
	releaseCh   chan struct{}
	returned    chan struct{}
	enterOnce   sync.Once
	releaseOnce sync.Once
	returnOnce  sync.Once
	mu          sync.Mutex
	sendErr     error
}

func newClearStallSlowChannel(channel *webchatChannel, holdContent string) *clearStallSlowChannel {
	return &clearStallSlowChannel{
		webchatChannel: channel,
		holdContent:    holdContent,
		entered:        make(chan struct{}),
		releaseCh:      make(chan struct{}),
		returned:       make(chan struct{}),
	}
}

func (s *clearStallSlowChannel) Send(ctx context.Context, msg bus.OutboundMessage) error {
	held := msg.Channel == "webchat" && !msg.ProgressNotice && msg.Content == s.holdContent
	if held {
		s.enterOnce.Do(func() { close(s.entered) })
		select {
		case <-s.releaseCh:
		case <-ctx.Done():
		}
	}
	err := s.webchatChannel.Send(ctx, msg)
	if held {
		s.mu.Lock()
		s.sendErr = err
		s.mu.Unlock()
		s.returnOnce.Do(func() { close(s.returned) })
	}
	return err
}

func (s *clearStallSlowChannel) release() {
	s.releaseOnce.Do(func() { close(s.releaseCh) })
}

func (s *clearStallSlowChannel) err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sendErr
}

var _ channels.Channel = (*clearStallSlowChannel)(nil)

type clearStallEnv struct {
	home       string
	cookie     string
	cfg        *config.Config
	al         *agent.AgentLoop
	provider   *clearStallProvider
	slow       *clearStallSlowChannel
	handler    *WSHandler
	webchat    *webchatChannel
	mgr        *channels.Manager
	srv        *httptest.Server
	conn       *websocket.Conn
	log        *retryStopFrameLog
	mux        *http.ServeMux
	cancelRun  context.CancelFunc
	runDone    chan error
	readerDone chan struct{}
	msgBus     *bus.MessageBus
	// otherCookie signs in the second account, when the options name one.
	otherCookie string
	// settled closes when a turn gave up its fallback delivery; nil-safe to
	// wait on only when canSettle is true.
	settled   chan struct{}
	canSettle bool
	// workspaceID is the chat's workspace; empty unless the options ask.
	workspaceID string
}

// clearStallOptions adds what only some rows need to the one gateway fixture.
type clearStallOptions struct {
	slowContent     string
	otherUser       string
	credentialStore bool
	watchSettle     bool
	// workspaceChat puts the chat into a real workspace with mia on its team,
	// as a website login card demands. Off by default.
	workspaceChat bool
}

type clearStallSettler interface {
	SettleStreamedResponse(channel, chatID, turnID string, noFallback bool) bool
}

// clearStallSettleWatch is the production fallback streamer (the WSHandler)
// with one observation added: it signals after a turn said no fallback will
// follow. Every call is passed on unchanged.
type clearStallSettleWatch struct {
	*WSHandler
	once    sync.Once
	settled chan struct{}
}

func (w *clearStallSettleWatch) SettleStreamedResponse(channel, chatID, turnID string, noFallback bool) bool {
	settler, ok := any(w.WSHandler).(clearStallSettler)
	if !ok {
		return false
	}
	done := settler.SettleStreamedResponse(channel, chatID, turnID, noFallback)
	if noFallback && channel == "webchat" {
		w.once.Do(func() { close(w.settled) })
	}
	return done
}

func newClearStallEnv(t *testing.T, provider *clearStallProvider, slowContent string) *clearStallEnv {
	t.Helper()
	return newClearStallEnvWith(t, provider, clearStallOptions{slowContent: slowContent})
}

func newClearStallEnvWith(t *testing.T, provider *clearStallProvider, opts clearStallOptions) *clearStallEnv {
	t.Helper()
	slowContent := opts.slowContent
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	var cookie, otherCookie string
	users := []config.UserConfig{{Username: clearStallUser}}
	if opts.otherUser == "" {
		cookie, _ = laneCSeedStoreUser(t, home, clearStallUser)
	} else {
		cookies := laneCSeedStoreUsers(t, home, clearStallUser, opts.otherUser)
		cookie, otherCookie = cookies[clearStallUser], cookies[opts.otherUser]
		users = append(users, config.UserConfig{Username: opts.otherUser})
	}
	workspaceDir := filepath.Join(home, "workspace")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1", Port: 0,
			Users: users,
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              workspaceDir,
				DefaultModel:      config.DefaultModel{Model: provider.GetDefaultModel()},
				MaxTokens:         4096,
				MaxToolIterations: 4,
			},
			List: []config.AgentConfig{{
				ID: "mia", Name: "Mia", Type: config.AgentTypeCore, Home: workspaceDir,
			}},
		},
		Sandbox: config.OmnipusSandboxConfig{
			Mode: config.SandboxModeOff,
			ToolPolicies: map[string]string{
				"bash": "ask", "request_secret": "allow", "send_message": "allow",
			},
		},
	}
	coverFixedSkillRow(cfg)
	offerToolLevels(cfg, "request_secret", "send_message")

	workspaceID := ""
	if opts.workspaceChat {
		workspaceID = "ws_clear_stall_card"
		seedWorkspaceFileWithTeam(t, home, workspaceID, []string{"mia"})
	}

	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, provider)
	env := &clearStallEnv{home: home, cookie: cookie, otherCookie: otherCookie, cfg: cfg, al: al, provider: provider, msgBus: msgBus}
	t.Cleanup(func() { env.shutdown(t) })

	deps := &systools.Deps{Home: cfg.Agents.Defaults.Home, GetCfg: al.GetConfig}
	if opts.credentialStore {
		store := credentials.NewStore(filepath.Join(home, "credentials.json"))
		require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x39}, 32)))
		t.Cleanup(store.Close)
		deps.CredStore = store
	}
	al.WireSysagentDeps(deps)
	reg := newApprovalRegistryV2(64, 300*time.Second)
	reg.terminalRetention = 0
	handler := newWSHandler(msgBus, al, "")
	handler.approvalRegV2 = reg
	al.SetToolApprover(newPolicyApproverAdapter(reg, handler))
	env.handler = handler
	if workspaceID != "" {
		env.workspaceID = workspaceID
		handler.home = home // the gateway checks the frame's workspace, as in production
	}
	webchat := newWebchatChannel(handler)
	handler.webchatCh = webchat
	env.webchat = webchat

	mgr, err := channels.NewManager(cfg, credentials.SecretBundle{}, msgBus, media.NewFileMediaStore())
	require.NoError(t, err, "SETUP: real channels.Manager")
	env.mgr = mgr
	if opts.watchSettle {
		env.settled = make(chan struct{})
		_, env.canSettle = any(handler).(clearStallSettler)
		mgr.SetStreamFallback(&clearStallSettleWatch{WSHandler: handler, settled: env.settled})
	} else {
		mgr.SetStreamFallback(handler)
	}
	var registered channels.Channel = webchat
	if slowContent != "" {
		env.slow = newClearStallSlowChannel(webchat, slowContent)
		registered = env.slow
	}
	mgr.RegisterChannel("webchat", registered)
	require.NoError(t, mgr.StartAll(context.Background()), "SETUP: start Manager outbound dispatch")

	runCtx, cancelRun := context.WithCancel(context.Background())
	env.cancelRun = cancelRun
	env.runDone = make(chan error, 1)
	go func() {
		err := al.Run(runCtx)
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		env.runDone <- err
	}()

	srv := httptest.NewServer(handler)
	env.srv = srv
	conn := dialIdleCancelBrowser(t, srv, cookie)
	env.conn = conn
	drainAdmissionOneShot(t, conn)
	require.NoError(t, conn.SetReadDeadline(time.Time{}), "SETUP: clear admission read deadline")
	env.log = newRetryStopFrameLog()
	env.readerDone = make(chan struct{})
	go func() {
		defer close(env.readerDone)
		readClearStallSocket(t, conn, env.log)
	}()

	api := &restAPI{agentLoop: al, homePath: home, allowedOrigin: "http://localhost:3000"}
	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	env.mux = mux
	return env
}

func (env *clearStallEnv) shutdown(t *testing.T) {
	t.Helper()
	if env.provider != nil {
		env.provider.releaseStart()
	}
	if env.conn != nil {
		_ = env.conn.Close()
	}
	if env.readerDone != nil {
		select {
		case <-env.readerDone:
		case <-time.After(cancelTestTurnStartDeadline):
			t.Errorf("socket reader did not exit within %s", cancelTestTurnStartDeadline)
		}
	}
	if env.srv != nil {
		env.srv.Close()
	}
	if env.handler != nil {
		waited := make(chan struct{})
		go func() { env.handler.Wait(); close(waited) }()
		select {
		case <-waited:
		case <-time.After(cancelTestTurnStartDeadline):
			t.Errorf("websocket handler Wait did not return within %s", cancelTestTurnStartDeadline)
		}
	}
	if env.slow != nil {
		env.slow.release()
	}
	if env.cancelRun != nil {
		env.cancelRun()
	}
	if env.runDone != nil {
		select {
		case err := <-env.runDone:
			if err != nil {
				t.Errorf("agent loop Run: %v", err)
			}
		case <-time.After(cancelTestTurnStartDeadline):
			t.Errorf("agent loop Run did not exit within %s", cancelTestTurnStartDeadline)
		}
	}
	if env.mgr != nil {
		stopped := make(chan error, 1)
		go func() { stopped <- env.mgr.StopAll(context.Background()) }()
		select {
		case err := <-stopped:
			if err != nil {
				t.Errorf("channel manager StopAll: %v", err)
			}
		case <-time.After(cancelTestTurnStartDeadline):
			t.Errorf("channel manager StopAll did not return within %s", cancelTestTurnStartDeadline)
		}
	}
}

type clearStallFrame struct {
	TurnId    string `json:"turn_id"`
	MessageId string `json:"message_id"`
	Type      string `json:"type"`
	Content   string `json:"content"`
	SessionId string `json:"session_id"`
	RequestId string `json:"request_id"`
	State     string `json:"state"`
}

// clearStallDecode never hands out a half-read frame: a frame that can't be
// decoded stops the test. readClearStallSocket reports it first, by name.
func clearStallDecode(raw []byte) clearStallFrame {
	var f clearStallFrame
	if err := json.Unmarshal(raw, &f); err != nil {
		panic(fmt.Sprintf("browser frame can't be decoded: %v: %q", err, raw))
	}
	return f
}

// readClearStallSocket is readRetryStopSocket with every frame decoded on
// arrival, so a bad frame fails the test even when no matcher looks at it.
func readClearStallSocket(t testing.TB, conn *websocket.Conn, log *retryStopFrameLog) {
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var f clearStallFrame
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Errorf("browser frame can't be decoded: %v: %q", err, raw)
			continue
		}
		log.add(raw)
	}
}

func (l *retryStopFrameLog) waitDecodedWithin(from int, window time.Duration, match func(clearStallFrame) bool) (int, clearStallFrame, bool) {
	deadline := time.NewTimer(window)
	defer deadline.Stop()
	for {
		l.mu.Lock()
		for i := from; i < len(l.frames); i++ {
			f := clearStallDecode(l.frames[i])
			if match(f) {
				l.mu.Unlock()
				return i, f, true
			}
		}
		l.mu.Unlock()
		select {
		case <-deadline.C:
			return -1, clearStallFrame{}, false
		case <-l.notify:
		}
	}
}

func (l *retryStopFrameLog) waitType(t *testing.T, what, frameType string) clearStallFrame {
	t.Helper()
	raw := l.waitMatch(t, what, func(frames [][]byte) ([]byte, bool) {
		for _, raw := range frames {
			f := clearStallDecode(raw)
			if f.Type == frameType {
				return raw, true
			}
		}
		return nil, false
	})
	return clearStallDecode(raw)
}

func (l *retryStopFrameLog) frameIndexAtOrAfter(from int, match func(clearStallFrame) bool) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := from; i < len(l.frames); i++ {
		if match(clearStallDecode(l.frames[i])) {
			return i
		}
	}
	return -1
}

func (l *retryStopFrameLog) countBetween(from, to int, match func(clearStallFrame) bool) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if from < 0 {
		from = 0
	}
	if to > len(l.frames) || to < 0 {
		to = len(l.frames)
	}
	count := 0
	for i := from; i < to; i++ {
		if match(clearStallDecode(l.frames[i])) {
			count++
		}
	}
	return count
}

func (l *retryStopFrameLog) snapshotLen() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.frames)
}

func (l *retryStopFrameLog) describeFrom(from int) string {
	frames := l.snapshot()
	var b strings.Builder
	for i := from; i < len(frames); i++ {
		f := clearStallDecode(frames[i])
		fmt.Fprintf(&b, "%s", f.Type)
		if f.Content != "" {
			fmt.Fprintf(&b, "(%q)", f.Content)
		}
		if f.RequestId != "" {
			fmt.Fprintf(&b, "[request %s state %s]", f.RequestId, f.State)
		}
		if i+1 < len(frames) {
			b.WriteString(", ")
		}
	}
	if b.Len() == 0 {
		return "<none>"
	}
	return b.String()
}

func clearStallSendFrame(t *testing.T, conn *websocket.Conn, frame any) {
	t.Helper()
	raw, err := json.Marshal(frame)
	require.NoError(t, err, "marshal client frame")
	require.NoError(t, conn.SetWriteDeadline(time.Now().Add(10*time.Second)))
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, raw), "write client frame")
}

// startChatAndBind sends the first browser message, waits for its session id,
// attaches the tab (the browser's real catch-up path), and returns the frame
// baseline taken before the model is released.
func (env *clearStallEnv) startChatAndBind(t *testing.T, content string) (string, int) {
	t.Helper()
	first := gen.MessageFrame{
		Type:    "message",
		AgentId: strPtr("mia"),
		Origin:  &gen.SendOrigin{Kind: "new_chat", NewChatKey: strPtr(clearStallNewChatKey)},
		Content: content,
	}
	if env.workspaceID != "" {
		first.Metadata = map[string]any{"workspace_id": env.workspaceID}
	}
	clearStallSendFrame(t, env.conn, first)
	started := env.log.waitType(t, "session_started for the first browser message", "session_started")
	require.NotEmpty(t, started.SessionId, "SETUP: the first message must mint a session id")
	sid := started.SessionId
	clearStallSendFrame(t, env.conn, gen.AttachSessionFrame{Type: "attach_session", SessionId: sid})
	env.log.waitType(t, "catch_up_complete for the browser attach", "catch_up_complete")
	baseline := env.log.snapshotLen()
	env.provider.releaseStart()
	return sid, baseline
}

func (env *clearStallEnv) sendClear(t *testing.T, sid string) {
	t.Helper()
	clearStallSendFrame(t, env.conn, gen.MessageFrame{
		Type:            "message",
		AgentId:         strPtr("mia"),
		SessionId:       &sid,
		ClientMessageId: strPtr("clear-stall-clear-" + sid[len(sid)-8:]),
		Content:         "/clear",
		Origin:          &gen.SendOrigin{Kind: "chat", SessionId: &sid},
	})
}

func (env *clearStallEnv) cancelCard(t *testing.T, requestID string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/secret-requests/"+requestID+"/submit", strings.NewReader(`{"cancel":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", middleware.SessionCookieName+"="+env.cookie)
	req.RemoteAddr = uniqueTestSourceIP()
	req = req.WithContext(context.WithValue(req.Context(), ctxkey.ConfigContextKey{}, env.al.GetConfig()))
	rec := httptest.NewRecorder()
	env.mux.ServeHTTP(rec, req)
	require.Equalf(t, http.StatusOK, rec.Code, "cancel card: HTTP body %s", rec.Body.String())
	var state gen.SecretRequestState
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &state), "cancel card response: %s", rec.Body.String())
	require.Equal(t, gen.SecretRequestStateStateCancelled, state.State, "cancel card state")
}

// probe puts a marker at the END of the outbound queue (bus, Manager, webchat
// channel). The one webchat worker sends in order, so when the marker reaches
// the browser every delivery queued before it has been sent, late ones too.
func (env *clearStallEnv) probe(t *testing.T, sid, content string) {
	t.Helper()
	require.NoError(t, env.msgBus.PublishOutbound(context.Background(), bus.OutboundMessage{
		Channel: "webchat", ChatID: "webchat:clear-stall-probe", SessionID: sid, Content: content,
	}), "ordered probe through the real outbound queue")
}

func (env *clearStallEnv) waitClearReply(t *testing.T, from int) int {
	t.Helper()
	clearIndex, _, ok := env.log.waitDecodedWithin(from, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallClearReply
	})
	require.Truef(t, ok, "the browser did not receive the reply to /clear within %s; frames after /clear: %s",
		clearStallWaitReplyWindow, env.log.describeFrom(from))
	return clearIndex
}

func runCardCancelClearFlow(t *testing.T, withNarration bool) {
	t.Helper()
	provider := newClearStallProvider(func(call int, onChunk func(string)) (*providers.LLMResponse, error) {
		if call != 0 {
			return nil, fmt.Errorf("unexpected model call %d", call+1)
		}
		content := ""
		if withNarration {
			content = clearStallNarration
			if onChunk != nil {
				onChunk(clearStallNarration)
			}
		}
		return &providers.LLMResponse{
			Content: content,
			ToolCalls: []providers.ToolCall{{
				ID: "call-card", Type: "function", Name: "request_secret",
				Arguments: map[string]any{
					"purpose":  "OpenAI key",
					"endpoint": "https://api.openai.com/v1",
				},
			}},
		}, nil
	})
	env := newClearStallEnv(t, provider, "")
	sid, _ := env.startChatAndBind(t, "Please get my login key for the provider.")

	card := env.log.waitType(t, "secret card from the model's request_secret call", "secret_request")
	require.NotEmpty(t, card.RequestId, "secret card request id")
	require.Equal(t, sid, card.SessionId, "secret card session id")
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)

	env.cancelCard(t, card.RequestId)
	resolved := env.log.waitType(t, "secret_request_resolved after cancelling the card", "secret_request_resolved")
	require.Equal(t, card.RequestId, resolved.RequestId, "resolved frame request id")
	require.Equal(t, "cancelled", resolved.State, "resolved frame state")
	clearBaseline := env.log.snapshotLen()

	env.sendClear(t, sid)
	clearIndex := env.waitClearReply(t, clearBaseline)
	_, _, hasDone := env.log.waitDecodedWithin(clearIndex+1, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Truef(t, hasDone, "the reply to /clear arrived but the frame that ends working (done) did not; frames after /clear: %s",
		env.log.describeFrom(clearBaseline))

	probe := clearStallProbeText + " card-" + fmt.Sprint(withNarration)
	env.probe(t, sid, probe)
	probeRaw := env.log.waitMatch(t, "ordered probe token after clear", func(frames [][]byte) ([]byte, bool) {
		for i := clearBaseline; i < len(frames); i++ {
			f := clearStallDecode(frames[i])
			if f.Type == "token" && f.Content == probe {
				return frames[i], true
			}
		}
		return nil, false
	})
	_ = probeRaw
	probeIndex := env.log.frameIndexAtOrAfter(clearBaseline, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.GreaterOrEqual(t, probeIndex, clearBaseline)

	clearTokens := env.log.countBetween(clearBaseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallClearReply
	})
	require.Equalf(t, 1, clearTokens, "the /clear reply arrived %d times, want exactly once; frames after /clear: %s",
		clearTokens, env.log.describeFrom(clearBaseline))
	doneFrames := env.log.countBetween(clearBaseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Equalf(t, 1, doneFrames, "the frame that ends working after /clear arrived %d times, want exactly once; frames after /clear: %s",
		doneFrames, env.log.describeFrom(clearBaseline))
}

// TestChat_TextThenCardThenCancelThenClear_ReplyAndDoneArriveOnce is row 1:
// narration, then a login card, then Cancel, then /clear. The /clear reply and
// its done frame must reach the browser exactly once.
func TestChat_TextThenCardThenCancelThenClear_ReplyAndDoneArriveOnce(t *testing.T) {
	runCardCancelClearFlow(t, true)
}

// TestChat_CardWithoutTextThenCancelThenClear_ReplyAndDoneArriveOnce is row 4:
// the same flow without narration before the card; it works today and must
// stay green.
func TestChat_CardWithoutTextThenCancelThenClear_ReplyAndDoneArriveOnce(t *testing.T) {
	runCardCancelClearFlow(t, false)
}

// TestChat_NormalStreamedAnswerWhenDeliveryIsHeld_DeliveredOnce is row 2: the
// queued answer's Send is held until the turn has fully ended (lifecycle
// Completed), then released. The streamed answer and its done arrive once.
func TestChat_NormalStreamedAnswerWhenDeliveryIsHeld_DeliveredOnce(t *testing.T) {
	answer := "The streamed answer arrives once."
	provider := newClearStallProvider(func(call int, onChunk func(string)) (*providers.LLMResponse, error) {
		if call != 0 {
			return nil, fmt.Errorf("unexpected model call %d", call+1)
		}
		if onChunk != nil {
			onChunk(answer)
		}
		return &providers.LLMResponse{Content: answer}, nil
	})
	env := newClearStallEnv(t, provider, answer)
	sid, baseline := env.startChatAndBind(t, "Give me one normal streamed answer.")

	waitRetryStopSignal(t, env.slow.entered, "queued answer reaches the slow webchat Send")
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	env.slow.release()
	waitRetryStopSignal(t, env.slow.returned, "slow webchat Send returns after release")
	require.NoError(t, env.slow.err(), "slow Send error")

	probe := clearStallProbeText + " streamed"
	env.probe(t, sid, probe)
	env.log.waitMatch(t, "ordered probe token after streamed answer", func(frames [][]byte) ([]byte, bool) {
		for i := baseline; i < len(frames); i++ {
			f := clearStallDecode(frames[i])
			if f.Type == "token" && f.Content == probe {
				return frames[i], true
			}
		}
		return nil, false
	})
	probeIndex := env.log.frameIndexAtOrAfter(baseline, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.GreaterOrEqual(t, probeIndex, baseline)

	answerTokens := env.log.countBetween(baseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == answer
	})
	require.Equalf(t, 1, answerTokens, "the streamed answer arrived %d times, want exactly once; frames before probe: %s",
		answerTokens, env.log.describeFrom(baseline))
	doneFrames := env.log.countBetween(baseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Equalf(t, 1, doneFrames, "the streamed answer's done frame arrived %d times, want exactly once; frames before probe: %s",
		doneFrames, env.log.describeFrom(baseline))
}

// TestChat_SendMessageWithEmptyFinalTextThenClear_MessageAndReplyArriveOnce is
// row 3: the agent answers through send_message and its final text is empty;
// after /clear the sent message appears once and the /clear reply arrives.
func TestChat_SendMessageWithEmptyFinalTextThenClear_MessageAndReplyArriveOnce(t *testing.T) {
	provider := newClearStallProvider(func(call int, onChunk func(string)) (*providers.LLMResponse, error) {
		if call == 0 {
			return &providers.LLMResponse{
				ToolCalls: []providers.ToolCall{{
					ID: "call-send", Type: "function", Name: "send_message",
					Arguments: map[string]any{"content": clearStallSentMessage},
				}},
			}, nil
		}
		return &providers.LLMResponse{Content: ""}, nil
	})
	env := newClearStallEnv(t, provider, "")
	sid, turnBaseline := env.startChatAndBind(t, "Answer me through send_message, then leave the final text empty.")

	env.log.waitMatch(t, "message sent through send_message", func(frames [][]byte) ([]byte, bool) {
		for _, raw := range frames {
			f := clearStallDecode(raw)
			if f.Type == "token" && f.Content == clearStallSentMessage {
				return raw, true
			}
		}
		return nil, false
	})
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	clearBaseline := env.log.snapshotLen()

	env.sendClear(t, sid)
	clearIndex, _, ok := env.log.waitDecodedWithin(clearBaseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallClearReply
	})
	require.Truef(t, ok, "the browser did not receive the reply to /clear within %s; frames after /clear: %s",
		clearStallWaitReplyWindow, env.log.describeFrom(clearBaseline))
	_ = clearIndex

	probe := clearStallProbeText + " send-message"
	env.probe(t, sid, probe)
	env.log.waitMatch(t, "ordered probe token after send_message clear", func(frames [][]byte) ([]byte, bool) {
		for i := clearBaseline; i < len(frames); i++ {
			f := clearStallDecode(frames[i])
			if f.Type == "token" && f.Content == probe {
				return frames[i], true
			}
		}
		return nil, false
	})
	probeIndex := env.log.frameIndexAtOrAfter(clearBaseline, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.GreaterOrEqual(t, probeIndex, clearBaseline)

	messageTokens := env.log.countBetween(turnBaseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallSentMessage
	})
	require.Equalf(t, 1, messageTokens, "the send_message answer appeared %d times, want exactly once; frames: %s",
		messageTokens, env.log.describeFrom(turnBaseline))
	clearTokens := env.log.countBetween(clearBaseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallClearReply
	})
	require.Equalf(t, 1, clearTokens, "the reply to /clear appeared %d times, want exactly once; frames after /clear: %s",
		clearTokens, env.log.describeFrom(clearBaseline))
}
