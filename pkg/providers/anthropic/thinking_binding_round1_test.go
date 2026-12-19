package anthropicprovider

// Review fix round 1 for the preserved-thinking replay (findings cr-1, cr-2,
// CHECK F1/F2/F4, pta-F2, sfh-1/2/3). Same fake and oracle as
// thinking_binding_test.go: the documented preserved-thinking rules and the
// documented per-model thinking configuration rules. No real Anthropic call.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// captureWarnLog routes the application log to a file at the shipped level
// (warn) and returns a reader for it.
func captureWarnLog(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gateway.log")
	prev := logger.GetLevel()
	t.Cleanup(logger.DisableConsole())
	logger.SetLevel(logger.WARN)
	if err := logger.EnableFileLogging(path); err != nil {
		t.Fatalf("enable file logging: %v", err)
	}
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(prev)
	})
	return func() string {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read log: %v", err)
		}
		return string(raw)
	}
}

// logLine returns the one log line carrying msg, failing when there is not
// exactly one.
func logLine(t *testing.T, log, msg string) string {
	t.Helper()
	var found []string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, msg) {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("log lines with %q = %d, want 1; log:\n%s", msg, len(found), log)
	}
	return found[0]
}

func blockSignature(t *testing.T, block string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(block), &m); err != nil {
		t.Fatalf("thinking block %q: %v", block, err)
	}
	sig, _ := m["signature"].(string)
	return sig
}

func hasBeta(betas []string, want string) bool {
	for _, b := range betas {
		if b == want {
			return true
		}
	}
	return false
}

// loopReplay is one tool-loop continuation: the assistant reply (its blocks
// and calls) and its tool result.
func loopReplay(resp *LLMResponse) []Message {
	return []Message{
		{Role: "assistant", ThinkingBlocks: resp.ThinkingBlocks, ToolCalls: resp.ToolCalls},
		{Role: "tool", ToolCallID: resp.ToolCalls[0].ID, Content: "done"},
	}
}

// cr-1 and CHECK F4: a mid-turn fallback to a model without preserved
// thinking (and without adaptive thinking) keeps the request it always had —
// no adaptive thinking, no block_binding, no beta, the loop's block replayed
// as it is (the API ignores a block the model cannot read).
func TestThinkingBinding_FallbackToOlderModelKeepsLegacyRequest(t *testing.T) {
	for _, dest := range []string{"claude-haiku-4-5", "claude-sonnet-4-5"} {
		for _, stream := range []bool{false, true} {
			name := dest + map[bool]string{false: " chat", true: " stream"}[stream]
			t.Run(name, func(t *testing.T) {
				p, fake := newBindingProvider(t, "anthropic", stream)
				user := Message{Role: "user", Content: "Design the module."}
				first, err := bindingCall(t, p, stream, []Message{user, clockNote(10)}, nil)
				if err != nil {
					t.Fatalf("iteration 1 on claude-sonnet-5-5: %v", err)
				}
				second := append([]Message{user}, loopReplay(first)...)
				second = append(second, clockNote(11))
				if _, err := bindingCallModel(t, p, stream, dest, second, nil); err != nil {
					t.Fatalf("fallback to %s failed: %v", dest, err)
				}
				got := fake.last()
				if got.model != dest || got.thinking != nil {
					t.Errorf("fallback request: model %s thinking %v; want %s with no thinking config (provider default)", got.model, got.thinking, dest)
				}
				if hasBeta(got.betas, bindingBeta) {
					t.Errorf("fallback request carried the binding beta: %v", got.betas)
				}
				if want := blockSignature(t, first.ThinkingBlocks[0]); len(got.signatures) != 1 || got.signatures[0] != want {
					t.Errorf("fallback wire signatures %v, want the loop's block verbatim [%s]", got.signatures, want)
				}
			})
		}
	}
}

