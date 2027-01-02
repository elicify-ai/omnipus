package agent

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/effortdialect"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row20_MessageEffortOutranksConversationAndContinues(t *testing.T) {
	const agentEffort, conversationEffort, messageEffort = "medium", "low", "high"
	installConversationCatalog(t, []string{conversationEffort, agentEffort, messageEffort}, false, true)
	ep, endpoint := newRejectionEndpoint(t, 0, 0)
	al, store := fullEffortRequestLoop(t, endpoint, agentEffort, nil)
	sid := containmentSessionID
	home := config.OmnipusHomeDir()
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(home, "inbox")), session.NewLifecycleStore(filepath.Join(home, "lifecycle")))
	mintGenuineBootEpochForLoop(t, al)
	require.NoError(t, cfgfile.Save(filepath.Join(home, "config.json"), al.GetConfig()))
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	turn := func(text, style string) {
		t.Helper()
		msg := containmentTurn(text)
		msg.GatewayUserID, msg.UserInitiated, msg.OperatorPrompt = "scope-effort-owner", true, true
		if style != "" {
			msg.Metadata = map[string]string{effortdialect.EffortOptionKey: style}
		}
		answer, _, err := al.processMessage(ctx, msg)
		require.NoError(t, err)
		require.Equal(t, "ok", answer, "assistant completed the measured provider turn")
	}
	turn("agent default effort", "")
	// The actual channel command sets the durable preference. Web directs
	// people to the picker instead, so it is not the command's write surface.
	command := containmentTurn("/effort " + conversationEffort)
	command.Channel = "telegram"
	command.UserInitiated, command.OperatorPrompt = true, true
	commandReply, _, err := al.processMessage(ctx, command)
	require.NoError(t, err)
	require.Contains(t, commandReply, "Low")
	require.Equal(t, conversationEffort, conversationValue(t, store, sid))
	turn("conversation effort without explicit choice", "")
	turn("explicit one-message effort", messageEffort)
	require.NoError(t, al.asyncNotifier.Notify(ctx, AsyncNotifyEvent{
		Channel: "webchat", ChatID: sid, AgentID: testDefaultAgentID, TranscriptSessionID: sid,
		Content: "the prior work has finished", SourceKind: "fixture_background_result",
	}))
	select {
	case msg := <-al.bus.InboundChan():
		require.Equal(t, sid, msg.AsyncTranscriptSessionID)
		require.False(t, msg.OperatorPrompt)
		answer, _, err := al.processMessage(ctx, msg)
		require.NoError(t, err)
		require.Equal(t, "ok", answer)
	case <-ctx.Done():
		t.Fatal("background notifier did not publish the real continuation")
	}
	turn("new ordinary message without explicit effort", "")
	bodies := ep.snapshot()
	want := []string{agentEffort, conversationEffort, messageEffort, messageEffort, conversationEffort}
	require.Len(t, bodies, len(want), "five serving requests; /effort itself is not a request")
	for i, effort := range want {
		t.Logf("request %d reasoning: expected=%q observed=%v", i+1, effort, bodies[i]["reasoning"])
		assertOpenRouterLevelBody(t, bodies[i], effort)
	}
}
