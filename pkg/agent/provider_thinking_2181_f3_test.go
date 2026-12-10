package agent

// Oracle: #2181 B1 proposed fix 1 / how-to-test and the dispatch's Q2:
// thinking bound to conversation A must not be sent in B or in a fresh
// helper's first request. The API's drop_block setting is asserted separately;
// it is NOT used as a substitute for the outbound-isolation assertion.
// A real provider response supplies the signed block; no fake LLMProvider or
// fake agent call result. All transcript stages and request encoders are real.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

const issue2181F3Signature = "f3-only-conversation-A-7821"

func issue2181F3ThinkingReply(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprint(w, `{"id":"msg_A","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[{"type":"thinking","thinking":"synthetic private notes","signature":"f3-only-conversation-A-7821"},{"type":"tool_use","id":"tool_A","name":"f3_read","input":{"path":"fixture.txt"}}],"stop_reason":"tool_use","usage":{"input_tokens":9,"output_tokens":3}}`)
}

func issue2181F3ThinkingBlocks(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	messages, ok := body["messages"].([]any)
	if !ok {
		t.Fatalf("Q2: real outbound body has messages type %T, want array", body["messages"])
	}
	var blocks []map[string]any
	for _, raw := range messages {
		message, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("Q2: outbound message type=%T, want object", raw)
		}
		content, ok := message["content"].([]any)
		if !ok {
			t.Fatalf("Q2: outbound content type=%T, want native block array", message["content"])
		}
		for _, item := range content {
			block, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("Q2: outbound block type=%T, want object", item)
			}
			if block["type"] == "thinking" || block["type"] == "redacted_thinking" {
				blocks = append(blocks, block)
			}
		}
	}
	return blocks
}

func issue2181F3ThinkingIsolation(t *testing.T) {
	// The server mints the opaque fixture signature only on A's first
	// request. The rest of the calls return a normal answer: assertions watch
	// the raw outbound body, not the fake API's accept/drop decision.
	peer, url := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, body map[string]any, index int) {
		if index == 0 {
			issue2181F3ThinkingReply(w)
			return
		}
		issue2181F3Answer(w, body)
	})
	a := newIssue2181F3Turn(t, url, "", "", 0)
	systemA := providers.Message{Role: "system", Content: "Conversation A instructions."}
	userA := providers.Message{Role: "user", Content: "Conversation A request."}
	first, err := a.rt.callProviderOnce([]providers.Message{systemA, userA}, nil)
	if err != nil || first == nil || len(first.ThinkingBlocks) != 1 || len(first.ToolCalls) != 1 {
		t.Fatalf("Q2 positive premise: first actual provider response=%+v err=%v; want one signed block and tool", first, err)
	}
	var minted map[string]any
	if err := json.Unmarshal([]byte(first.ThinkingBlocks[0]), &minted); err != nil {
		t.Fatal(err)
	}
	if minted["signature"] != issue2181F3Signature {
		t.Fatalf("Q2: provider parser did not preserve the synthetic A signature")
	}
	assistantA := providers.Message{Role: "assistant", ThinkingBlocks: first.ThinkingBlocks, ToolCalls: first.ToolCalls}
	toolResult := providers.Message{Role: "tool", ToolCallID: first.ToolCalls[0].ID, Content: "fixture file read"}
	continuation := []providers.Message{systemA, userA, assistantA, toolResult}

	t.Run("control_unchanged_A_continuation_keeps_signed_block_and_binding", func(t *testing.T) {
		response, callErr := a.rt.callProviderOnce(continuation, nil)
		if callErr != nil || response == nil || response.Content != "F3 answer" {
			t.Fatalf("Q2 same-prefix continuation: response=%+v err=%v", response, callErr)
		}
		reqs := peer.snapshot()
		if len(reqs) != 2 {
			t.Fatalf("Q2 control: wire requests=%d, want initial plus one continuation", len(reqs))
		}
		wire := reqs[1]
		blocks := issue2181F3ThinkingBlocks(t, wire.Body)
		if len(blocks) != 1 || !reflect.DeepEqual(blocks[0], minted) {
			t.Fatalf("Q2 control: legitimate signed block not preserved byte-field-for-field")
		}
		thinking, _ := wire.Body["thinking"].(map[string]any)
		binding, _ := thinking["block_binding"].(map[string]any)
		if !reflect.DeepEqual(binding, map[string]any{"prefix_mismatch_behavior": "drop_block"}) {
			t.Errorf("Q2 control: actual binding=%v, want exactly prefix_mismatch_behavior=drop_block", binding)
		}
		if !strings.Contains(strings.Join(wire.Header.Values("Anthropic-Beta"), ","), "thinking-binding-controls-2026-08-01") {
			t.Errorf("Q2 control: required binding beta absent from outbound HTTP header")
		}
	})

	for _, tc := range []struct {
		name     string
		messages []providers.Message
	}{
		{
			name: "conversation_B_changed_prefix",
			messages: []providers.Message{
				{Role: "system", Content: "Conversation B instructions, not A."},
				{Role: "user", Content: "Conversation B request, not A."},
				assistantA, toolResult,
			},
		},
		{
			name: "fresh_helper_first_request_seeded_with_parent_block",
			messages: []providers.Message{
				{Role: "system", Content: "You are a new helper. This is your first request."},
				{Role: "user", Content: "The parent delegated a new request."},
				assistantA, toolResult,
			},
		},
		{
			name: "control_foreign_earlier_turn_is_removed",
			messages: []providers.Message{
				{Role: "system", Content: "Conversation B instructions, not A."},
				userA, assistantA, toolResult,
				{Role: "assistant", Content: "Previous turn ended."},
				{Role: "user", Content: "Start a new turn in B."},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Fresh real agent call state and durable store; no successful
			// response has occurred on this target conversation beforehand.
			b := newIssue2181F3Turn(t, url, "", "", 0)
			before := len(peer.snapshot())
			response, callErr := b.rt.callProviderOnce(tc.messages, nil)
			if callErr != nil || response == nil || response.Content != "F3 answer" {
				t.Fatalf("Q2 target call: response=%+v err=%v", response, callErr)
			}
			reqs := peer.snapshot()
			if len(reqs) != before+1 {
				t.Fatalf("Q2 target requests=%d, want one new request after %d", len(reqs), before)
			}
			blocks := issue2181F3ThinkingBlocks(t, reqs[before].Body)
			for _, block := range blocks {
				if block["signature"] == issue2181F3Signature {
					t.Errorf("Q2/B1: foreign A signature was SENT in %s (drop_block does not satisfy outbound isolation)", tc.name)
				}
			}
			if len(blocks) != 0 {
				t.Errorf("Q2/B1: outbound foreign thinking blocks=%d, want 0 for %s", len(blocks), tc.name)
			}
			t.Logf("Q2 outbound observation: scenario=%s thinking_blocks=%d", tc.name, len(blocks))
		})
	}
}
