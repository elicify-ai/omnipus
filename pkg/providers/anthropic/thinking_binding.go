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

// Preserved thinking (native Anthropic API): on the models listed in
// preservedThinkingModels a thinking block's signature is bound to the system
// prompt, the tools set and every message before it as they were when the
// block was produced. A replayed block whose prefix changed is a 400 ("The
// block is bound to a different conversation") unless the request asks the
// API to drop it. Omnipus's request assembly is not append-only — the
// request-only clock note after history is rebuilt on every request and the
// system prompt is rebuilt each turn — so replayed blocks routinely fail that
// check.
//
// The replay rule on the native API, for a preserved-thinking destination
// model (the model this request goes to, never the model that wrote the
// blocks: a mid-turn fallback changes the model and keeps the history):
//   - earlier turns' thinking is left out (a leading run, which the API allows
//     outside tool use and which keeps later blocks valid);
//   - the current tool loop's blocks are replayed (required within a tool-use
//     turn) with block_binding "drop_block", so the API keeps every block it
//     can verify and drops the rest instead of failing the turn;
//   - block_binding exists only for adaptive thinking: when thinking is off or
//     withheld, the loop's blocks are left out too.
//
// Every other model, and Anthropic-compatible endpoints, keep verbatim replay
// with the request exactly as before.

// preservedThinkingModels are the models that run the conversation check on
// replayed thinking blocks (Anthropic preserved-thinking documentation: Claude
// Fable 5.1 / 5.2, Claude Mythos 5.1 / 5.2, Claude Opus 5.5 / 5.6, Claude
// Sonnet 5.5 / 5.6, Claude Haiku 5.5;
// https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks,
// fetched 2026-12-25). Each runs adaptive thinking when the request names
// no thinking configuration, which is what lets a provider-default request
// state adaptive thinking for block_binding.
var preservedThinkingModels = []string{
	"claude-fable-5-1", "claude-fable-5-2",
	"claude-mythos-5-1", "claude-mythos-5-2",
	"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5",
	"claude-opus-5-6", "claude-sonnet-5-6",
}

// preservedThinkingModel reports whether model is one of
// preservedThinkingModels, or a dated or suffixed id of one.
func preservedThinkingModel(model string) bool {
	return modelMatches(model, preservedThinkingModels)
}

// samplingRejectedModels reject temperature, top_p and top_k. This is not the
// preserved-thinking set: the Thinking docs also name Fable 5, Mythos 5,
// Mythos Preview, Opus 5, Opus 4.8, Opus 4.7 and Sonnet 5.
//
// https://platform.claude.com/docs/en/build-with-claude/thinking (fetched
// 2026-12-04), "Sampling parameters": "On Claude Fable 5.2, Claude Mythos 5.2,
// Claude Fable 5.1, Claude Mythos 5.1, Claude Fable 5, Claude Mythos 5, Claude
// Mythos Preview, Claude Opus 5.5, Claude Opus 5, Claude Opus 4.8, Claude Opus
// 4.7, Claude Sonnet 5.5, Claude Sonnet 5, and Claude Haiku 5.5, non-default
// temperature, top_p, or top_k values return a 400 error on every request".
// The Haiku 5.5 migration guide says to omit the fields:
// https://platform.claude.com/docs/en/models/haiku-5-5/migration-guide
// So do the Opus 5.6 and Sonnet 5.6 guides (fetched 2026-12-25):
// https://platform.claude.com/docs/en/models/opus-5-6/migration-guide
// https://platform.claude.com/docs/en/models/sonnet-5-6/migration-guide
var samplingRejectedModels = []string{
	"claude-fable-5", "claude-fable-5-1", "claude-fable-5-2",
	"claude-mythos-5", "claude-mythos-5-1", "claude-mythos-5-2",
	"claude-mythos-preview",
	"claude-opus-5", "claude-opus-5-5", "claude-opus-5-6",
	"claude-opus-4-8", "claude-opus-4-7",
	"claude-sonnet-5", "claude-sonnet-5-5", "claude-sonnet-5-6",
	"claude-haiku-5-5",
}

// samplingRejectedModel reports whether model is one of samplingRejectedModels,
// or a dated or suffixed id of one (same match as preservedThinkingModel).
func samplingRejectedModel(model string) bool {
	return modelMatches(model, samplingRejectedModels)
}

// modelMatches reports whether model equals an id, or is a dated ("-") or
// suffixed ("@") form of one.
func modelMatches(model string, ids []string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	for _, id := range ids {
		if model == id || strings.HasPrefix(model, id+"-") || strings.HasPrefix(model, id+"@") {
			return true
		}
	}
	return false
}