// CHECK F4: a model outside the preserved-thinking list keeps its request
// unchanged — earlier turns' blocks still sent, no block_binding, no beta.
func TestThinkingBinding_OlderModelRequestUnchanged(t *testing.T) {
	p, fake := newBindingProvider(t, "anthropic", false)
	earlier := `{"type":"thinking","thinking":"","signature":"sig-earlier"}`
	current := `{"type":"thinking","thinking":"","signature":"sig-current"}`
	msgs := []Message{
		{Role: "user", Content: "First."},
		{Role: "assistant", ThinkingBlocks: []string{earlier}, ToolCalls: []ToolCall{{ID: "t1", Name: "answer_request", Arguments: map[string]any{"text": "a"}}}},
		{Role: "tool", ToolCallID: "t1", Content: "ok"},
		{Role: "assistant", Content: "Earlier answer."},
		{Role: "user", Content: "Second."},
		{Role: "assistant", ThinkingBlocks: []string{current}, ToolCalls: []ToolCall{{ID: "t2", Name: "answer_request", Arguments: map[string]any{"text": "b"}}}},
		{Role: "tool", ToolCallID: "t2", Content: "ok"},
		clockNote(12),
	}
	if _, err := bindingCallModel(t, p, false, "claude-opus-4-8", msgs, map[string]any{"reasoning_effort": "high"}); err != nil {
		t.Fatalf("claude-opus-4-8: %v", err)
	}
	got := fake.last()
	if got.thinking["type"] != "adaptive" || len(got.thinking) != 1 {
		t.Errorf("thinking = %v, want exactly {type: adaptive}", got.thinking)
	}
	if hasBeta(got.betas, bindingBeta) {
		t.Errorf("binding beta sent to a model without preserved thinking: %v", got.betas)
	}
	if len(got.signatures) != 2 || got.signatures[0] != "sig-earlier" || got.signatures[1] != "sig-current" {
		t.Errorf("wire signatures %v, want every stored block as before [sig-earlier sig-current]", got.signatures)
	}
}

// cr-2: an SDK client injected with its own anthropic-beta value keeps it when
// the replay adds the binding beta.
func TestThinkingBinding_InjectedClientBetaSurvives(t *testing.T) {
	fake, base := newBindingServer(t, false)
	const clientBeta = "files-api-2025-04-14"
	client := anthropic.NewClient(
		option.WithAuthToken("token"),
		option.WithBaseURL("https://api.anthropic.com"),
		option.WithMaxRetries(0),
		option.WithHTTPClient(&http.Client{Transport: rewriteHost{base: base}}),
		option.WithHeader("anthropic-beta", clientBeta),
	)
	p := NewProviderWithClient(&client)
	user := Message{Role: "user", Content: "Go."}
	first, err := bindingCall(t, p, false, []Message{user, clockNote(13)}, map[string]any{"reasoning_effort": "high"})
	if err != nil {
		t.Fatalf("iteration 1: %v", err)
	}
	if !hasBeta(fake.last().betas, clientBeta) {
		t.Fatalf("control: the client's own beta did not reach the wire: %v", fake.last().betas)
	}
	second := append(append([]Message{user}, loopReplay(first)...), clockNote(14))
	if _, err := bindingCall(t, p, false, second, map[string]any{"reasoning_effort": "high"}); err != nil {
		t.Fatalf("iteration 2: %v", err)
	}
	got := fake.last()
	if !hasBeta(got.betas, clientBeta) || !hasBeta(got.betas, bindingBeta) {
		t.Errorf("replay betas %v, want both %q and %q", got.betas, clientBeta, bindingBeta)
	}
}

