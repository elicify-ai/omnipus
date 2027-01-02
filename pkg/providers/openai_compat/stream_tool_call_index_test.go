package openai_compat_test

// A started tool call can no longer be lost without a trace.
//
// This file covers the streamed tool-call assembly fault where the assembler
// walked 0..len(activeTools)-1 and looked each index up, silently dropping a
// call whose index was not inside that range, and silently returned the
// announcing text when finish_reason was "tool_calls" with no call at all.
// It also covers the output-token mismatch warning for a normal answer that
// ends with no tool call and bills clearly more output tokens than its text
// and reasoning explain.
//
// Every case goes through the public ChatStream entry point against a local
// SSE or JSON server. Expected values come from the behaviour specification,
// not from a run of the code under test.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	anthropicprovider "github.com/elicify-ai/omnipus/pkg/providers/anthropic"
	"github.com/elicify-ai/omnipus/pkg/providers/bedrock"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/openai_compat"
)

const outputMismatchMessage = "answer has more output tokens than its text and reasoning explain; a tool call may have been lost before it reached us"

// ---------------------------------------------------------------------------
// Fixtures and helpers
// ---------------------------------------------------------------------------

type capturedLogs struct {
	raw     string
	entries []map[string]any
}

func captureLogs(t *testing.T) func() capturedLogs {
	t.Helper()
	path := filepath.Join(t.TempDir(), "provider.log")
	prevLevel := logger.GetLevel()
	restoreConsole := logger.DisableConsole()
	logger.SetLevel(logger.WARN)
	if err := logger.EnableFileLogging(path); err != nil {
		t.Fatalf("enable file logging: %v", err)
	}
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(prevLevel)
		restoreConsole()
	})
	return func() capturedLogs {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read captured log: %v", err)
		}
		var entries []map[string]any
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var entry map[string]any
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatalf("captured log line is not JSON: %q: %v", line, err)
			}
			entries = append(entries, entry)
		}
		return capturedLogs{raw: string(raw), entries: entries}
	}
}

func warningEntries(entries []map[string]any) []map[string]any {
	var out []map[string]any
	for _, entry := range entries {
		if level, _ := entry["level"].(string); level == "warn" {
			out = append(out, entry)
		}
	}
	return out
}

var logMetadataKeys = map[string]bool{
	"level":     true,
	"time":      true,
	"caller":    true,
	"message":   true,
	"component": true,
}

func matchesAnyHint(key string, hints []string) bool {
	if len(hints) == 0 {
		return true
	}
	for _, hint := range hints {
		if strings.Contains(key, hint) {
			return true
		}
	}
	return false
}

func findStringLogField(t *testing.T, entry map[string]any, want string, hints ...string) string {
	t.Helper()
	for key, value := range entry {
		lower := strings.ToLower(key)
		if logMetadataKeys[lower] {
			continue
		}
		s, ok := value.(string)
		if !ok || s != want {
			continue
		}
		if matchesAnyHint(lower, hints) {
			return key
		}
	}
	t.Fatalf("log entry has no field matching %v with value %q; entry=%v", hints, want, entry)
	return ""
}

