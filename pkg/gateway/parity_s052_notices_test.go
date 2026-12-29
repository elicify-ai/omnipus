// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// parity_s052_notices_test.go — FR-052's notice: while a website card waits
// (login or second step), the person gets the same notice as for a question
// of an agent (question_asked, opens the chat); it counts as handled when the
// card closes. The rows here drive the gateway's own producer on the real
// notification store; the cards themselves are the card server's rows.
//
// Oracle: browser-agent-parity-spec.md, FR-052's "Notice" and S-052.23 —
//
//	S-052.23: "the chat isn't open; a login card; a card for a code (two)
//	          | the card appears, then it is answered | One notice each,
//	          question_asked, which opens the chat; handled after the
//	          answer."
//

import (
	"testing"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
)

func TestParity_S052_23_Notices_QuestionAskedOnCardHandledAfterAnswer(t *testing.T) {
	h, store, sid := newProducersHandler(t)

	// The login card appears while the chat is closed: one notice.
	login := secretrequest.Record{
		Owner: "dana",
		Recipients: []credentials.CardRecipient{{
			Kind: credentials.KindWebsiteLogin, AgentID: "mia", WorkspaceID: "ws",
			Site: "https://shop.example", Label: "Main account", Field: "password",
		}},
		Card: gen.SessionStateSecretRequest{
			RequestId: "s052-23-login", SessionId: sid, ActingAgentId: "mia",
			ActingAgentName: "Mia", State: "pending",
			Recipient: gen.SecretRecipientDisplay{Kind: "website_login"},
		},
	}
	h.broadcastSecretRequest(login)
	entries := producersEntryFor(t, store, "dana")
	require.Len(t, entries, 1, "one notice for the card (S-052.23); got %d", len(entries))
	require.Equal(t, "question_asked", entries[0].Type, "the notice is question_asked (S-052.23)")
	require.Equal(t, "secret:s052-23-login", entries[0].CoalesceKey, "the notice names its card (S-052.23)")
	require.EqualValues(t, 0, entries[0].ResolvedAtMs, "the notice waits while the card waits (S-052.23)")

	// The card is answered: the notice counts as handled.
	answeredReader := login
	answeredReader.Card.State = "submitted"
	h.broadcastSecretRequest(answeredReader)
	entries = producersEntryFor(t, store, "dana")
	require.Len(t, entries, 1, "still one notice (S-052.23)")
	require.NotEqualValues(t, 0, entries[0].ResolvedAtMs, "handled after the answer (S-052.23)")

	// The card for a code: the same, one notice each.
	code := secretrequest.Record{
		Owner: "dana",
		Card: gen.SessionStateSecretRequest{
			RequestId: "s052-23-code", SessionId: sid, ActingAgentId: "mia",
			ActingAgentName: "Mia", State: "pending",
			Recipient: gen.SecretRecipientDisplay{Kind: "website_step"},
		},
	}
	h.broadcastSecretRequest(code)
	entries = producersEntryFor(t, store, "dana")
	require.Len(t, entries, 2, "one notice each (S-052.23); got %d", len(entries))
	codeNotice := notifications.Notification{}
	for _, n := range entries {
		if n.CoalesceKey == "secret:s052-23-code" {
			codeNotice = n
		}
	}
	require.Equal(t, notifications.TypeQuestionAsked, codeNotice.Type, "the code card's notice kind (S-052.23)")
	require.EqualValues(t, 0, codeNotice.ResolvedAtMs, "the code card's notice waits (S-052.23)")

	codeAnswered := code
	codeAnswered.Card.State = "submitted"
	h.broadcastSecretRequest(codeAnswered)
	entries = producersEntryFor(t, store, "dana")
	require.Len(t, entries, 2, "still one notice each (S-052.23)")
	for _, n := range entries {
		require.NotEqualValues(t, 0, n.ResolvedAtMs, "each notice is handled after its answer (S-052.23)")
	}
}