// sfh-2: a named custom provider whose endpoint is the native API host gets
// the same replay rule as the anthropic row.
func TestThinkingBinding_CustomProviderAtNativeHost(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "chat", true: "stream"}[stream], func(t *testing.T) {
			p, fake := newBindingProviderAt(t, "company-anthropic", "https://api.anthropic.com", stream)
			user := Message{Role: "user", Content: "Go."}
			first, err := bindingCall(t, p, stream, []Message{user, clockNote(15)}, map[string]any{"reasoning_effort": "xhigh"})
			if err != nil {
				t.Fatalf("iteration 1: %v", err)
			}
			second := append(append([]Message{user}, loopReplay(first)...), clockNote(16))
			if _, err := bindingCall(t, p, stream, second, map[string]any{"reasoning_effort": "xhigh"}); err != nil {
				t.Fatalf("iteration 2 through a custom provider at the native host: %v", err)
			}
			got := fake.last()
			bb, _ := got.thinking["block_binding"].(map[string]any)
			if bb["prefix_mismatch_behavior"] != "drop_block" || !hasBeta(got.betas, bindingBeta) || got.dropped != 1 {
				t.Errorf("custom native provider: thinking %v betas %v dropped %d; want drop_block, the beta, 1 drop", got.thinking, got.betas, got.dropped)
			}
		})
	}
}

// pta (continuation guard) and sfh-1 (local omission): a tool loop where a
// later reply carried no thinking makes applyEffort withhold thinking; the
// loop's remaining block is then left out, and the omission is a warning.
func TestThinkingBinding_WithheldLoopBlocksWarned(t *testing.T) {
	readLog := captureWarnLog(t)
	p, fake := newBindingProvider(t, "anthropic", false)
	user := Message{Role: "user", Content: "Go."}
	first, err := bindingCall(t, p, false, []Message{user}, map[string]any{"reasoning_effort": "xhigh"})
	if err != nil {
		t.Fatalf("iteration 1: %v", err)
	}
	msgs := append([]Message{user}, loopReplay(first)...)
	msgs = append(msgs,
		Message{Role: "assistant", ToolCalls: []ToolCall{{ID: "toolu_b", Name: "answer_request", Arguments: map[string]any{"text": "b"}}}},
		Message{Role: "tool", ToolCallID: "toolu_b", Content: "done"},
		clockNote(17),
	)
	if _, err := bindingCall(t, p, false, msgs, map[string]any{"reasoning_effort": "xhigh"}); err != nil {
		t.Fatalf("iteration 3: %v", err)
	}
	got := fake.last()
	if got.thinking != nil || got.thinkingCount != 0 || hasBeta(got.betas, bindingBeta) {
		t.Errorf("withheld request: thinking %v, %d blocks, betas %v; want no thinking config, no blocks, no binding beta", got.thinking, got.thinkingCount, got.betas)
	}
	line := logLine(t, readLog(), "thinking blocks of the current tool turn left out of the request")
	for _, want := range []string{`"count":1`, `"reason":"thinking_withheld"`, `"model":"claude-sonnet-5-5"`} {
		if !strings.Contains(line, want) {
			t.Errorf("omission warning %q lacks %s", line, want)
		}
	}
}

// CHECK F1/F2 and sfh-1: an API drop is a warning at the shipped level, with
// the model, the response id, the count and each dropped block's path.
func TestThinkingBinding_DropsWarnedWithCorrelation(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "chat", true: "stream"}[stream], func(t *testing.T) {
			readLog := captureWarnLog(t)
			p, fake := newBindingProvider(t, "anthropic", stream)
			user := Message{Role: "user", Content: "Go."}
			first, err := bindingCall(t, p, stream, []Message{user, clockNote(18)}, map[string]any{"reasoning_effort": "xhigh"})
			if err != nil {
				t.Fatalf("iteration 1: %v", err)
			}
			second := append(append([]Message{user}, loopReplay(first)...), clockNote(19))
			if _, err := bindingCall(t, p, stream, second, map[string]any{"reasoning_effort": "xhigh"}); err != nil {
				t.Fatalf("iteration 2: %v", err)
			}
			got := fake.last()
			if got.dropped != 1 || len(got.droppedPaths) != 1 {
				t.Fatalf("control: fake dropped %d (%v), want 1", got.dropped, got.droppedPaths)
			}
			line := logLine(t, readLog(), "API dropped replayed thinking blocks")
			for _, want := range []string{`"count":1`, `"model":"claude-sonnet-5-5"`, `"response_id":"msg_fake"`, "prefix_binding_mismatch@" + got.droppedPaths[0]} {
				if !strings.Contains(line, want) {
					t.Errorf("drop warning %q lacks %s", line, want)
				}
			}
		})
	}
}