func findNumberLogField(t *testing.T, entry map[string]any, want int, hints []string, forbiddenHints ...string) string {
	t.Helper()
	for key, value := range entry {
		lower := strings.ToLower(key)
		if logMetadataKeys[lower] {
			continue
		}
		var got int
		switch n := value.(type) {
		case float64:
			if n != float64(int(n)) {
				continue
			}
			got = int(n)
		case int:
			got = n
		default:
			continue
		}
		if got != want {
			continue
		}
		if !matchesAnyHint(lower, hints) {
			continue
		}
		blocked := false
		for _, f := range forbiddenHints {
			if strings.Contains(lower, f) {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		return key
	}
	t.Fatalf("log entry has no numeric field matching %v with value %d; entry=%v", hints, want, entry)
	return ""
}

func usageMap(promptTokens, completionTokens int) map[string]any {
	return map[string]any{
		"prompt_tokens":     promptTokens,
		"completion_tokens": completionTokens,
		"total_tokens":      promptTokens + completionTokens,
	}
}

func usageWithReasoningTokens(promptTokens, completionTokens, reasoningTokens int) map[string]any {
	u := usageMap(promptTokens, completionTokens)
	u["completion_tokens_details"] = map[string]any{"reasoning_tokens": reasoningTokens}
	return u
}

func deltaChunk(delta map[string]any, finishReason any) map[string]any {
	choice := map[string]any{"index": 0, "delta": delta}
	if finishReason != nil {
		choice["finish_reason"] = finishReason
	}
	return map[string]any{"choices": []any{choice}}
}

func textDeltaChunk(text string) map[string]any {
	return deltaChunk(map[string]any{"content": text}, nil)
}

func reasoningDeltaChunk(reasoning string) map[string]any {
	return deltaChunk(map[string]any{"reasoning_content": reasoning}, nil)
}

func finishChunk(reason string) map[string]any {
	return deltaChunk(map[string]any{}, reason)
}

func toolCallChunk(index int, id, name, arguments string) map[string]any {
	fn := map[string]any{}
	if name != "" {
		fn["name"] = name
	}
	if arguments != "" {
		fn["arguments"] = arguments
	}
	call := map[string]any{"index": index, "function": fn}
	if id != "" {
		call["id"] = id
		call["type"] = "function"
	}
	return deltaChunk(map[string]any{"tool_calls": []any{call}}, nil)
}

func usageChunk(usage map[string]any) map[string]any {
	return map[string]any{"choices": []any{}, "usage": usage}
}

func buildSSE(t *testing.T, chunks ...map[string]any) string {
	t.Helper()
	var b strings.Builder
	for _, chunk := range chunks {
		raw, err := json.Marshal(chunk)
		if err != nil {
			t.Fatalf("marshal SSE chunk: %v", err)
		}
		b.WriteString("data: ")
		b.Write(raw)
		b.WriteString("\n\n")
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

func sseServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func callOpenAIChatStream(t *testing.T, apiBase string) (*openai_compat.LLMResponse, error) {
	t.Helper()
	p, err := openai_compat.NewProvider("key", apiBase, "")
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return p.ChatStream(
		ctx,
		[]openai_compat.Message{{Role: "user", Content: "hi"}},
		nil,
		"test-model",
		nil,
		nil,
		nil,
	)
}

func assertUsage(t *testing.T, got *common.UsageInfo, promptTokens, completionTokens, totalTokens int) {
	t.Helper()
	require.NotNil(t, got, "usage must be carried")
	require.Equal(t, promptTokens, got.PromptTokens, "PromptTokens")
	require.Equal(t, completionTokens, got.CompletionTokens, "CompletionTokens")
	require.Equal(t, totalTokens, got.TotalTokens, "TotalTokens")
}

func assertNoWarnings(t *testing.T, logs capturedLogs) {
	t.Helper()
	warns := warningEntries(logs.entries)
	require.Empty(t, warns, "expected no warning log line; log:\n%s", logs.raw)
}

func assertMarkersAbsent(t *testing.T, logs capturedLogs, markers ...string) {
	t.Helper()
	for _, marker := range markers {
		require.NotContains(t, logs.raw, marker,
			"log line must not contain content marker %q; log:\n%s", marker, logs.raw)
	}
}

// assertLostCallFailure checks the shared contract of a lost or announced
// tool call that never came out: a typed *common.StreamProviderError carrying
// the attempt's usage, on the same classifier path as an empty stream, with
// the existing user-facing message and retryable verdict.
func assertLostCallFailure(t *testing.T, resp *openai_compat.LLMResponse, err error,
	promptTokens, completionTokens, totalTokens int) *common.StreamProviderError {
	t.Helper()
	if resp != nil {
		t.Errorf("ChatStream response = %+v, want nil: announcing text and partial calls must not be returned as a finished answer", resp)
	}
	if err == nil {
		t.Fatalf("ChatStream error = nil, want a typed *common.StreamProviderError: a started or announced tool call that does not come out must fail, never pass silently")
	}
	var streamErr *common.StreamProviderError
	if !errors.As(err, &streamErr) {
		t.Fatalf("error type = %T (%v), want *common.StreamProviderError", err, err)
	}
	if !errors.Is(err, common.ErrEmptyStream) {
		t.Errorf("errors.Is(err, common.ErrEmptyStream) = false; the lost-call error must take the same classifier path as the empty stream; err=%v", err)
	}
	assertUsage(t, streamErr.Usage, promptTokens, completionTokens, totalTokens)

	fe := providers.ClassifyError(err, "p", "m")
	require.NotNil(t, fe, "the lost-call error must classify")
	require.Equal(t, providers.FailoverTimeout, fe.Reason, "the lost-call error classifies like an empty stream")
	require.Equal(t, "", providers.RetryCauseOf(err), "the lost-call error stays outside the in-place retry plan, like an empty stream")

	translated := agent.TranslateTurnError(err)
	require.Equal(t, agent.CodeProviderEmptyReply, translated.Code,
		"the lost-call error uses the existing empty-reply code; no new user-facing sentence or contract code")
	require.Equal(t, agent.UserMessageForCode(agent.CodeProviderEmptyReply), translated.Message,
		"the lost-call error shows the existing sentence for the person")
	require.True(t, translated.Retryable, "the existing empty-reply verdict is retryable")
	return streamErr
}

// assertLostCallWarning checks the single warning line required for a lost or
// announced call that never came out: finish reason, number started, number
// that came out and completion tokens, with no arguments, text or other
// content beyond the tool name.
func assertLostCallWarning(t *testing.T, logs capturedLogs, finishReason string,
	started, cameOut, completionTokens int, markers ...string) {
	t.Helper()
	warns := warningEntries(logs.entries)
	require.Len(t, warns, 1, "exactly one warning log line for a lost or announced call; log:\n%s", logs.raw)
	entry := warns[0]
	findStringLogField(t, entry, finishReason, "finish")
	findNumberLogField(t, entry, started, []string{"start", "began", "opened"}, "token")
	findNumberLogField(t, entry, cameOut, []string{"came_out", "out", "return", "assembl", "emit", "produc", "deliver", "includ", "kept", "result", "complet", "final", "response", "got"}, "token", "start", "completion")
	findNumberLogField(t, entry, completionTokens, []string{"completion", "output_token", "tokens"}, "reasoning")
	assertMarkersAbsent(t, logs, markers...)
}

func assertOneToolCall(t *testing.T, resp *openai_compat.LLMResponse, id, name string, arguments map[string]any) {
	t.Helper()
	require.NotNil(t, resp)
	require.Len(t, resp.ToolCalls, 1, "ToolCalls = %+v, want exactly 1", resp.ToolCalls)
	require.Equal(t, id, resp.ToolCalls[0].ID, "tool call ID")
	require.Equal(t, name, resp.ToolCalls[0].Name, "tool call name")
	require.Equal(t, arguments, resp.ToolCalls[0].Arguments, "tool call arguments")
}

func assertToolCallsInOrder(t *testing.T, resp *openai_compat.LLMResponse, ids, names []string, args []map[string]any) {
	t.Helper()
	require.NotNil(t, resp)
	require.Len(t, resp.ToolCalls, len(ids), "ToolCalls = %+v, want %d calls", resp.ToolCalls, len(ids))
	for i := range ids {
		require.Equal(t, ids[i], resp.ToolCalls[i].ID, "ToolCalls[%d].ID", i)
		require.Equal(t, names[i], resp.ToolCalls[i].Name, "ToolCalls[%d].Name", i)
		require.Equal(t, args[i], resp.ToolCalls[i].Arguments, "ToolCalls[%d].Arguments", i)
	}
}

// ---------------------------------------------------------------------------
// Tool-call assembly (items 1-4)
// ---------------------------------------------------------------------------

func TestLostStep_SingleCallAtIndexOneIsReturned(t *testing.T) {
	body := buildSSE(t,
		toolCallChunk(1, "call_one", "lookup", `{"q":"first"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 9)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "a single started call at index 1 must be returned, not lost")
	assertOneToolCall(t, resp, "call_one", "lookup", map[string]any{"q": "first"})
	require.Equal(t, "tool_calls", resp.FinishReason)
	assertUsage(t, resp.Usage, 5, 9, 14)
	assertNoWarnings(t, readLogs())
}

func TestLostStep_CallsAtIndexZeroAndTwoBothReturnedInIndexOrder(t *testing.T) {
	body := buildSSE(t,
		toolCallChunk(0, "call_alpha", "alpha", `{"a":"one"}`),
		toolCallChunk(2, "call_gamma", "gamma", `{"g":"three"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(6, 12)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "calls at index 0 and index 2 must both come out")
	assertToolCallsInOrder(t, resp,
		[]string{"call_alpha", "call_gamma"},
		[]string{"alpha", "gamma"},
		[]map[string]any{{"a": "one"}, {"g": "three"}},
	)
	assertUsage(t, resp.Usage, 6, 12, 18)
	assertNoWarnings(t, readLogs())
}

func TestLostStep_IndexTwoArrivingBeforeIndexZeroIsReturnedInIndexOrder(t *testing.T) {
	body := buildSSE(t,
		toolCallChunk(2, "call_late_index", "gamma", `{"g":"three"}`),
		toolCallChunk(0, "call_first_index", "alpha", `{"a":"one"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(7, 11)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "calls must come out sorted by index regardless of arrival order")
	assertToolCallsInOrder(t, resp,
		[]string{"call_first_index", "call_late_index"},
		[]string{"alpha", "gamma"},
		[]map[string]any{{"a": "one"}, {"g": "three"}},
	)
	assertUsage(t, resp.Usage, 7, 11, 18)
	assertNoWarnings(t, readLogs())
}

func TestLostStep_CallsAtIndexZeroAndOneUnchanged(t *testing.T) {
	body := buildSSE(t,
		toolCallChunk(0, "call_zero", "first_tool", `{"x":1}`),
		toolCallChunk(1, "call_one", "second_tool", `{"y":2}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(8, 10)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "indices 0 and 1 behave as today")
	assertToolCallsInOrder(t, resp,
		[]string{"call_zero", "call_one"},
		[]string{"first_tool", "second_tool"},
		[]map[string]any{{"x": float64(1)}, {"y": float64(2)}},
	)
	assertUsage(t, resp.Usage, 8, 10, 18)
	assertNoWarnings(t, readLogs())
}

func TestLostStep_StartedCallWithoutNameFailsAndLogsOnce(t *testing.T) {
	const argMarker = "ARG_SECRET_NAMELESS_5d1"
	const textMarker = "TEXT_SECRET_NAMELESS_8b2"
	body := buildSSE(t,
		textDeltaChunk("announcing the call "+textMarker),
		toolCallChunk(0, "call_nameless", "", `{"secret":"`+argMarker+`"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 8)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	assertLostCallFailure(t, resp, err, 5, 8, 13)
	assertLostCallWarning(t, readLogs(), "tool_calls", 1, 0, 8, argMarker, textMarker)
}

func TestLostStep_AnnouncedToolCallsWithTextAndNoCallFailsAndLogsOnce(t *testing.T) {
	const textMarker = "TEXT_SECRET_ANNOUNCE_3f7"
	body := buildSSE(t,
		textDeltaChunk("I will call the tool now "+textMarker),
		finishChunk("tool_calls"),
		usageChunk(usageMap(4, 6)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	assertLostCallFailure(t, resp, err, 4, 6, 10)
	assertLostCallWarning(t, readLogs(), "tool_calls", 0, 0, 6, textMarker)
}

func TestLostStep_AnnouncedToolCallsWithNoTextAndNoCallFailsAndLogsOnce(t *testing.T) {
	body := buildSSE(t,
		finishChunk("tool_calls"),
		usageChunk(usageMap(3, 5)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	assertLostCallFailure(t, resp, err, 3, 5, 8)
	assertLostCallWarning(t, readLogs(), "tool_calls", 0, 0, 5)
}

func TestLostStep_UndecodableArgumentsAtIndexZeroKeepToolArgumentsError(t *testing.T) {
	body := buildSSE(t,
		toolCallChunk(0, "call_bad_zero", "lookup", `{"q":`),
		finishChunk("length"),
		usageChunk(usageMap(5, 4)),
	)
	server := sseServer(t, body)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.Nil(t, resp)
	require.Error(t, err)
	var argsErr *common.ToolArgumentsError
	require.True(t, errors.As(err, &argsErr), "error = %T (%v), want *common.ToolArgumentsError", err, err)
	require.True(t, errors.Is(err, common.ErrToolArgumentsUndecodable), "errors.Is(err, ErrToolArgumentsUndecodable)")
	require.False(t, errors.Is(err, common.ErrEmptyStream), "undecodable arguments must keep their own error, not become an empty-stream error")
	require.Equal(t, "length", argsErr.FinishReason, "finish reason attached")
	require.True(t, argsErr.Truncated, "truncation evidence attached")
	assertUsage(t, argsErr.Usage, 5, 4, 9)
}

func TestLostStep_UndecodableArgumentsAtIndexOneKeepToolArgumentsError(t *testing.T) {
	body := buildSSE(t,
		toolCallChunk(1, "call_bad_one", "lookup", `{"q":`),
		finishChunk("length"),
		usageChunk(usageMap(5, 4)),
	)
	server := sseServer(t, body)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.Nil(t, resp, "the truncated call at index 1 must not be dropped silently")
	require.Error(t, err, "the truncated call at index 1 must surface its arguments error")
	var argsErr *common.ToolArgumentsError
	require.True(t, errors.As(err, &argsErr), "error = %T (%v), want *common.ToolArgumentsError", err, err)
	require.True(t, errors.Is(err, common.ErrToolArgumentsUndecodable), "errors.Is(err, ErrToolArgumentsUndecodable)")
	require.False(t, errors.Is(err, common.ErrEmptyStream), "undecodable arguments must keep their own error, not become an empty-stream error")
	require.Equal(t, "length", argsErr.FinishReason, "finish reason attached")
	require.True(t, argsErr.Truncated, "truncation evidence attached")
	assertUsage(t, argsErr.Usage, 5, 4, 9)
}

// TestLostStep_LostCallIsRetriedAndSecondCompleteAnswerUsed drives the retry
// path exactly as the existing empty-stream tests do: a fallback chain whose
// first candidate returns a lost-call stream (announced tool_calls, no call)
// and whose next candidate returns a complete tool call. The failed attempt is
// classified like an empty stream, the backup is called, and its complete
// answer is the one used.
func TestLostStep_LostCallIsRetriedAndSecondCompleteAnswerUsed(t *testing.T) {
	const textMarker = "TEXT_SECRET_RETRY_6c4"
	lostBody := buildSSE(t,
		textDeltaChunk("calling a tool "+textMarker),
		finishChunk("tool_calls"),
		usageChunk(usageMap(4, 6)),
	)
	completeBody := buildSSE(t,
		toolCallChunk(0, "call_second_answer", "lookup", `{"q":"second"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 7)),
	)

	var mu sync.Mutex
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		requests++
		n := requests
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = w.Write([]byte(lostBody))
			return
		}
		_, _ = w.Write([]byte(completeBody))
	}))
	t.Cleanup(server.Close)

	primary, err := openai_compat.NewProvider("key", server.URL, "")
	require.NoError(t, err)
	backup, err := openai_compat.NewProvider("key", server.URL, "")
	require.NoError(t, err)
	readLogs := captureLogs(t)

	var firstErr error
	chain := providers.NewFallbackChain(providers.NewCooldownTracker())
	candidates := []providers.FallbackCandidate{{Provider: "p1", Model: "m1"}, {Provider: "p2", Model: "m2"}}
	res, execErr := chain.Execute(context.Background(), candidates,
		func(ctx context.Context, providerName, model string) (*providers.LLMResponse, error) {
			p := primary
			if providerName == "p2" {
				p = backup
			}
			r, callErr := p.ChatStream(ctx,
				[]providers.Message{{Role: "user", Content: "hi"}}, nil, model, nil, nil, nil)
			if callErr != nil && firstErr == nil {
				firstErr = callErr
			}
			return r, callErr
		})
	require.NoError(t, execErr, "the lost call is retried and the second, complete answer succeeds")
	require.NotNil(t, res)
	require.Equal(t, "p2", res.Provider, "the configured second candidate answered")
	require.Equal(t, "m2", res.Model)

	mu.Lock()
	gotRequests := requests
	mu.Unlock()
	require.Equal(t, 2, gotRequests, "one failed attempt followed by one successful retry")

	assertOneToolCall(t, res.Response, "call_second_answer", "lookup", map[string]any{"q": "second"})
	require.NotContains(t, res.Response.Content, textMarker, "the lost attempt's announcing text is not the answer")

	require.NotNil(t, firstErr, "the first attempt must return a typed error")
	var streamErr *common.StreamProviderError
	require.True(t, errors.As(firstErr, &streamErr), "first error = %T (%v), want *common.StreamProviderError", firstErr, firstErr)
	require.True(t, errors.Is(firstErr, common.ErrEmptyStream), "first error follows the empty-stream classifier path")
	assertUsage(t, streamErr.Usage, 4, 6, 10)
	translated := agent.TranslateTurnError(firstErr)
	require.Equal(t, agent.CodeProviderEmptyReply, translated.Code)
	require.Equal(t, agent.UserMessageForCode(agent.CodeProviderEmptyReply), translated.Message)
	require.True(t, translated.Retryable)

	require.Len(t, res.Attempts, 1, "exactly one failed attempt was recorded before the backup answered")
	require.True(t, errors.Is(res.Attempts[0].Error, common.ErrEmptyStream))
	require.Equal(t, providers.FailoverTimeout, res.Attempts[0].Reason)
	require.False(t, res.Attempts[0].RetryPlan, "the lost-call error is outside the in-place retry plan, like an empty stream")

	logs := readLogs()
	assertLostCallWarning(t, logs, "tool_calls", 0, 0, 6, textMarker)
}

func TestLostStep_TextOnlyStopUnchanged(t *testing.T) {
	const text = "plain final answer"
	body := buildSSE(t,
		textDeltaChunk(text),
		finishChunk("stop"),
		usageChunk(usageMap(5, 4)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content)
	require.Equal(t, "stop", resp.FinishReason)
	require.Empty(t, resp.ToolCalls)
	assertUsage(t, resp.Usage, 5, 4, 9)
	assertNoWarnings(t, readLogs())
}

func TestLostStep_TextOnlyLengthUnchanged(t *testing.T) {
	body := buildSSE(t,
		textDeltaChunk("cut off here"),
		finishChunk("length"),
		usageChunk(usageMap(5, 4)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, "cut off here", resp.Content)
	require.Equal(t, "length", resp.FinishReason)
	require.Empty(t, resp.ToolCalls)
	assertUsage(t, resp.Usage, 5, 4, 9)
	assertNoWarnings(t, readLogs())
}

func TestLostStep_TextOnlyNoFinishReasonUnchanged(t *testing.T) {
	body := buildSSE(t,
		textDeltaChunk("no finish reason here"),
		usageChunk(usageMap(5, 4)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, "no finish reason here", resp.Content)
	require.Equal(t, "unknown", resp.FinishReason)
	require.Empty(t, resp.ToolCalls)
	assertUsage(t, resp.Usage, 5, 4, 9)

	warns := warningEntries(readLogs().entries)
	require.Len(t, warns, 1, "the existing missing-finish-reason warning stays exactly as today")
	require.Equal(t, `stream ended without finish_reason; defaulting to "unknown"`, warns[0]["message"])
}

// ---------------------------------------------------------------------------
// Output-token mismatch warning (item 5)
// ---------------------------------------------------------------------------

func runOutputHeuristicCase(t *testing.T, text, reasoning string, finishReason string,
	usage map[string]any) (capturedLogs, *openai_compat.LLMResponse, error) {
	t.Helper()
	chunks := []map[string]any{}
	if text != "" {
		chunks = append(chunks, textDeltaChunk(text))
	}
	if reasoning != "" {
		chunks = append(chunks, reasoningDeltaChunk(reasoning))
	}
	chunks = append(chunks, finishChunk(finishReason))
	if usage != nil {
		chunks = append(chunks, usageChunk(usage))
	}
	server := sseServer(t, buildSSE(t, chunks...))
	readLogs := captureLogs(t)
	resp, err := callOpenAIChatStream(t, server.URL)
	return readLogs(), resp, err
}

func assertOutputMismatchLine(t *testing.T, logs capturedLogs, finishReason string,
	completionTokens, textBytes, reasoningBytes int, model string, markers ...string) {
	t.Helper()
	warns := warningEntries(logs.entries)
	require.Len(t, warns, 1, "exactly one warning log line; log:\n%s", logs.raw)
	entry := warns[0]
	require.Equal(t, outputMismatchMessage, entry["message"], "exact warning message")
	findStringLogField(t, entry, finishReason, "finish")
	findNumberLogField(t, entry, completionTokens, []string{"completion", "output_token", "tokens"}, "reasoning")
	findNumberLogField(t, entry, textBytes, []string{"text", "content"}, "token")
	findNumberLogField(t, entry, reasoningBytes, []string{"reasoning"}, "token")
	findStringLogField(t, entry, model, "model")
	assertMarkersAbsent(t, logs, markers...)
}

func assertNoOutputMismatchLine(t *testing.T, logs capturedLogs, markers ...string) {
	t.Helper()
	for _, entry := range warningEntries(logs.entries) {
		if entry["message"] == outputMismatchMessage {
			t.Fatalf("unexpected output-token mismatch warning; log:\n%s", logs.raw)
		}
	}
	assertNoWarnings(t, logs)
	assertMarkersAbsent(t, logs, markers...)
}

// Boundary: exactly at the limit (90/3 + 24 = 54) -> no line.
func TestLostStep_OutputTokenHeuristic_ExactlyAtLimitLogsNothing(t *testing.T) {
	text := strings.Repeat("a", 90)
	logs, resp, err := runOutputHeuristicCase(t, text, "", "stop", usageMap(5, 54))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content, "the answer goes on unchanged")
	require.Equal(t, "stop", resp.FinishReason)
	require.Empty(t, resp.ToolCalls)
	assertNoOutputMismatchLine(t, logs)
}

// Boundary: one above the limit (55 > 54) -> exactly one line with the exact
// message and fields, and no text copied into the log.
func TestLostStep_OutputTokenHeuristic_OneAboveLimitLogsOnceWithFieldsAndNoContent(t *testing.T) {
	const textMarker = "TXT_SECRET_ONE_ABOVE_2e9"
	text := textMarker + strings.Repeat("x", 90-len(textMarker))
	require.Len(t, text, 90, "SETUP: text bytes exactly 90")

	logs, resp, err := runOutputHeuristicCase(t, text, "", "stop", usageMap(5, 55))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content, "the answer itself goes on unchanged")
	require.Equal(t, "stop", resp.FinishReason)
	require.Empty(t, resp.ToolCalls)
	assertOutputMismatchLine(t, logs, "stop", 55, 90, 0, "test-model", textMarker)
}

// The limit counts both text and reasoning bytes: (30 + 60) / 3 + 24 = 54, so
// 55 tokens logs the line and reports the bytes, never the reasoning text.
func TestLostStep_OutputTokenHeuristic_ReasoningBytesCountedInLimit(t *testing.T) {
	const textMarker = "TXT_SECRET_RSN_7a1"
	const reasoningMarker = "RSN_SECRET_RSN_4b8"
	text := textMarker + strings.Repeat("t", 30-len(textMarker))
	reasoning := reasoningMarker + strings.Repeat("r", 60-len(reasoningMarker))
	require.Len(t, text, 30, "SETUP: text bytes")
	require.Len(t, reasoning, 60, "SETUP: reasoning bytes")

	logs, resp, err := runOutputHeuristicCase(t, text, reasoning, "stop", usageMap(5, 55))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content, "the answer itself goes on unchanged")
	require.Equal(t, "stop", resp.FinishReason)
	require.Empty(t, resp.ToolCalls)
	assertOutputMismatchLine(t, logs, "stop", 55, 30, 60, "test-model", textMarker, reasoningMarker)
}

func TestLostStep_OutputTokenHeuristic_LongNormalTextLogsNothing(t *testing.T) {
	text := strings.Repeat("ordinary words ", 70) // 1050 bytes -> limit 374, billed 300
	logs, resp, err := runOutputHeuristicCase(t, text, "", "stop", usageMap(5, 300))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content)
	assertNoOutputMismatchLine(t, logs)
}

// Text in a script with three bytes per character: 100 characters = 300
// bytes, limit 300/3 + 24 = 124; 100 tokens is well below the byte-based
// limit, but above a wrong rune-count-based limit (100/3 + 24 = 57).
func TestLostStep_OutputTokenHeuristic_ThreeByteScriptLogsNothing(t *testing.T) {
	text := strings.Repeat("你", 100)
	require.Len(t, text, 300, "SETUP: 100 three-byte characters = 300 UTF-8 bytes")
	logs, resp, err := runOutputHeuristicCase(t, text, "", "stop", usageMap(5, 100))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content, "the answer itself goes on unchanged")
	assertNoOutputMismatchLine(t, logs)
}

func TestLostStep_OutputTokenHeuristic_NormalToolCallLogsNothing(t *testing.T) {
	body := buildSSE(t,
		toolCallChunk(0, "call_normal", "lookup", `{"q":"x"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 90)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOneToolCall(t, resp, "call_normal", "lookup", map[string]any{"q": "x"})
	assertNoOutputMismatchLine(t, readLogs())
}

func TestLostStep_OutputTokenHeuristic_NoUsageLogsNothing(t *testing.T) {
	text := strings.Repeat("a", 90)
	logs, resp, err := runOutputHeuristicCase(t, text, "", "stop", nil)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content)
	require.Nil(t, resp.Usage)
	assertNoOutputMismatchLine(t, logs)
}

// A provider that reports reasoning tokens uses those off the completion count
// instead of the byte estimate: text 30 bytes (10 tokens) + 40 reported
// reasoning tokens + 24 = 74, so 70 billed tokens logs nothing. A bytes-based
// limit would be (30 + 60)/3 + 24 = 54 and would wrongly log.
func TestLostStep_OutputTokenHeuristic_ReportedReasoningTokensReplaceReasoningBytes(t *testing.T) {
	const textMarker = "TXT_SECRET_REPORT_9c3"
	const reasoningMarker = "RSN_SECRET_REPORT_6d2"
	text := textMarker + strings.Repeat("t", 30-len(textMarker))
	reasoning := reasoningMarker + strings.Repeat("r", 60-len(reasoningMarker))

	logs, resp, err := runOutputHeuristicCase(t, text, reasoning, "stop",
		usageWithReasoningTokens(5, 70, 40))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content, "the answer itself goes on unchanged")
	assertNoOutputMismatchLine(t, logs, textMarker, reasoningMarker)
}

// With reported reasoning tokens, the check still logs when the remaining
// billed tokens are clearly unexplained: text 30 bytes (10 tokens) + 10
// reported reasoning tokens + 24 = 44, so 50 billed tokens logs once. A
// bytes-only check would compute (30 + 60)/3 + 24 = 54 and miss it.
func TestLostStep_OutputTokenHeuristic_ReportedReasoningTokensStillLeaveExcess(t *testing.T) {
	const textMarker = "TXT_SECRET_REMAIN_1f6"
	const reasoningMarker = "RSN_SECRET_REMAIN_5e7"
	text := textMarker + strings.Repeat("t", 30-len(textMarker))
	reasoning := reasoningMarker + strings.Repeat("r", 60-len(reasoningMarker))

	logs, resp, err := runOutputHeuristicCase(t, text, reasoning, "stop",
		usageWithReasoningTokens(5, 50, 10))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content, "the answer itself goes on unchanged")
	assertOutputMismatchLine(t, logs, "stop", 50, 30, 60, "test-model", textMarker, reasoningMarker)
}

// ---------------------------------------------------------------------------
// Audit: other adapters that collect tool calls
// ---------------------------------------------------------------------------

// TestLostCallAudit_AnthropicStopReasonToolUseWithNoToolUseBlockMustFailLoudly:
// Anthropic's stream accumulates blocks and parseResponse iterates them in
// order (no index lookup), so an existing tool_use block cannot be dropped by
// arithmetic. It does silently accept stop_reason "tool_use" with no tool_use
// block, however: the announcing text comes back as a finished answer with
// finish_reason "tool_calls" and zero calls. This red test names that fault.
func TestLostCallAudit_AnthropicStopReasonToolUseWithNoToolUseBlockMustFailLoudly(t *testing.T) {
	const textMarker = "TEXT_SECRET_ANTHROPIC_A5"
	stream := strings.Join([]string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"usage":{"input_tokens":9,"output_tokens":0}}}`,
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + textMarker + `"}}`,
		`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}`,
		`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
		`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
		"",
	}, "\n\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(stream))
	}))
	t.Cleanup(server.Close)

	p := anthropicprovider.NewProviderWithBaseURL("test-token", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := p.ChatStream(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}}, nil, "claude-sonnet-4-6", nil, nil, nil)

	if resp != nil {
		t.Errorf("ChatStream response = %+v, want nil: stop_reason tool_use with no tool_use block must not return the announcing text as a finished answer", resp)
	}
	if err == nil {
		t.Fatalf("ChatStream error = nil, want a typed *common.StreamProviderError: stop_reason tool_use with no tool_use block must fail loudly")
	}
	var streamErr *common.StreamProviderError
	if !errors.As(err, &streamErr) {
		t.Fatalf("error type = %T (%v), want *common.StreamProviderError", err, err)
	}
}

