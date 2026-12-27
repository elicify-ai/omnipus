// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// parity_s052_boxes_test.go — S-052.2, the two ways a code is split across
// six boxes. Oracle: browser-agent-parity-spec.md, row S-052.2 —
//
//	"/code?boxes; /code?plain with slowly: true (two) | ask for the first
//	box; the person enters the code | One digit in each box, in order; the
//	server received 481516."
//
// The code 481516 is the spec's code for every second-step row. The page
// records each box on the form's submit, which is how the server receives it.
//

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

func TestParity_S052_2_BoxesAndSlowPlain_OneDigitEach_ServerGotTheCode(t *testing.T) {
	const code = "481516"
	const digits = "4,8,1,5,1,6"

	t.Run("boxes", func(t *testing.T) {
		e := step52Start(t)
		sid := e.w.chatSession(t)
		owner := step52Owner(t, e, sid)
		e.w.provider.setScript(sid, []providers.LLMResponse{
			{ToolCalls: []providers.ToolCall{autoToolCall("s052-2-open", "browser_navigate",
				fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code?boxes")))}},
			{ToolCalls: []providers.ToolCall{autoToolCall("s052-2-ask", "browser_type",
				`{"selector":"#b1","ask_person":"enter the code the website sent"}`)}},
			{ToolCalls: []providers.ToolCall{autoToolCall("s052-2-send", "browser_click",
				`{"selector":"#verify"}`)}},
			{Content: "The code is in.", FinishReason: "stop"},
		})
		parityFireDispatchChatTurn(t, e.w.al, sid, "enter the code")
		card := step52WaitCard(t, e, sid)
		_, err := step52AnswerCode(e, card, owner, code)
		require.NoError(t, err, "the code is taken")
		parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

		posts := e.pages.Of("code")
		require.Len(t, posts, 1, "the server received one try (S-052.2); got %d", len(posts))
		got, _ := posts[0].Det["code"].(string)
		require.Equal(t, code, got, "the server received 481516 (S-052.2)")
		gotDigits, _ := posts[0].Det["digits"].(string)
		require.Equal(t, digits, gotDigits, "one digit in each box, in order (S-052.2)")
		require.Equal(t, "boxes", posts[0].Det["variant"], "the try is the six marked boxes (S-052.2)")
	})

	t.Run("plain", func(t *testing.T) {
		e := step52Start(t)
		sid := e.w.chatSession(t)
		owner := step52Owner(t, e, sid)
		e.w.provider.setScript(sid, []providers.LLMResponse{
			{ToolCalls: []providers.ToolCall{autoToolCall("s052-2p-open", "browser_navigate",
				fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code?plain")))}},
			{ToolCalls: []providers.ToolCall{autoToolCall("s052-2p-ask", "browser_type",
				`{"selector":"#p1","ask_person":"enter the code the website sent","slowly":true}`)}},
			{ToolCalls: []providers.ToolCall{autoToolCall("s052-2p-send", "browser_click",
				`{"selector":"#verify"}`)}},
			{Content: "The code is in.", FinishReason: "stop"},
		})
		parityFireDispatchChatTurn(t, e.w.al, sid, "enter the code")
		card := step52WaitCard(t, e, sid)
		_, err := step52AnswerCode(e, card, owner, code)
		require.NoError(t, err, "the code is taken")
		parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

		posts := e.pages.Of("code")
		require.Len(t, posts, 1, "the server received one try (S-052.2); got %d", len(posts))
		got, _ := posts[0].Det["code"].(string)
		require.Equal(t, code, got, "the server received 481516 (S-052.2)")
		gotDigits, _ := posts[0].Det["digits"].(string)
		require.Equal(t, digits, gotDigits, "one digit in each box, in order (S-052.2); got %q", gotDigits)
		require.Equal(t, "plain", posts[0].Det["variant"], "the try is the unmarked boxes, typed slowly (S-052.2)")
	})
}