// sfh-3: a block the API let through unverified is not reported as dropped,
// and an entry type the API may add later is not counted at all.
func TestThinkingBinding_MismatchAllowedIsNotReportedAsDrop(t *testing.T) {
	readLog := captureWarnLog(t)
	p, fake := newBindingProvider(t, "anthropic", false)
	fake.transformations = []map[string]any{
		{"type": "thinking_mismatch_allowed", "path": "messages.1.content.0", "reason": "prefix_binding_mismatch"},
		{"type": "some_future_transformation", "path": "messages.3.content.0", "reason": "other"},
	}
	if _, err := bindingCall(t, p, false, []Message{{Role: "user", Content: "Go."}}, map[string]any{"reasoning_effort": "high"}); err != nil {
		t.Fatalf("call: %v", err)
	}
	log := readLog()
	if strings.Contains(log, "API dropped replayed thinking blocks") {
		t.Errorf("a let-through block was reported as dropped:\n%s", log)
	}
	line := logLine(t, log, "API let unverifiable replayed thinking blocks through")
	if !strings.Contains(line, `"count":1`) || !strings.Contains(line, "prefix_binding_mismatch@messages.1.content.0") {
		t.Errorf("let-through warning %q, want count 1 and the entry's path", line)
	}
}

// runAppendOnlyLoop drives n tool-loop iterations after an earlier turn whose
// stored block is stale, and returns every reply. Each request's wire must
// carry exactly the loop's earlier blocks, in order, and nothing dropped.
func runAppendOnlyLoop(t *testing.T, p *Provider, fake *bindingFake, stream bool, n int) ([]Message, []*LLMResponse) {
	t.Helper()
	stale := `{"type":"thinking","thinking":"","signature":"fake-sig-stale.root"}`
	msgs := make([]Message, 0, 6+2*n)
	msgs = append(msgs, []Message{
		{Role: "system", Content: "System."},
		{Role: "user", Content: "First."},
		{Role: "assistant", ThinkingBlocks: []string{stale}, ToolCalls: []ToolCall{{ID: "toolu_old", Name: "answer_request", Arguments: map[string]any{"text": "a"}}}},
		{Role: "tool", ToolCallID: "toolu_old", Content: "ok"},
		{Role: "assistant", Content: "Earlier answer."},
		{Role: "user", Content: "Second."},
	}...)
	replies := make([]*LLMResponse, 0, n)
	want := make([]string, 0, n)
	opts := map[string]any{"reasoning_effort": "high"}
	for i := range n {
		resp, err := bindingCall(t, p, stream, msgs, opts)
		if err != nil {
			t.Fatalf("iteration %d: %v", i+1, err)
		}
		got := fake.last()
		if got.dropped != 0 || strings.Join(got.signatures, ",") != strings.Join(want, ",") {
			t.Fatalf("iteration %d wire: signatures %v dropped %d; want the loop's blocks in order %v, none dropped", i+1, got.signatures, got.dropped, want)
		}
		replies = append(replies, resp)
		want = append(want, blockSignature(t, resp.ThinkingBlocks[0]))
		msgs = append(msgs, loopReplay(resp)...)
	}
	return msgs, replies
}

// pta-F2: across a long tool loop every current-loop block is replayed in
// order and nothing is dropped, while the earlier turn's block stays out.
func TestThinkingBinding_LongToolLoopKeepsEveryBlockInOrder(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "chat", true: "stream"}[stream], func(t *testing.T) {
			p, fake := newBindingProvider(t, "anthropic", stream)
			runAppendOnlyLoop(t, p, fake, stream, 4)
		})
	}
}