// TestLostCallAudit_NonStreamedOpenAICompatReplyAnnouncingToolCallsWithNoCallMustFailLoudly:
// the non-streamed JSON path parses the message's tool_calls array in order
// (no index arithmetic), but it silently accepts finish_reason "tool_calls"
// with an empty tool_calls array and returns the content as a finished answer.
func TestLostCallAudit_NonStreamedOpenAICompatReplyAnnouncingToolCallsWithNoCallMustFailLoudly(t *testing.T) {
	const textMarker = "TEXT_SECRET_NONSTREAM_B6"
	body := `{"object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"` + textMarker + `"},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":4,"completion_tokens":6,"total_tokens":10}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	resp, err := callOpenAIChatStream(t, server.URL)
	if resp != nil {
		t.Errorf("ChatStream response = %+v, want nil: finish_reason tool_calls with no call must not return the announcing text as a finished answer", resp)
	}
	if err == nil {
		t.Fatalf("ChatStream error = nil, want a typed *common.StreamProviderError")
	}
	var streamErr *common.StreamProviderError
	if !errors.As(err, &streamErr) {
		t.Fatalf("error type = %T (%v), want *common.StreamProviderError", err, err)
	}
}

// TestLostCallAudit_BedrockStopReasonToolUseWithNoToolUseBlockMustFailLoudly:
// Bedrock has no streaming path and its parseResponse iterates content blocks
// in order (no index arithmetic), but stopReason "tool_use" with no toolUse
// block silently returns the text with finish_reason "tool_calls".
func TestLostCallAudit_BedrockStopReasonToolUseWithNoToolUseBlockMustFailLoudly(t *testing.T) {
	const textMarker = "TEXT_SECRET_BEDROCK_C7"
	body := `{"output":{"message":{"role":"assistant","content":[{"text":"` + textMarker + `"}]}},"stopReason":"tool_use","usage":{"inputTokens":4,"outputTokens":6,"totalTokens":10}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	p, err := bedrock.NewProvider("fake-key", bedrock.WithBaseEndpoint(server.URL))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := p.Chat(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}}, nil, "test-model", nil)

	if resp != nil {
		t.Errorf("Chat response = %+v, want nil: stopReason tool_use with no toolUse block must not return the announcing text as a finished answer", resp)
	}
	if err == nil {
		t.Fatalf("Chat error = nil, want a typed *common.StreamProviderError")
	}
	var streamErr *common.StreamProviderError
	if !errors.As(err, &streamErr) {
		t.Fatalf("error type = %T (%v), want *common.StreamProviderError", err, err)
	}
}
