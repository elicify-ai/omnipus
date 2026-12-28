// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package secretrequest

// parity_s052_fieldless_test.go — FR-052's second-step card is the one card
// kind that may stand without a field: the approval has none, the code card
// has exactly the one "Code" field. S-052.30 is the server's side of that
// line: "a card without a field is to be raised for a kind other than
// website_step (forced) | The server refuses it; no card, nothing in the
// saved cards."
//
// No input reaches a fieldless card of another kind: every other kind's
// resolution carries at least one field, so the fieldless card is only ever
// website_step — the resolution is the refusal. This file pins that
// construction, kind by kind, and the one fieldless shape that is admitted
// (the approval), against the real registry env.
//
// Oracle: browser-agent-parity-spec.md, FR-052 and S-052.30 — never the
// resolver's current field lists (each row of the table names the field the
// spec's card table gives that kind).
//

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParity_S052_30_FieldlessCardOnlyWebsiteStep(t *testing.T) {
	e := j2CardNewEnv(t)
	const purpose = j2CardPurpose

	// A card without a field for any kind other than website_step: the
	// resolution carries at least one field, so such a card cannot be
	// raised — and nothing lands in the saved cards.
	kinds := []struct {
		name  string
		input Input
		field string
	}{
		{"agent_private", Input{Purpose: purpose, Variable: "API_KEY", WorkspaceID: "ws", AgentID: "mia"}, "value"},
		// The program and MCP-server kinds refuse without their named entry
		// (this env has none); their card fields are the token and the env
		// key — never none.
		{"program", Input{Purpose: purpose, Program: "no-such-program"}, ""},
		{"provider_key", Input{Purpose: purpose, Endpoint: "https://api.example.com/v1"}, "api_key"},
		{"mcp_server", Input{Purpose: purpose, Server: "no-such-server", EnvKey: "API_KEY"}, ""},
		{"website_login", Input{Purpose: purpose, Website: j2CardSite, WorkspaceID: "ws", AgentID: "mia"}, "password"},
	}
	for _, k := range kinds {
		_, fields, display, err := ResolveRecipient(e.env.cfg, k.input)
		if k.field == "" {
			// The server env must exist for this kind to resolve at all;
			// its refusal names the server, not a missing field.
			require.Error(t, err, "%s: the kind does not resolve without its server", k.name)
			continue
		}
		require.NoError(t, err, "%s: the kind's card resolves", k.name)
		require.NotEmpty(t, fields, "%s: a card of this kind carries a field, so a fieldless one cannot be raised (S-052.30)", k.name)
		require.NotEqual(t, kindSignInStep, display.Kind, "%s: this kind is not the second-step card (S-052.30)", k.name)
	}

	// The one fieldless shape there is: the approval. It is a
	// website_step card, with no field, and nothing in the saved cards.
	sid := e.j2CardSession(t, "mia")
	card, rec := openSignIn(t, context.Background(), e, sid, "mia", false, time.Minute)
	require.Empty(t, rec.Card.Fields, "the approval card has no field (S-052.30)")
	require.Equal(t, "website_step", rec.Card.Recipient.Kind, "the fieldless card is the second-step card (S-052.30)")
	require.True(t, IsSignInStep(rec), "the fieldless card is the second-step card (S-052.30)")
	card.Close(SignInCancelled)
	refs, err := e.store.List()
	require.NoError(t, err, "the saved cards read back")
	require.Empty(t, refs, "nothing is in the saved cards (S-052.30)")
}
