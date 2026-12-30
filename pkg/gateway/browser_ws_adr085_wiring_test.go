package gateway

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// newBrowserWSHandlerBody returns the source text of newBrowserWSHandler's
// body, for the registration assertions below. It reads the whole
// browser_ws*.go family, not browser_ws.go by name, so the guard keeps
// covering the constructor wherever a job split moves it.
func newBrowserWSHandlerBody(t *testing.T) string {
	t.Helper()
	return sliceFromMarkerForTest(t, readBrowserWsSourcesForTest(t), "func newBrowserWSHandler(")
}

func TestNewBrowserWSHandler_RegistersEveryADR085Seam(t *testing.T) {
	assert.Contains(t, newBrowserWSHandlerBody(t), "SetHandoverNoticeSink(",
		"the constructor must connect handover requests to the chat")
}

func TestHandoverNoticeText_RendersReasonAndNextStep(t *testing.T) {
	assert.Equal(t, "The agent asks for your help in the browser: please sign in to the bank. Send a message when you are done.",
		handoverNoticeText(browser.HandoverNotice{Reason: "please sign in to the bank"}))
	blank := handoverNoticeText(browser.HandoverNotice{Reason: "   "})
	assert.Equal(t, "The agent asks for your help in the browser. Send a message when you are done.", blank)
}

// TestHandoverNoticeID_IsDeterministicPerRequest is BROWSER-FR-044. The id must
// be stable for one request (so the live frame and the persisted entry
// converge on ONE message in the SPA, whose reducer drops a notice whose id it
// already holds) and different across requests and across chats.
func TestHandoverNoticeID_IsDeterministicPerRequest(t *testing.T) {
	a := handoverNoticeID("chat-1", 1700000000000000000)
	assert.Equal(t, a, handoverNoticeID("chat-1", 1700000000000000000),
		"the same request must yield the same id, or live and replay render two lines that merely read alike")
	assert.NotEqual(t, a, handoverNoticeID("chat-1", 1700000000000000001),
		"a later request must yield a different id, or a genuine fresh request is suppressed")
	assert.NotEqual(t, a, handoverNoticeID("chat-2", 1700000000000000000),
		"two chats must not share a notice id")
}

// TestOnHandoverNotice_PersistsTheLineReplayCanRead is BROWSER-FR-043/FR-043a
// end to end through the production emitter: the persisted entry must carry
// the `browser_handover_notice` system subtype replay.go discriminates on —
// never a content prefix — and the same message id the live frame uses.
func TestOnHandoverNotice_PersistsTheLineReplayCanRead(t *testing.T) {
	h, al := newBrowserWSTestHandler(t, nil)
	store := al.GetSessionStore()
	require.NotNil(t, store, "test setup: the harness must provide a session store")

	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err, "test setup: creating the chat session")
	chatID := meta.ID

	const askedAt = int64(1700000000000000000)
	require.NoError(t, h.onHandoverNotice(browser.HandoverNotice{
		ChatSessionID:   chatID,
		Reason:          "please sign in to the bank",
		AskedAtUnixNano: askedAt,
	}))

	entries, err := store.ReadTranscript(chatID)
	require.NoError(t, err)

	var notices []session.TranscriptEntry
	for _, e := range entries {
		if e.SystemSubtype == "browser_handover_notice" {
			notices = append(notices, e)
		}
	}
	require.Len(t, notices, 1,
		"exactly one browser_handover_notice entry must have been written; replay.go reads this "+
			"subtype and, before this wiring existed, nothing ever wrote it")
	n := notices[0]
	assert.Equal(t, session.EntryTypeSystem, n.Type,
		"FR-043a: the entry's type stays `system`; system_subtype only narrows it")
	assert.Equal(t, handoverNoticeID(chatID, askedAt), n.ID,
		"FR-044: the persisted id must be the SAME deterministic id the live frame carries")
	assert.Contains(t, n.Content, "please sign in to the bank",
		"the persisted line must carry the reason the operator needs to act on")
}

// A request belongs to the chat that asked, even if a different chat is watching.
func TestOnHandoverNotice_PrefersTheRequestingChat(t *testing.T) {
	endpoint := sharedControlCDP(t, nil)
	h, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
	})
	t.Cleanup(h.Wait)
	inbox := registerChatWSSink(t, al)
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	store := al.GetSessionStore()
	require.NotNil(t, store)
	agentID := primaryChatAgent(al.GetRegistry()).ID
	askedFrom, err := store.NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	watching, err := store.NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	require.NotEqual(t, askedFrom.ID, watching.ID)
	attachSharedControlSocket(t, server, agentID, watching.ID)

	require.NoError(t, h.onHandoverNotice(browser.HandoverNotice{
		ChatSessionID:   askedFrom.ID,
		AskedAtUnixNano: 1700000000000000000,
	}))
	notices := transcriptNotices(t, store, askedFrom.ID)
	require.Len(t, notices, 1, "the handover must be saved in the requesting chat")
	const want = "The agent asks for your help in the browser. Send a message when you are done."
	require.Equal(t, want, notices[0].Content)
	live := awaitFrameOfType(t, inbox, "browser_handover_notice", 3*time.Second)
	require.Equal(t, askedFrom.ID, live["session_id"], "the live notice must route to the requesting chat")
	require.Equal(t, notices[0].ID, live["message_id"])
	require.Equal(t, want, live["text"])
	require.Empty(t, transcriptNotices(t, store, watching.ID), "the attached chat must not receive the request")

	// With no requesting chat, do not guess a destination from the open panel.
	require.ErrorContains(t, h.onHandoverNotice(browser.HandoverNotice{}), "chat")
	require.Equal(t, notices, transcriptNotices(t, store, askedFrom.ID))
	require.Empty(t, transcriptNotices(t, store, watching.ID))
}
