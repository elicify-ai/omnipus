package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Build the real handler so the handover sink is registered by the constructor.
func newADR085BehaviourHandler(t *testing.T, mutate ...func(*config.Config)) (*BrowserWSHandler, *agent.AgentLoop, string) {
	t.Helper()
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")

	tmpDir := t.TempDir()
	workspaceDir := filepath.Join(tmpDir, "workspace")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080, DevModeBypass: true},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         workspaceDir,
				DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens:    4096,
			},
			List: []config.AgentConfig{{ID: "mia", Home: workspaceDir}},
		},
		Sandbox: config.OmnipusSandboxConfig{
			Mode:     config.SandboxModeOff,
			AuditLog: true,
		},
	}
	cfg.Tools.Browser.LiveViewEnabled = true
	// The shipped default (#1302): a bare struct carries false, which switches
	// the whole browser family off.
	cfg.Tools.Browser.Enabled = config.DefaultConfig().Tools.Browser.Enabled
	cfg.Tools.Browser.TakeControlEnabled = true
	// A configured, never-created exec path keeps every code path in this file
	// away from a real Chromium: nothing here calls Session()/ensureStarted, and
	// if a future edit ever does it fails fast on the os.Stat instead of
	// launching a browser on a developer's machine.
	cfg.Tools.Browser.ExecPath = filepath.Join(tmpDir, "no-such-chromium-binary")
	cfg.Tools.Browser.ProfileDir = filepath.Join(tmpDir, "browser-profile")

	for _, apply := range mutate {
		apply(cfg)
	}
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	handler := newBrowserWSHandler(al, "")
	return handler, al, filepath.Join(filepath.Dir(al.GetConfig().AgentHomeBasePath()), "system")
}

// registerChatWSSink attaches a webchat channel carrying a real *WSHandler
// with one connected client, exactly the chain broadcastHandoverNotice walks
// (agentLoop -> channel manager -> "webchat" -> webchatChannel.wsHandler).
// Returns the connected client's send channel so a test can read the frames it
// was pushed.
func registerChatWSSink(t *testing.T, al *agent.AgentLoop) chan []byte {
	t.Helper()
	sendCh := make(chan []byte, 8)
	wsh := &WSHandler{sessions: map[string]*wsConn{"viewer-conn": {sendCh: sendCh}}}
	cm := channels.NewManagerForTesting(nil)
	cm.RegisterChannel("webchat", newWebchatChannel(wsh))
	al.SetChannelManager(cm)
	return sendCh
}

// awaitFrameOfType drains sendCh until a frame with the given "type" arrives,
// failing on timeout. Other frame types are skipped rather than treated as the
// answer, so an unrelated broadcast can never make this pass or fail wrongly.
func awaitFrameOfType(t *testing.T, sendCh chan []byte, frameType string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case raw := <-sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame))
			if frame["type"] == frameType {
				return frame
			}
		case <-deadline:
			t.Fatalf("no %q frame delivered to the connected chat client within %s", frameType, timeout)
		}
	}
}

// transcriptNotices returns every browser_handover_notice entry in a session's
// transcript.
func transcriptNotices(t *testing.T, store *session.UnifiedStore, chatID string) []session.TranscriptEntry {
	t.Helper()
	entries, err := store.ReadTranscript(chatID)
	require.NoError(t, err)
	var out []session.TranscriptEntry
	for _, e := range entries {
		if e.SystemSubtype == "browser_handover_notice" {
			out = append(out, e)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// 1. The operator gets the browser back.
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// 2. The waiting notice actually reaches the user.
// ---------------------------------------------------------------------------

// A request must reach the live chat and be stored under the same message ID.
func TestBrowserHandover_WritesTheNoticeAndEmitsTheLiveFrame(t *testing.T) {
	_, al, _ := newADR085BehaviourHandler(t)
	sendCh := registerChatWSSink(t, al)

	store := al.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	chatID := meta.ID

	mgr, outcome := al.BrowserManagerForAgent(context.Background(), "mia", "")
	require.Equal(t, agent.BrowserResolveOK, outcome)
	tabSet := mgr.PanelTabSetID(chatID)
	// The calling chat supplies the destination, whether or not a panel is attached.
	require.NoError(t, mgr.Live().AskPerson(chatID, "turn-1", tabSet, "please sign in to the bank"))

	// (a) PERSISTED. replay.go discriminates on the system subtype, and before
	//     this wiring existed nothing in the module ever wrote one.
	var notices []session.TranscriptEntry
	require.Eventually(t, func() bool {
		notices = transcriptNotices(t, store, chatID)
		return len(notices) == 1
	}, 3*time.Second, 20*time.Millisecond,
		"exactly one browser_handover_notice transcript entry must be written by the registered sink")
	n := notices[0]
	assert.Equal(t, session.EntryTypeSystem, n.Type,
		"FR-043a: the entry stays type `system`; system_subtype only narrows it")
	require.NotEmpty(t, n.ID, "the saved message must have an ID")
	assert.Equal(t, "The agent asks for your help in the browser: please sign in to the bank. Send a message when you are done.", n.Content)

	// (b) LIVE. The half that was wired but never proven: the frame must
	//     actually reach a connected client, with the SAME id as the entry so
	//     the SPA renders ONE message rather than two that merely read alike.
	frame := awaitFrameOfType(t, sendCh, "browser_handover_notice", 3*time.Second)
	assert.Equal(t, chatID, frame["session_id"],
		"the frame must be scoped to the chat the SPA routes it by")
	assert.Equal(t, n.ID, frame["message_id"],
		"FR-044: the live frame and the persisted entry must carry the SAME message id")
	assert.Equal(t, n.Content, frame["text"],
		"the operator must not be shown one sentence live and a different one on reload")
}

// Pin the generated wire fields used by the live and replay checks.
func TestHandoverNoticeFrame_FieldNamesMatchTheContract(t *testing.T) {
	raw, err := json.Marshal(generated.BrowserHandoverNoticeFrame{
		Type:      string(generated.WsFrameTypeBrowserHandoverNotice),
		SessionId: "chat-1",
		MessageId: "browser-handover-chat-1-1",
		Text:      "a line",
	})
	require.NoError(t, err)
	var frame map[string]any
	require.NoError(t, json.Unmarshal(raw, &frame))
	for _, field := range []string{"type", "session_id", "message_id", "text"} {
		assert.Contains(t, frame, field,
			"the generated BrowserHandoverNoticeFrame must carry %q — the SPA and the tests above "+
				"both read it by that name", field)
	}
}
