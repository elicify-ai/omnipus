package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

type roundOneHandoverFixture struct {
	loop  *agent.AgentLoop
	store *session.UnifiedStore
	chat  string
	ask   func(turn, reason string) *tools.ToolResult
}

func newRoundOneHandoverFixture(t *testing.T) roundOneHandoverFixture {
	t.Helper()
	endpoint := sharedControlCDP(t, nil)
	h, al, _ := newADR085BehaviourHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
	})
	t.Cleanup(h.Wait)
	store := al.GetSessionStore()
	instance := primaryChatAgent(al.GetRegistry())
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", instance.ID)
	require.NoError(t, err)
	handover, ok := instance.Tools.GetIncludingHidden("browser_handover")
	require.True(t, ok, "browser_handover must be registered")
	ctx := tools.WithAgentID(context.Background(), instance.ID)
	ctx = tools.WithTranscriptSessionID(ctx, meta.ID)
	ctx = tools.WithWorkspaceID(ctx, testHarnessWorkspaceMembershipID)
	return roundOneHandoverFixture{
		loop: al, store: store, chat: meta.ID,
		ask: func(turn, reason string) *tools.ToolResult {
			return handover.Execute(tools.WithTurnID(ctx, turn), map[string]any{"reason": reason, "person_asked": true})
		},
	}
}

func TestBrowserWS_HandoverNoticesKeepOrderLiveAndOnReload(t *testing.T) {
	f := newRoundOneHandoverFixture(t)
	inbox := registerChatWSSink(t, f.loop)
	reasons := []string{"approve the document", "confirm the payment"}
	want := []string{
		"The agent asks for your help in the browser: approve the document. Send a message when you are done.",
		"The agent asks for your help in the browser: confirm the payment. Send a message when you are done.",
	}
	for _, reason := range reasons {
		result := f.ask("same-turn", reason)
		require.NotNil(t, result)
		require.False(t, result.IsError, "handover %q must succeed: %s", reason, result.ContentForLLM())
		require.Nil(t, result.Deferred)
	}

	liveText := make([]any, 0, len(want))
	liveIDs := make([]any, 0, len(want))
	for range want {
		frame := awaitFrameOfType(t, inbox, "browser_handover_notice", 3*time.Second)
		require.Equal(t, f.chat, frame["session_id"])
		liveText = append(liveText, frame["text"])
		liveIDs = append(liveIDs, frame["message_id"])
	}
	require.Equal(t, []any{want[0], want[1]}, liveText, "live notices must keep request order")
	require.Empty(t, inbox, "there must be exactly two live notices")
	rows := transcriptNotices(t, f.store, f.chat)
	require.Len(t, rows, 2)
	require.Equal(t, want, []string{rows[0].Content, rows[1].Content}, "stored notices must keep request order")
	require.NotEmpty(t, rows[0].ID)
	require.NotEmpty(t, rows[1].ID)
	require.NotEqual(t, rows[0].ID, rows[1].ID)
	require.Equal(t, []any{rows[0].ID, rows[1].ID}, liveIDs)

	replay := newWSHandler(bus.NewMessageBus(), f.loop, "")
	t.Cleanup(replay.Wait)
	viewer := (&attachFixture{h: replay}).newConn("reload")
	replay.handleAttachSession(context.Background(), "reload", f.chat, nil, viewer)
	var reloaded []generated.BrowserHandoverNoticeFrame
	for _, frame := range pagingDrain(t, viewer) {
		if frame.Type != "browser_handover_notice" {
			continue
		}
		var notice generated.BrowserHandoverNoticeFrame
		require.NoError(t, json.Unmarshal(frame.raw, &notice))
		reloaded = append(reloaded, notice)
	}
	require.Len(t, reloaded, 2, "reload must replay each live request once")
	for i, notice := range reloaded {
		require.Equal(t, f.chat, notice.SessionId)
		require.Equal(t, rows[i].ID, notice.MessageId, "reloaded notices must keep request order and identity")
		require.Equal(t, want[i], notice.Text, "reloaded notices must keep request order and text")
	}
}

func TestBrowserWS_HandoverTranscriptWriteFailureIsNotReportedAsSuccess(t *testing.T) {
	f := newRoundOneHandoverFixture(t)
	path := filepath.Join(f.store.BaseDir(), f.chat, "transcript.jsonl")
	require.Empty(t, transcriptNotices(t, f.store, f.chat))
	// Keep the real chat and its metadata. A directory at the log path makes the append fail.
	require.NoError(t, os.Rename(path, path+".before-fault"))
	require.NoError(t, os.Mkdir(path, 0o700))

	result := f.ask("write-failure-turn", "approve the requested payment")
	require.NotNil(t, result)
	require.True(t, result.IsError, "a failed transcript write must not be reported as a successful handover")
	require.Nil(t, result.Deferred, "a failed write must be surfaced, not deferred")
	text := result.ContentForLLM()
	// The approved success wording must not be sent on the failure path.
	require.NotContains(t, text, "browser_handover: the person was asked to do this in the browser")
	const prefix = "browser_handover: The person was not reached: "
	const suffix = ". Ask them yourself: conclude your turn and tell them in your answer what to do in the browser and to write to you when it is done."
	causeWithInstruction, ok := strings.CutPrefix(text, prefix)
	require.True(t, ok, "wrong handover failure opening: %q", text)
	cause, ok := strings.CutSuffix(causeWithInstruction, suffix)
	require.True(t, ok, "wrong handover failure instruction: %q", text)
	// The cause must identify a chat-storage failure, but its source may phrase it differently.
	cause = strings.ToLower(cause)
	require.Regexp(t, `\b(fail\w*|can(not|'t)|could not|unable|error)\b`, cause)
	require.Regexp(t, `\b(writ(e|ing|ten)|sav(e|ing|ed)|stor(e|ing|ed|age)|append\w*|persist\w*)\b`, cause)
	require.Regexp(t, `\b(chat|transcript)\b`, cause)
}
