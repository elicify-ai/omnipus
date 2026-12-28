// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// request_secret_card_channel_j11_test.go — a card of any kind stays a web
// app card: in a turn started by a message from a chat channel the request
// is refused with the web-app sentence. An API key is one of the card
// kinds this covers (the saved website login has its own rows in the
// browser package).

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRequestSecret_ApiKeyInChannelTurn_AskedInWebApp — an API key card is
// still refused in a turn from a chat channel, with the web-app sentence.
func TestRequestSecret_ApiKeyInChannelTurn_AskedInWebApp(t *testing.T) {
	tool := NewRequestSecretTool(nil, nil)
	ctx := WithAgentID(WithToolContext(context.Background(), "discord", "chat-j11"), "agent-a")
	res := tool.Execute(ctx, map[string]any{"purpose": "invoice download", "provider": "openai"})
	require.NotNil(t, res, "the call answers")
	require.True(t, res.IsError, "a card is not raised from a channel turn; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "open the web app and ask",
		"the refusal sends the agent to the web app; got: %s", res.ForLLM)
}
