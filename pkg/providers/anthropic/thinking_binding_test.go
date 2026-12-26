package anthropicprovider

// Preserved-thinking replay on the native Anthropic API (live failure
// 2026-12-03, korn-ferry-training-designer on claude-sonnet-5-5).
//
// Oracle (independent of this adapter): the Anthropic "preserved thinking"
// rules for Claude Fable 5.1 / 5.2, Mythos 5.1 / 5.2, Opus 5.5, Sonnet 5.5
// and Haiku 5.5. A thinking block's signature is bound to the conversation
// prefix that produced it: the top-level system prompt, the tools set, every
// message before the block and the content before it in its own message
// (earlier thinking blocks and cache_control markers excluded). Each block
// also records its predecessor in the thinking chain, so blocks may be left
// out only as a leading run, a trailing run, or all of them — never one in the
// middle. Older models do not run the check. When a replayed
// block's prefix changed, the API answers 400 "Invalid `signature` in
// `thinking` block. The block is bound to a different conversation." unless
// the request sets thinking.block_binding.prefix_mismatch_behavior =
// "drop_block" (adaptive thinking only, beta header
// thinking-binding-controls-2026-08-01 required, a 400 without it), in which
// case the API drops the first mismatched block and every thinking block after
// it. Within a tool-use turn thinking blocks must be passed back; outside tool
// use the earlier turns' thinking may be left out as a leading run.
//
// The fake server below implements those documented rules, plus the
// documented per-model thinking configuration rules (fakeModelRejects), so no real
// Anthropic call is made. The request shapes are the agent loop's: a
// request-only "## Current Time" note after history that is rebuilt on every
// request (pkg/agent/prompt_cache_tail.go::appendVolatileNote), and a system
// prompt that differs between turns.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

const bindingBeta = "thinking-binding-controls-2026-08-01"

// fakePreservedThinkingModels are the models that run the conversation check,
// as the Anthropic preserved-thinking documentation lists them (Claude Fable
// 5.1 / 5.2, Claude Mythos 5.1 / 5.2, Claude Opus 5.5 / 5.6, Claude Sonnet 5.5
// / 5.6, Claude Haiku 5.5). Older models do not check a block's prefix.
var fakePreservedThinkingModels = map[string]bool{
	"claude-fable-5-1": true, "claude-fable-5-2": true,
	"claude-mythos-5-1": true, "claude-mythos-5-2": true,
	"claude-opus-5-5": true, "claude-sonnet-5-5": true, "claude-haiku-5-5": true,
	"claude-opus-5-6": true, "claude-sonnet-5-6": true,
}

// fakeModelRejects applies the documented per-model thinking configuration
// rules (thinking table of the Anthropic API reference): "disabled" is a 400
// on Sonnet 5.5 / 5.6, Opus 5.5 / 5.6 and Fable / Mythos, and on Haiku 5.5 above effort
// high; adaptive thinking is a 400 on the pre-4.6 models (Haiku 4.5, Sonnet
// 4.5), which take only a thinking budget. It returns the 400 text, "" when
// the configuration is accepted.
func fakeModelRejects(model string, thinking map[string]any, effort string) string {
	typ, _ := thinking["type"].(string)
	switch {
	case typ == "disabled" && (model == "claude-sonnet-5-5" || model == "claude-opus-5-5" || model == "claude-sonnet-5-6" || model == "claude-opus-5-6" || strings.HasPrefix(model, "claude-fable-") || strings.HasPrefix(model, "claude-mythos-")):
		return `thinking.type: "disabled" is not supported for this model`
	case typ == "disabled" && model == "claude-haiku-5-5" && (effort == "xhigh" || effort == "max"):
		return `thinking.type: "disabled" is only supported at effort high or below`
	case typ == "adaptive" && (model == "claude-haiku-4-5" || model == "claude-sonnet-4-5"):
		return "adaptive thinking is not supported on this model"
	}
	return ""
}

