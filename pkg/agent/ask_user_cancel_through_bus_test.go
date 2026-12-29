// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A person cancels a question with a recommended answer. The next model call
// must carry the sentence that tells the agent not to go ahead, as the last
// thing it reads apart from the request-only time note.
func TestAskUserCancel_ThroughBus_ModelIsToldNotToAct(t *testing.T) {
	provider := &scriptChatProvider{
		scripted: []*providers.LLMResponse{
			e2eToolCallResponse("call_ask", tools.AskUserQuestionToolName,
				`{"questions":[{"header":"Which Delete","question":"Which one should I delete?","recommended":"Item A",`+
					`"options":[{"label":"Item A"},{"label":"Item B"}]}]}`),
			e2eTextResponse("What would you like instead?"),
		},
		fallback: "unexpected extra model call",
	}
	al, msgBus := newChatTargetAskUserLoop(t, provider)
	store := al.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	sid := meta.ID
	reg := askuser.NewRegistry(store, &throughBusResumeDispatcher{msgBus: msgBus}, askuser.Options{})
	t.Cleanup(reg.Quiesce)
	al.SetAskUserRegistry(reg)

	runCtx, runCancel := context.WithCancel(context.Background())
	t.Cleanup(runCancel)
	go func() { _ = al.Run(runCtx) }()

	pubCtx, pubCancel := context.WithTimeout(context.Background(), busWaitBudget)
	defer pubCancel()
	require.NoError(t, msgBus.PublishInbound(pubCtx, bus.InboundMessage{
		Channel: "webchat", ChatID: "chat-1", SessionID: sid, Content: "Click Delete.",
		Sender: bus.SenderInfo{CanonicalID: "webchat_user"}, GatewayUserID: "daniel",
		Metadata: map[string]string{"agent_id": "mia"},
	}))
	pending := waitForPendingCard(t, reg, sid, busWaitBudget)

	require.NoError(t, reg.CancelByUser(pending.CardID, sid))

	waitForLLMCallCount(t, provider, 2, busWaitBudget)
	msgs, ok := provider.lastMessages(2)
	require.True(t, ok)
	for len(msgs) > 0 && msgs[len(msgs)-1].Volatile {
		msgs = msgs[:len(msgs)-1]
	}
	require.NotEmpty(t, msgs)
	last := msgs[len(msgs)-1]
	assert.Equal(t, "user", last.Role)
	assert.Equal(t, "Answers to your questions (card_id="+pending.CardID+`): {"status":"cancelled","instruction":"The person cancelled this question. Do not do what you asked about, and do not pick an option for them. Ask what they want instead."}`,
		last.Content)
}