// postRaw sends body to the fake as is, with the binding beta, and returns
// what the fake saw.
func postRaw(t *testing.T, fake *bindingFake, body map[string]any) bindingRequest {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, fake.base.String()+"/v1/messages", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Anthropic-Beta", bindingBeta)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return fake.last()
}

// withoutThinkingAt returns a deep copy of body with the thinking block of
// messages[i] removed.
func withoutThinkingAt(t *testing.T, body map[string]any, i int) map[string]any {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	msg, _ := out["messages"].([]any)[i].(map[string]any)
	content, _ := msg["content"].([]any)
	kept := []any{}
	for _, b := range content {
		if m, _ := b.(map[string]any); m["type"] != "thinking" {
			kept = append(kept, b)
		}
	}
	msg["content"] = kept
	return out
}

// pta-F2, instrument controls: the fake enforces the thinking chain (a block
// left out in the middle invalidates the next one, a leading run may go) and
// the content before a block inside its own message. Raw request bodies, so
// the adapter's own rules do not mask the fake's.
func TestThinkingBinding_FakeEnforcesChainAndSameMessagePrefix(t *testing.T) {
	t.Run("chain gap and leading run", func(t *testing.T) {
		p, fake := newBindingProvider(t, "anthropic", false)
		runAppendOnlyLoop(t, p, fake, false, 4) // the 4th request replays A, B, C
		full := fake.last()
		if full.thinkingCount != 3 || full.dropped != 0 {
			t.Fatalf("control: full replay %d sent, %d dropped; want 3 and 0", full.thinkingCount, full.dropped)
		}
		var at []int // message index of each replayed block, in order
		messages, _ := full.body["messages"].([]any)
		for i, m := range messages {
			msg, _ := m.(map[string]any)
			content, _ := msg["content"].([]any)
			for _, b := range content {
				if bm, _ := b.(map[string]any); bm["type"] == "thinking" {
					at = append(at, i)
				}
			}
		}
		if got := postRaw(t, fake, full.body); got.status != http.StatusOK || got.dropped != 0 {
			t.Fatalf("control: the unchanged body resent: status %d, %d dropped; want 200 and 0", got.status, got.dropped)
		}
		if got := postRaw(t, fake, withoutThinkingAt(t, full.body, at[1])); got.thinkingCount != 2 || got.dropped != 1 {
			t.Errorf("middle block B left out: %d sent, %d dropped; want 2 sent and C dropped", got.thinkingCount, got.dropped)
		}
		if got := postRaw(t, fake, withoutThinkingAt(t, full.body, at[0])); got.thinkingCount != 2 || got.dropped != 0 {
			t.Errorf("leading block A left out: %d sent, %d dropped; want 2 sent, 0 dropped", got.thinkingCount, got.dropped)
		}
	})
	t.Run("content before the block in its message", func(t *testing.T) {
		fake, _ := newBindingServer(t, false)
		post := func(text string) bindingRequest {
			t.Helper()
			textBlock := map[string]any{"type": "text", "text": "plan"}
			body := map[string]any{"model": "claude-sonnet-5-5", "max_tokens": 64, "system": "S"}
			first := make([]any, 0, 3)
			first = append(first, map[string]any{"role": "user", "content": "go"})
			sig := fakeSignature(t, prefixHash(t, body, first, "assistant", []any{textBlock}), "")
			body["messages"] = append(first,
				map[string]any{"role": "assistant", "content": []any{
					map[string]any{"type": "text", "text": text},
					map[string]any{"type": "thinking", "thinking": "", "signature": sig},
				}},
				map[string]any{"role": "user", "content": "next"},
			)
			return postRaw(t, fake, body)
		}
		if got := post("plan"); got.status != http.StatusOK {
			t.Fatalf("control: unchanged message rejected: %d %s", got.status, got.errMessage)
		}
		if got := post("plan v2"); got.status != http.StatusBadRequest || !strings.Contains(got.errMessage, "bound to a different conversation") {
			t.Errorf("edited text before the block: status %d %q, want the binding 400", got.status, got.errMessage)
		}
	})
}