// nativeEndpoint reports whether this provider talks to the native Anthropic
// Messages API: the catalog's anthropic row, or any provider (a named custom
// one included) whose endpoint host is the native one.
func (p *Provider) nativeEndpoint() bool {
	if p.providerID == "anthropic" {
		return true
	}
	u, err := url.Parse(p.baseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "api.anthropic.com")
}

// bindsThinking reports whether a request to model through this provider gets
// the preserved-thinking replay rule.
func (p *Provider) bindsThinking(model string) bool {
	return p.nativeEndpoint() && preservedThinkingModel(model)
}

// withoutEarlierTurnThinking returns messages with the thinking blocks of
// every assistant message before the current turn's user message removed, and
// how many blocks it removed. An assistant message left with nothing to send
// is dropped. The input is never mutated.
func withoutEarlierTurnThinking(messages []Message) ([]Message, int) {
	start := currentLoopStart(messages)
	removed := 0
	for _, m := range messages[:start] {
		if m.Role == "assistant" {
			removed += len(m.ThinkingBlocks)
		}
	}
	if removed == 0 {
		return messages, 0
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
	return out, removed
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
// needs ("" for none) and, when the loop's blocks had to be left out, how
// many and why.
func bindReplayedThinking(params *anthropic.MessageNewParams, options map[string]any) (beta string, withheld int, reason string) {
	carried := countThinkingBlocks(params.Messages)
	if carried == 0 {
		return "", 0, ""
	}
	switch {
	case params.Thinking.OfAdaptive != nil:
	case params.Thinking.OfEnabled == nil && params.Thinking.OfDisabled == nil && effortdialect.Requested(options) == "":
		// Provider-default effort sends no thinking config; every
		// preserved-thinking model then runs adaptive thinking, and the
		// same adaptive thinking, stated, is what block_binding needs.
		// Thinking and a set temperature never travel together (as
		// applyEffort).
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{}}
		params.Temperature = anthropic.MessageNewParams{}.Temperature
	default:
		params.Messages = withoutThinkingBlocks(params.Messages)
		switch {
		case params.Thinking.OfDisabled != nil:
			reason = "thinking_off"
		case params.Thinking.OfEnabled != nil:
			reason = "thinking_budget"
		default:
			reason = "thinking_withheld"
		}
		return "", carried, reason
	}
	params.Thinking.OfAdaptive.SetExtraFields(map[string]any{
		"block_binding": map[string]any{"prefix_mismatch_behavior": "drop_block"},
	})
	return thinkingBindingBeta, 0, ""
}

func countThinkingBlocks(messages []anthropic.MessageParam) int {
	n := 0
	for _, m := range messages {
		for _, b := range m.Content {
			if b.OfThinking != nil || b.OfRedactedThinking != nil {
				n++
			}
		}
	}
	return n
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

// logLeftOutThinking makes the request's own omissions visible. Blocks of
// the current tool loop left out because thinking is off or withheld cost the
// model its reasoning for this step: a warning. Earlier turns' blocks are left
// out on every request by design (the API allows it outside tool use): an
// info line. Counts and the model only, never content.
func logLeftOutThinking(model string, earlier, withheld int, reason string) {
	if withheld > 0 {
		logger.WarnCF("anthropic", "thinking blocks of the current tool turn left out of the request", map[string]any{
			"model":  model,
			"count":  withheld,
			"reason": reason,
		})
	}
	if earlier > 0 {
		logger.InfoCF("anthropic", "earlier turns' thinking blocks left out of the request", map[string]any{
			"model": model,
			"count": earlier,
		})
	}
}

// logDroppedThinking makes the API's binding verdicts visible:
// input_transformations lists each replayed thinking block the check
// dropped (thinking_dropped: the model lost that reasoning) or let through
// unverified (thinking_mismatch_allowed: the block failed the check on a
// request the API does not enforce, and reached the model). Unknown entry
// types are ignored, as the API documents. Both are warnings, correlated by
// model and response id, never by content.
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
		logger.WarnCF("anthropic", "unreadable input_transformations", map[string]any{
			"error": err.Error(), "model": resp.Model, "response_id": resp.ID,
		})
		return
	}
	var dropped, allowed []string
	for _, e := range entries {
		switch e.Type {
		case "thinking_dropped":
			dropped = append(dropped, e.Reason+"@"+e.Path)
		case "thinking_mismatch_allowed":
			allowed = append(allowed, e.Reason+"@"+e.Path)
		}
	}
	if len(dropped) > 0 {
		logger.WarnCF("anthropic", "API dropped replayed thinking blocks", map[string]any{
			"count": len(dropped), "entries": dropped, "model": resp.Model, "response_id": resp.ID,
		})
	}
	if len(allowed) > 0 {
		logger.WarnCF("anthropic", "API let unverifiable replayed thinking blocks through", map[string]any{
			"count": len(allowed), "entries": allowed, "model": resp.Model, "response_id": resp.ID,
		})
	}
}
