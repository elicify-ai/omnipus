package anthropicprovider

// CHECK F3 (P7 follow-up): the earlier-turn strip's two remaining rules,
// pinned directly on withoutEarlierTurnThinking with mutation proofs
// (logs p7-f3-*): an assistant message left with nothing to send is dropped,
// and the input is never mutated. The oracle is the function's own contract
// (thinking_binding.go) and the API rule behind it: an assistant message with
// no content blocks is a 400, and the request's input messages belong to the
// caller. Written after the behaviour shipped (coverage, not a behaviour
// change); the tests were red-checked against deliberate mutants instead.

import (
	"reflect"
	"testing"
)

// snapshotMessages copies the messages deeply enough to detect the mutation
// withoutEarlierTurnThinking could make: it rewrites ThinkingBlocks in place.
func snapshotMessages(msgs []Message) []Message {
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		c := m // struct copy: Role, Content, ToolCallID, Volatile, ...
		c.ThinkingBlocks = append([]string(nil), m.ThinkingBlocks...)
		c.ToolCalls = append([]ToolCall(nil), m.ToolCalls...)
		out[i] = c
	}
	return out
}

func TestWithoutEarlierTurnThinking_DropsAndKeepsWithoutMutating(t *testing.T) {
	stale := `{"type":"thinking","thinking":"","signature":"fake-sig-earlier"}`
	fresh := `{"type":"thinking","thinking":"","signature":"fake-sig-loop"}`
	msgs := []Message{
		{Role: "system", Content: "System prompt rebuilt this turn."},
		{Role: "user", Content: "First request."},
		// An earlier-turn assistant left with nothing but thinking blocks:
		// dropped entirely (an assistant message with no content blocks is a 400).
		{Role: "assistant", ThinkingBlocks: []string{stale}},
		// An earlier-turn assistant that still has text: kept, blocks removed.
		{Role: "assistant", ThinkingBlocks: []string{stale}, Content: "Earlier answer."},
		{Role: "user", Content: "Second request."},
		// The current tool loop's blocks stay (the loop starts after "Second request.").
		{Role: "assistant", ThinkingBlocks: []string{fresh}, ToolCalls: []ToolCall{{ID: "t2", Name: "answer_request", Arguments: map[string]any{"text": "b"}}}},
		{Role: "tool", ToolCallID: "t2", Content: "ok"},
	}
	before := snapshotMessages(msgs)

	out, removed := withoutEarlierTurnThinking(msgs)

	if removed != 2 {
		t.Errorf("removed = %d, want the 2 earlier-turn thinking blocks", removed)
	}
	if len(out) != len(msgs)-1 {
		t.Fatalf("out has %d messages, want %d (the thinking-only assistant dropped)", len(out), len(msgs)-1)
	}
	for _, m := range out {
		if m.Role == "assistant" && m.Content == "" && len(m.ToolCalls) == 0 {
			t.Errorf("an assistant message with nothing to send survived: %+v", m)
		}
	}
	kept := out[2]
	if kept.Content != "Earlier answer." || kept.ThinkingBlocks != nil {
		t.Errorf("earlier assistant = content %q thinking %v; want the text kept and the blocks removed", kept.Content, kept.ThinkingBlocks)
	}
	loop := out[4]
	if len(loop.ThinkingBlocks) != 1 || loop.ThinkingBlocks[0] != fresh || len(loop.ToolCalls) != 1 {
		t.Errorf("current loop = %d thinking blocks, %d tool calls; want both kept", len(loop.ThinkingBlocks), len(loop.ToolCalls))
	}
	if !reflect.DeepEqual(msgs, before) {
		t.Errorf("the input was mutated:\nbefore: %+v\nafter:  %+v", before, msgs)
	}
}