// bindingRequest is what the fake saw on one call.
type bindingRequest struct {
	model         string
	betas         []string
	thinking      map[string]any
	thinkingCount int      // thinking/redacted_thinking blocks on the wire
	signatures    []string // thinking-block signatures on the wire, in order
	dropped       int      // blocks the fake dropped under drop_block
	droppedPaths  []string // messages.i.content.j of each dropped block
	status        int
	errMessage    string
	body          map[string]any // the decoded request body
}

type bindingFake struct {
	t      *testing.T
	stream bool
	// transformations, when set, replaces the input_transformations the fake
	// reports (to exercise entry types the binding check does not produce).
	transformations []map[string]any
	base            *url.URL // where the fake listens
	mu              sync.Mutex
	calls           []bindingRequest
}

func (f *bindingFake) last() bindingRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		f.t.Fatal("fake Anthropic server saw no request")
	}
	return f.calls[len(f.calls)-1]
}

// stripForPrefix removes what the binding check ignores: cache_control
// markers anywhere, and thinking blocks inside message content.
func stripForPrefix(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if k == "cache_control" {
				continue
			}
			out[k] = stripForPrefix(val)
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		for _, val := range x {
			if m, ok := val.(map[string]any); ok && (m["type"] == "thinking" || m["type"] == "redacted_thinking") {
				continue
			}
			out = append(out, stripForPrefix(val))
		}
		return out
	default:
		return v
	}
}

// fakeHash is a short content hash for the fake's signatures.
func fakeHash(t *testing.T, v any) string {
	t.Helper()
	canon, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("fake: canonical form: %v", err)
	}
	sum := sha256.Sum256(canon)
	return hex.EncodeToString(sum[:12])
}

// prefixHash hashes what a block's signature records about its prefix: the
// system prompt, the name-sorted tools set, the messages before the block's
// message, and the content before the block inside its own message.
func prefixHash(t *testing.T, body map[string]any, before []any, role any, contentBefore []any) string {
	t.Helper()
	tools, _ := body["tools"].([]any)
	sorted := append([]any(nil), tools...)
	sort.Slice(sorted, func(i, j int) bool {
		a, _ := sorted[i].(map[string]any)
		b, _ := sorted[j].(map[string]any)
		an, _ := a["name"].(string)
		bn, _ := b["name"].(string)
		return an < bn
	})
	return fakeHash(t, map[string]any{
		"system":   stripForPrefix(body["system"]),
		"tools":    stripForPrefix(sorted),
		"messages": stripForPrefix(before),
		"partial":  map[string]any{"role": role, "content": stripForPrefix(append([]any{}, contentBefore...))},
	})
}

// fakeSignature is the fake's stand-in for the encrypted signature: the
// prefix hash plus the thinking chain (a hash of the predecessor block's
// signature, "root" for the first block the model saw).
func fakeSignature(t *testing.T, prefix, predecessor string) string {
	pred := "root"
	if predecessor != "" {
		pred = fakeHash(t, predecessor)
	}
	return "fake-sig-" + prefix + "." + pred
}

// blockValid applies the documented check to one replayed thinking block: its
// recorded prefix must match, and its recorded predecessor must be the
// previous block the request keeps — unless no block precedes it, because a
// leading run of blocks may be left out.
func blockValid(t *testing.T, sig, prefix, wirePredecessor string) bool {
	recordedPrefix, recordedPred, ok := strings.Cut(strings.TrimPrefix(sig, "fake-sig-"), ".")
	if !ok || !strings.HasPrefix(sig, "fake-sig-") || recordedPrefix != prefix {
		return false
	}
	return wirePredecessor == "" || recordedPred == fakeHash(t, wirePredecessor)
}

