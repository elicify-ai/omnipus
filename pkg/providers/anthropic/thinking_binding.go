package anthropicprovider

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/effortdialect"
)

// thinkingBindingBeta enables thinking.block_binding on the native API.
const thinkingBindingBeta = "thinking-binding-controls-2026-08-01"

// Preserved thinking (native Anthropic API, Claude Sonnet 5.5 / Opus 5.5 /
// Fable 5.x): a thinking block's signature is bound to the system prompt, the
// tools set and every message before it as they were when the block was
// produced. A replayed block whose prefix changed is a 400 ("The block is
// bound to a different conversation") unless the request asks the API to drop
// it. Omnipus's request assembly is not append-only — the request-only clock
// note after history is rebuilt on every request and the system prompt is
// rebuilt each turn — so replayed blocks routinely fail that check.
//
// The replay rule on the native API:
//   - earlier turns' thinking is left out (a leading run, which the API allows
//     outside tool use and which keeps later blocks valid);
//   - the current tool loop's blocks are replayed (required within a tool-use
//     turn) with block_binding "drop_block", so the API keeps every block it
//     can verify and drops the rest instead of failing the turn;
//   - block_binding exists only for adaptive thinking: when thinking is off or
//     withheld, the loop's blocks are left out too.
//
// Anthropic-compatible endpoints do not run the check and keep verbatim
// replay.

// nativeThinkingBinding reports whether this provider talks to the native
// Anthropic Messages API (the catalog row, else the endpoint host).
func (p *Provider) nativeThinkingBinding() bool {
	if p.providerID != "" {
		return p.providerID == "anthropic"
	}
	u, err := url.Parse(p.baseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "api.anthropic.com")
}

// withoutEarlierTurnThinking returns messages with the thinking blocks of
// every assistant message before the current turn's user message removed. An
// assistant message left with nothing to send is dropped. The input is never
// mutated.
func withoutEarlierTurnThinking(messages []Message) []Message {
	start := currentLoopStart(messages)
	changed := false
	for _, m := range messages[:start] {
		if m.Role == "assistant" && len(m.ThinkingBlocks) > 0 {
			changed = true
			break
		}
	}
	if !changed {
		return messages
	}
	out := make([]Message, 0, len(messages))
	for i, m := range messages {
		if i < start && m.Role == "assistant" && len(m.ThinkingBlocks) > 0 {
			if m.Content == "" && len(m.ToolCalls) == 0 {
				continue
			}
			m.ThinkingBlocks = nil
		}
		out = append(out, m)
	}
	return out
}

// currentLoopStart is the index just after the last real user message (not a
// tool result, not the request-only volatile note); 0 when there is none.
func currentLoopStart(messages []Message) int {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role == "user" && m.ToolCallID == "" && !m.Volatile {
			return i + 1
		}
	}
	return 0
}

// bindReplayedThinking applies the replay rule to a built native request whose
// earlier-turn thinking is already removed. It returns the beta the request
// needs, "" for none.
func bindReplayedThinking(params *anthropic.MessageNewParams, options map[string]any) string {
	if !carriesThinkingBlocks(params.Messages) {
		return ""
	}
	switch {
	case params.Thinking.OfAdaptive != nil:
	case params.Thinking.OfEnabled == nil && params.Thinking.OfDisabled == nil && effortdialect.Requested(options) == "":
		// Provider-default effort sends no thinking config, yet this loop's
		// blocks show the model thinks by default; the same adaptive
		// thinking, stated, is what block_binding needs. Thinking and a set
		// temperature never travel together (as applyEffort).
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{}}
		params.Temperature = anthropic.MessageNewParams{}.Temperature
	default:
		params.Messages = withoutThinkingBlocks(params.Messages)
		return ""
	}
	params.Thinking.OfAdaptive.SetExtraFields(map[string]any{
		"block_binding": map[string]any{"prefix_mismatch_behavior": "drop_block"},
	})
	return thinkingBindingBeta
}

func carriesThinkingBlocks(messages []anthropic.MessageParam) bool {
	for _, m := range messages {
		for _, b := range m.Content {
			if b.OfThinking != nil || b.OfRedactedThinking != nil {
				return true
			}
		}
	}
	return false
}

// withoutThinkingBlocks removes every thinking block; an assistant message
// left empty is dropped.
func withoutThinkingBlocks(messages []anthropic.MessageParam) []anthropic.MessageParam {
	out := make([]anthropic.MessageParam, 0, len(messages))
	for _, m := range messages {
		kept := make([]anthropic.ContentBlockParamUnion, 0, len(m.Content))
		for _, b := range m.Content {
			if b.OfThinking == nil && b.OfRedactedThinking == nil {
				kept = append(kept, b)
			}
		}
		if len(kept) == 0 && m.Role == anthropic.MessageParamRoleAssistant {
			continue
		}
		m.Content = kept
		out = append(out, m)
	}
	return out
}

// betaHeader joins the request's betas into one anthropic-beta value.
func betaHeader(betas ...string) string {
	kept := betas[:0:0]
	for _, b := range betas {
		if b != "" {
			kept = append(kept, b)
		}
	}
	return strings.Join(kept, ",")
}

// logDroppedThinking makes the API's drops visible: input_transformations
// lists each thinking block the binding check dropped from the request.
func logDroppedThinking(resp *anthropic.Message) {
	field, ok := resp.JSON.ExtraFields["input_transformations"]
	if !ok {
		return
	}
	var entries []struct {
		Type   string `json:"type"`
		Path   string `json:"path"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(field.Raw()), &entries); err != nil {
		logger.WarnCF("anthropic", "unreadable input_transformations", map[string]any{"error": err.Error()})
		return
	}
	if len(entries) == 0 {
		return
	}
	reasons := make([]string, 0, len(entries))
	for _, e := range entries {
		reasons = append(reasons, e.Type+":"+e.Reason+"@"+e.Path)
	}
	logger.InfoCF("anthropic", "API dropped replayed thinking blocks", map[string]any{
		"count":   len(entries),
		"entries": reasons,
	})
}