func (f *bindingFake) handler(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Errorf("fake: read body: %v", err)
		return
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		f.t.Errorf("fake: body is not JSON: %v", err)
		return
	}
	var betas []string
	for _, h := range r.Header.Values("Anthropic-Beta") {
		for _, b := range strings.Split(h, ",") {
			if b = strings.TrimSpace(b); b != "" {
				betas = append(betas, b)
			}
		}
	}
	model, _ := body["model"].(string)
	rec := bindingRequest{model: model, betas: betas, status: http.StatusOK, body: body}
	rec.thinking, _ = body["thinking"].(map[string]any)
	defer func() {
		f.mu.Lock()
		f.calls = append(f.calls, rec)
		f.mu.Unlock()
	}()

	fail := func(msg string) {
		rec.status, rec.errMessage = http.StatusBadRequest, msg
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		out, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": msg}})
		_, _ = w.Write(out)
	}

	effort := ""
	if oc, ok := body["output_config"].(map[string]any); ok {
		effort, _ = oc["effort"].(string)
	}
	if msg := fakeModelRejects(model, rec.thinking, effort); msg != "" {
		fail(msg)
		return
	}
	behaviour := ""
	if rec.thinking != nil {
		if bb, present := rec.thinking["block_binding"]; present {
			hasBeta := false
			for _, b := range betas {
				hasBeta = hasBeta || b == bindingBeta
			}
			if !hasBeta {
				fail("thinking.adaptive.block_binding: Extra inputs are not permitted")
				return
			}
			if rec.thinking["type"] != "adaptive" {
				fail("thinking.block_binding is only supported with adaptive thinking")
				return
			}
			m, _ := bb.(map[string]any)
			behaviour, _ = m["prefix_mismatch_behavior"].(string)
		}
	}

	checks := fakePreservedThinkingModels[model]
	messages, _ := body["messages"].([]any)
	dropping := false
	lastKept := ""
	for i, rawMsg := range messages {
		msg, _ := rawMsg.(map[string]any)
		content, _ := msg["content"].([]any)
		for j, rawBlock := range content {
			block, _ := rawBlock.(map[string]any)
			if block["type"] != "thinking" && block["type"] != "redacted_thinking" {
				continue
			}
			rec.thinkingCount++
			sig, _ := block["signature"].(string)
			if block["type"] == "thinking" {
				rec.signatures = append(rec.signatures, sig)
			}
			path := fmt.Sprintf("messages.%d.content.%d", i, j)
			if dropping {
				rec.dropped++
				rec.droppedPaths = append(rec.droppedPaths, path)
				continue
			}
			if block["type"] != "thinking" || !checks {
				continue
			}
			if !blockValid(f.t, sig, prefixHash(f.t, body, messages[:i], msg["role"], content[:j]), lastKept) {
				if behaviour == "drop_block" {
					dropping = true
					rec.dropped++
					rec.droppedPaths = append(rec.droppedPaths, path)
					continue
				}
				fail(fmt.Sprintf("%s: Invalid `signature` in `thinking` block. The block is bound to a different conversation. Remove the block, or set `thinking.block_binding.prefix_mismatch_behavior` to \"drop_block\".", path))
				return
			}
			lastKept = sig
		}
	}

	// Answer: a signed thinking block (empty text, display omitted) plus a
	// tool call, bound to this request's full prefix and chained to the last
	// block the model kept.
	sig := fakeSignature(f.t, prefixHash(f.t, body, messages, "assistant", nil), lastKept)
	transformations := []map[string]any{}
	for _, p := range rec.droppedPaths {
		transformations = append(transformations, map[string]any{"type": "thinking_dropped", "path": p, "reason": "prefix_binding_mismatch"})
	}
	if f.transformations != nil {
		transformations = f.transformations
	}
	report := behaviour != "" || f.transformations != nil
	if !f.stream {
		resp := map[string]any{
			"id": "msg_fake", "type": "message", "role": "assistant", "model": body["model"],
			"stop_reason": "tool_use", "stop_sequence": nil,
			"content": []map[string]any{
				{"type": "thinking", "thinking": "", "signature": sig},
				{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", len(messages)), "name": "answer_request", "input": map[string]any{"text": "x"}},
			},
			"usage": map[string]any{"input_tokens": 10, "output_tokens": 5},
		}
		if report {
			resp["input_transformations"] = transformations
		}
		w.Header().Set("Content-Type", "application/json")
		out, _ := json.Marshal(resp)
		_, _ = w.Write(out)
		return
	}
	startMessage := map[string]any{
		"id": "msg_fake", "type": "message", "role": "assistant", "content": []any{}, "model": body["model"],
		"stop_reason": nil, "usage": map[string]any{"input_tokens": 10, "output_tokens": 0},
	}
	if report {
		startMessage["input_transformations"] = transformations
	}
	start := map[string]any{"type": "message_start", "message": startMessage}
	startJSON, _ := json.Marshal(start)
	sigJSON, _ := json.Marshal(sig)
	w.Header().Set("Content-Type", "text/event-stream")
	events := []string{
		"event: message_start\ndata: " + string(startJSON) + "\n\n",
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}` + "\n\n",
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":` + string(sigJSON) + `}}` + "\n\n",
		`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n",
		`event: content_block_start` + "\n" + fmt.Sprintf(`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_%d","name":"answer_request","input":{}}}`, len(messages)) + "\n\n",
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"text\":\"x\"}"}}` + "\n\n",
		`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":1}` + "\n\n",
		`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}` + "\n\n",
		`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n",
	}
	for _, e := range events {
		if _, err := io.WriteString(w, e); err != nil {
			return
		}
	}
}

// newBindingProvider builds a provider for the given catalog row whose HTTP
// traffic lands on the fake; the catalog base URL keeps its dialect.
func newBindingProvider(t *testing.T, providerID string, stream bool) (*Provider, *bindingFake) {
	t.Helper()
	catalogBase := "https://api.anthropic.com"
	if providerID != "anthropic" {
		catalogBase = "https://api.minimax.io/anthropic"
	}
	return newBindingProviderAt(t, providerID, catalogBase, stream)
}

// newBindingServer starts the fake and returns it with its address.
func newBindingServer(t *testing.T, stream bool) (*bindingFake, *url.URL) {
	t.Helper()
	fake := &bindingFake{t: t, stream: stream}
	srv := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(srv.Close)
	base, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	fake.base = base
	return fake, base
}

// newBindingProviderAt builds a provider with the given id and configured
// endpoint whose HTTP traffic lands on the fake.
func newBindingProviderAt(t *testing.T, providerID, configuredBase string, stream bool) (*Provider, *bindingFake) {
	t.Helper()
	fake, base := newBindingServer(t, stream)
	p := NewProviderWithBaseURL("token", configuredBase).WithProviderID(providerID)
	client := anthropic.NewClient(
		option.WithAuthToken("token"),
		option.WithBaseURL(p.BaseURL()),
		option.WithMaxRetries(0),
		option.WithHTTPClient(&http.Client{Transport: rewriteHost{base: base}}),
	)
	p.client = &client
	p.streamHTTPClient = nil
	return p, fake
}

func bindingTools() []ToolDefinition {
	return []ToolDefinition{{Type: "function", Function: ToolFunctionDefinition{
		Name: "answer_request", Description: "Answer.",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}},
	}}}
}

func bindingCall(t *testing.T, p *Provider, stream bool, msgs []Message, opts map[string]any) (*LLMResponse, error) {
	t.Helper()
	return bindingCallModel(t, p, stream, "claude-sonnet-5-5", msgs, opts)
}

func bindingCallModel(t *testing.T, p *Provider, stream bool, model string, msgs []Message, opts map[string]any) (*LLMResponse, error) {
	t.Helper()
	options := map[string]any{"max_tokens": 1024}
	for k, v := range opts {
		options[k] = v
	}
	if stream {
		return p.ChatStream(t.Context(), msgs, bindingTools(), model, options, nil, nil)
	}
	return p.Chat(t.Context(), msgs, bindingTools(), model, options)
}

func clockNote(minute int) Message {
	return Message{Role: "user", Content: fmt.Sprintf("## Current Time\n2026-12-03 23:%02d +07 Thursday", minute), Volatile: true}
}

// The live failure: iteration 1 of a tool loop succeeds, iteration 2 replays
// the block. The request-only clock note sat after history when the block was
// created and is rebuilt after the tool result on the next request, so the
// replayed block's prefix changed. The second request must succeed, still
// replaying the block (required within a tool-use turn), and must ask the API
// to drop what it cannot verify.
func TestThinkingBinding_ToolLoopReplayAfterVolatileNoteSurvives(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream bool
		effort string
	}{
		{"chat xhigh", false, "xhigh"},
		{"stream xhigh", true, "xhigh"},
		{"chat provider default effort", false, ""},
		{"stream provider default effort", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, fake := newBindingProvider(t, "anthropic", tc.stream)
			opts := map[string]any{}
			if tc.effort != "" {
				opts["reasoning_effort"] = tc.effort
			}
			system := Message{Role: "system", Content: "You are the training designer."}
			user := Message{Role: "user", Content: "Design the module."}

			first, err := bindingCall(t, p, tc.stream, []Message{system, user, clockNote(25)}, opts)
			if err != nil {
				t.Fatalf("iteration 1: %v", err)
			}
			if len(first.ThinkingBlocks) != 1 || len(first.ToolCalls) != 1 {
				t.Fatalf("iteration 1 = %d thinking blocks, %d tool calls; want 1 and 1", len(first.ThinkingBlocks), len(first.ToolCalls))
			}

			second := []Message{
				system, user,
				{Role: "assistant", ThinkingBlocks: first.ThinkingBlocks, ToolCalls: first.ToolCalls},
				{Role: "tool", ToolCallID: first.ToolCalls[0].ID, Content: "done"},
				clockNote(26),
			}
			if _, err := bindingCall(t, p, tc.stream, second, opts); err != nil {
				t.Fatalf("iteration 2 failed (live failure reproduced): %v", err)
			}
			got := fake.last()
			if got.thinkingCount != 1 {
				t.Errorf("iteration 2 wire carried %d thinking blocks, want the 1 block of this tool loop", got.thinkingCount)
			}
			if got.thinking["type"] != "adaptive" {
				t.Errorf("iteration 2 thinking = %v, want adaptive", got.thinking)
			}
			bb, _ := got.thinking["block_binding"].(map[string]any)
			if bb["prefix_mismatch_behavior"] != "drop_block" || len(bb) != 1 {
				t.Errorf("iteration 2 block_binding = %v, want exactly {prefix_mismatch_behavior: drop_block}", got.thinking["block_binding"])
			}
			if got.dropped != 1 {
				t.Errorf("fake dropped %d blocks, want 1 (the clock note edit invalidates the block)", got.dropped)
			}
		})
	}
}

// A session poisoned by a stored block from an earlier turn (system prompt and
// earlier messages changed since) must work again on every effort setting:
// earlier turns' thinking is left out as a leading run, which the API allows
// outside tool use.
func TestThinkingBinding_PoisonedEarlierTurnRecovers(t *testing.T) {
	stale := `{"type":"thinking","thinking":"","signature":"fake-sig-from-an-older-conversation-prefix"}`
	history := []Message{
		{Role: "system", Content: "System prompt rebuilt this turn."},
		{Role: "user", Content: "First request."},
		{Role: "assistant", ThinkingBlocks: []string{stale}, ToolCalls: []ToolCall{{ID: "toolu_old", Name: "answer_request", Arguments: map[string]any{"text": "a"}}}},
		{Role: "tool", ToolCallID: "toolu_old", Content: "ok"},
		{Role: "assistant", Content: "Earlier answer."},
		{Role: "user", Content: "Second request."},
		clockNote(28),
	}
	for _, tc := range []struct {
		name   string
		stream bool
		effort string
		model  string
	}{
		{"chat xhigh", false, "xhigh", "claude-sonnet-5-5"},
		{"stream xhigh", true, "xhigh", "claude-sonnet-5-5"},
		{"chat provider default effort", false, "", "claude-sonnet-5-5"},
		// Thinking off is a 400 on Sonnet 5.5 whatever the history
		// (TestThinkingBinding_ThinkingOffShapeOnSonnet55); Haiku 5.5
		// accepts it at effort high or below.
		{"chat effort off", false, "off", "claude-haiku-5-5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, fake := newBindingProvider(t, "anthropic", tc.stream)
			opts := map[string]any{}
			if tc.effort != "" {
				opts["reasoning_effort"] = tc.effort
			}
			if _, err := bindingCallModel(t, p, tc.stream, tc.model, history, opts); err != nil {
				t.Fatalf("poisoned session still fails: %v", err)
			}
			got := fake.last()
			if got.thinkingCount != 0 {
				t.Errorf("wire carried %d thinking blocks from an earlier turn, want 0", got.thinkingCount)
			}
			if _, has := got.thinking["block_binding"]; has {
				t.Errorf("no block is replayed, so no block_binding is needed; thinking = %v", got.thinking)
			}
			for _, b := range got.betas {
				if b == bindingBeta {
					t.Errorf("binding beta sent with nothing to bind: %v", got.betas)
				}
			}
		})
	}
}

// Thinking switched off cannot carry block_binding (a 400 on every model), so
// the tool loop's blocks are left out rather than replayed unverifiable.
// Claude Haiku 5.5 accepts thinking off at effort high or below, so the
// request is a valid one and the test checks filtering only.
func TestThinkingBinding_ThinkingOffLeavesLoopBlocksOut(t *testing.T) {
	const model = "claude-haiku-5-5"
	p, fake := newBindingProvider(t, "anthropic", false)
	first, err := bindingCallModel(t, p, false, model, []Message{{Role: "user", Content: "Go."}, clockNote(30)}, map[string]any{"reasoning_effort": "high"})
	if err != nil {
		t.Fatalf("iteration 1: %v", err)
	}
	second := []Message{
		{Role: "user", Content: "Go."},
		{Role: "assistant", ThinkingBlocks: first.ThinkingBlocks, ToolCalls: first.ToolCalls},
		{Role: "tool", ToolCallID: first.ToolCalls[0].ID, Content: "done"},
		clockNote(31),
	}
	if _, err := bindingCallModel(t, p, false, model, second, map[string]any{"reasoning_effort": "off"}); err != nil {
		t.Fatalf("iteration 2 with thinking off: %v", err)
	}
	got := fake.last()
	if got.thinking["type"] != "disabled" || len(got.thinking) != 1 {
		t.Fatalf("thinking = %v, want the requested {type: disabled} untouched", got.thinking)
	}
	if got.thinkingCount != 0 {
		t.Errorf("wire carried %d thinking blocks with thinking off, want 0", got.thinkingCount)
	}
}

// What production sends today for effort "off" on Claude Sonnet 5.5 (pta-F1):
// thinking {type: disabled}, which the API documents as a 400 on Sonnet 5.5
// and Opus 5.5 (thinking cannot be switched off there; between_tools is the
// Sonnet 5.5 way). This pins the shape and the documented rejection; it claims
// no acceptance. The effort mapping itself is unchanged by this fix.
func TestThinkingBinding_ThinkingOffShapeOnSonnet55(t *testing.T) {
	p, fake := newBindingProvider(t, "anthropic", false)
	first, err := bindingCall(t, p, false, []Message{{Role: "user", Content: "Go."}}, map[string]any{"reasoning_effort": "high"})
	if err != nil {
		t.Fatalf("iteration 1: %v", err)
	}
	second := []Message{
		{Role: "user", Content: "Go."},
		{Role: "assistant", ThinkingBlocks: first.ThinkingBlocks, ToolCalls: first.ToolCalls},
		{Role: "tool", ToolCallID: first.ToolCalls[0].ID, Content: "done"},
	}
	_, err = bindingCall(t, p, false, second, map[string]any{"reasoning_effort": "off"})
	got := fake.last()
	if got.thinking["type"] != "disabled" || got.thinkingCount != 0 {
		t.Errorf("wire = thinking %v with %d blocks; want {type: disabled} and none", got.thinking, got.thinkingCount)
	}
	if err == nil || got.status != http.StatusBadRequest || !strings.Contains(got.errMessage, "disabled") {
		t.Errorf("err = %v (fake status %d %q); want the documented 400 for disabled thinking on Sonnet 5.5", err, got.status, got.errMessage)
	}
}

// Anthropic-compatible endpoints do not run the binding check and do not know
// the beta: their replay stays verbatim, earlier turns included.
func TestThinkingBinding_CompatibleEndpointUnchanged(t *testing.T) {
	p, fake := newBindingProvider(t, "minimax", false)
	block := `{"type":"thinking","thinking":"plan","signature":"minimax-sig"}`
	msgs := []Message{
		{Role: "user", Content: "First."},
		{Role: "assistant", ThinkingBlocks: []string{block}, ToolCalls: []ToolCall{{ID: "t1", Name: "answer_request", Arguments: map[string]any{"text": "a"}}}},
		{Role: "tool", ToolCallID: "t1", Content: "ok"},
		{Role: "assistant", Content: "Answer."},
		{Role: "user", Content: "Second."},
	}
	// The fake treats this foreign signature as unverifiable; a compatible
	// endpoint must still receive it verbatim, so expect the fake's 400 and
	// inspect what was sent.
	_, _ = bindingCall(t, p, false, msgs, map[string]any{"reasoning_effort": "high"})
	got := fake.last()
	if got.thinkingCount != 1 || len(got.signatures) != 1 || got.signatures[0] != "minimax-sig" {
		t.Errorf("compatible endpoint wire carried %d thinking blocks with signatures %v, want the 1 stored block verbatim (minimax-sig)", got.thinkingCount, got.signatures)
	}
	if _, has := got.thinking["block_binding"]; has {
		t.Errorf("compatible endpoint got block_binding: %v", got.thinking)
	}
	for _, b := range got.betas {
		if b == bindingBeta {
			t.Errorf("compatible endpoint got the binding beta: %v", got.betas)
		}
	}
}

// The OAuth token path already sends its own beta; both must reach the wire.
func TestThinkingBinding_OAuthBetaKept(t *testing.T) {
	p, fake := newBindingProvider(t, "anthropic", true)
	p.tokenSource = func() (string, error) { return "oauth-token", nil }
	opts := map[string]any{"reasoning_effort": "high"}
	first, err := bindingCall(t, p, false, []Message{{Role: "user", Content: "Go."}, clockNote(40)}, opts)
	if err != nil {
		t.Fatalf("iteration 1: %v", err)
	}
	second := []Message{
		{Role: "user", Content: "Go."},
		{Role: "assistant", ThinkingBlocks: first.ThinkingBlocks, ToolCalls: first.ToolCalls},
		{Role: "tool", ToolCallID: first.ToolCalls[0].ID, Content: "done"},
		clockNote(41),
	}
	if _, err := bindingCall(t, p, false, second, opts); err != nil {
		t.Fatalf("iteration 2: %v", err)
	}
	got := fake.last()
	want := map[string]bool{anthropicBetaHeader: false, bindingBeta: false}
	for _, b := range got.betas {
		if _, ok := want[b]; ok {
			want[b] = true
		}
	}
	for b, seen := range want {
		if !seen {
			t.Errorf("beta %q missing from %v", b, got.betas)
		}
	}
}

// Instrument check: the fake accepts a replay whose prefix did not change, so
// a failure above is the edit, not a fake that rejects every block.
func TestThinkingBinding_FakeAcceptsAppendOnlyReplay(t *testing.T) {
	p, fake := newBindingProvider(t, "anthropic", false)
	opts := map[string]any{"reasoning_effort": "high"}
	user := Message{Role: "user", Content: "Go."}
	first, err := bindingCall(t, p, false, []Message{user}, opts)
	if err != nil {
		t.Fatalf("iteration 1: %v", err)
	}
	second := []Message{
		user,
		{Role: "assistant", ThinkingBlocks: first.ThinkingBlocks, ToolCalls: first.ToolCalls},
		{Role: "tool", ToolCallID: first.ToolCalls[0].ID, Content: "done"},
	}
	if _, err := bindingCall(t, p, false, second, opts); err != nil {
		t.Fatalf("append-only replay rejected: %v", err)
	}
	if got := fake.last(); got.thinkingCount != 1 || got.dropped != 0 {
		t.Errorf("append-only replay: %d blocks sent, %d dropped; want 1 sent, 0 dropped", got.thinkingCount, got.dropped)
	}
}
