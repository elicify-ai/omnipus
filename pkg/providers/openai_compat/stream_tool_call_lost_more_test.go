package openai_compat_test

// A started tool call can no longer be lost without a trace.
//
// This second file covers the remaining ways a started call was lost:
//   - Anthropic without streaming (plain Chat, API key, JSON answer) accepted
//     stop_reason tool_use with text and no tool_use block.
//   - The OpenAI-compatible stream merged two different calls under the same
//     index into one accum instead of returning both in arrival order.
//   - A nameless call was accepted by the non-streamed OpenAI-compatible
//     answer, Anthropic (streaming and non-streaming), and Bedrock.
// It also adds usage and warning-line assertions for the three sibling cases
// from the first file.
//
// Expected values are derived from the behaviour rule, not from the code.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	anthropicprovider "github.com/elicify-ai/omnipus/pkg/providers/anthropic"
	"github.com/elicify-ai/omnipus/pkg/providers/bedrock"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/openai_compat"
)

func moreIntPtr(v int) *int { return &v }

func callOpenAIChat(t *testing.T, apiBase string) (*openai_compat.LLMResponse, error) {
	t.Helper()
	p, err := openai_compat.NewProvider("key", apiBase, "")
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return p.Chat(ctx,
		[]openai_compat.Message{{Role: "user", Content: "hi"}},
		nil,
		"test-model",
		nil,
	)
}

type moreExpectedCall struct {
	ID        string
	Name      string
	Arguments map[string]any
}

func assertOrdinaryAnswer(t *testing.T, resp *openai_compat.LLMResponse, text, finishReason string,
	promptTokens, completionTokens, totalTokens int, calls []moreExpectedCall) {
	t.Helper()
	require.NotNil(t, resp)
	require.Equal(t, text, resp.Content, "answer text")
	require.Equal(t, finishReason, resp.FinishReason, "finish reason")
	assertUsage(t, resp.Usage, promptTokens, completionTokens, totalTokens)
	if len(calls) == 0 {
		require.Empty(t, resp.ToolCalls, "text-only answer has no tool calls")
		return
	}
	require.Len(t, resp.ToolCalls, len(calls), "tool calls count")
	for i, want := range calls {
		require.Equal(t, want.ID, resp.ToolCalls[i].ID, "ToolCalls[%d].ID", i)
		require.Equal(t, want.Name, resp.ToolCalls[i].Name, "ToolCalls[%d].Name", i)
		require.Equal(t, want.Arguments, resp.ToolCalls[i].Arguments, "ToolCalls[%d].Arguments", i)
	}
}

func moreJSONServer(t *testing.T, raw []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// moreToolDelta builds one streamed tool-call delta. A nil index omits the
// index key entirely; an empty id/name/arguments omits that key.
func moreToolDelta(index *int, id, name, arguments string) map[string]any {
	call := map[string]any{}
	if index != nil {
		call["index"] = *index
	}
	if id != "" {
		call["id"] = id
		call["type"] = "function"
	}
	fn := map[string]any{}
	if name != "" {
		fn["name"] = name
	}
	if arguments != "" {
		fn["arguments"] = arguments
	}
	call["function"] = fn
	return deltaChunk(map[string]any{"tool_calls": []any{call}}, nil)
}

func assertIncompleteReplyFailure(t *testing.T, resp *openai_compat.LLMResponse, err error,
	promptTokens, completionTokens, totalTokens int) {
	t.Helper()
	if resp != nil {
		t.Errorf("response = %+v, want nil: an incomplete reply must not be returned as an answer", resp)
	}
	if err == nil {
		t.Fatalf("error = nil, want the typed error of an incomplete reply")
	}
	var streamErr *common.StreamProviderError
	if !errors.As(err, &streamErr) {
		t.Fatalf("error type = %T (%v), want *common.StreamProviderError", err, err)
	}
	if !errors.Is(err, common.ErrEmptyStream) {
		t.Errorf("errors.Is(err, common.ErrEmptyStream) = false; want the same empty-reply typed error; err=%v", err)
	}
	assertUsage(t, streamErr.Usage, promptTokens, completionTokens, totalTokens)
}

func assertOneWarningWithoutContent(t *testing.T, logs capturedLogs, markers ...string) {
	t.Helper()
	warns := warningEntries(logs.entries)
	require.Len(t, warns, 1, "exactly one warning log line; log:\n%s", logs.raw)
	require.NotEmpty(t, warns[0]["message"], "warning line must carry a message")
	assertMarkersAbsent(t, logs, markers...)
}

// ---------------------------------------------------------------------------
// 1. Anthropic non-streaming announced tool_use with text and no block
// ---------------------------------------------------------------------------

func TestLostMore_AnthropicNonStreamingAnnouncedToolUseWithTextAndNoBlockFailsWithUsageAndWarning(t *testing.T) {
	const textMarker = "TEXT_SECRET_ANT_NONSTREAM_NO_BLOCK_8a1"
	body := map[string]any{
		"id":            "msg_1",
		"type":          "message",
		"role":          "assistant",
		"model":         "claude-sonnet-4-6",
		"content":       []any{map[string]any{"type": "text", "text": textMarker}},
		"stop_reason":   "tool_use",
		"stop_sequence": nil,
		"usage":         map[string]any{"input_tokens": 9, "output_tokens": 5},
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(server.Close)
	readLogs := captureLogs(t)

	p := anthropicprovider.NewProviderWithBaseURL("api-key", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, callErr := p.Chat(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"claude-sonnet-4-6",
		map[string]any{"max_tokens": 64},
	)
	assertIncompleteReplyFailure(t, resp, callErr, 9, 5, 14)
	assertOneWarningWithoutContent(t, readLogs(), textMarker)
}

// ---------------------------------------------------------------------------
// 2. OpenAI-compatible stream: two different calls under the same index
// ---------------------------------------------------------------------------

func TestLostMore_OpenAIStreamTwoCallsSameIndexDifferentIDsBothWithArguments(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_first", "first_tool", `{"a":1}`),
		moreToolDelta(idx, "call_second", "second_tool", `{"b":2}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 9)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "two different calls under the same index must both come out")
	assertToolCallsInOrder(t, resp,
		[]string{"call_first", "call_second"},
		[]string{"first_tool", "second_tool"},
		[]map[string]any{{"a": float64(1)}, {"b": float64(2)}},
	)
	assertUsage(t, resp.Usage, 5, 9, 14)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamTwoCallsSameIndexSecondWithoutArguments(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_first", "first_tool", `{"a":1}`),
		moreToolDelta(idx, "call_second", "second_tool", ""),
		finishChunk("tool_calls"),
		usageChunk(usageMap(6, 8)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "the second call without arguments must still come out as its own call")
	assertToolCallsInOrder(t, resp,
		[]string{"call_first", "call_second"},
		[]string{"first_tool", "second_tool"},
		[]map[string]any{{"a": float64(1)}, {}},
	)
	assertUsage(t, resp.Usage, 6, 8, 14)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamTwoCallsSameIndexBothWithoutIndexField(t *testing.T) {
	body := buildSSE(t,
		moreToolDelta(nil, "call_first", "first_tool", `{"a":1}`),
		moreToolDelta(nil, "call_second", "second_tool", `{"b":2}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(7, 10)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "two different calls with no index key in either delta must both come out")
	assertToolCallsInOrder(t, resp,
		[]string{"call_first", "call_second"},
		[]string{"first_tool", "second_tool"},
		[]map[string]any{{"a": float64(1)}, {"b": float64(2)}},
	)
	assertUsage(t, resp.Usage, 7, 10, 17)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamArgumentsWithoutIDBelongToCallOpenedLast(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_first", "first_tool", `{"a":1}`),
		moreToolDelta(idx, "call_second", "second_tool", `{"b":`),
		moreToolDelta(idx, "", "", `2}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 12)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "the id-less argument piece must extend the call opened last")
	assertToolCallsInOrder(t, resp,
		[]string{"call_first", "call_second"},
		[]string{"first_tool", "second_tool"},
		[]map[string]any{{"a": float64(1)}, {"b": float64(2)}},
	)
	assertUsage(t, resp.Usage, 5, 12, 17)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamSameIndexFirstCallWithoutIDThenDifferentIDAndNameSplits(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "", "first_tool", `{"a":1}`),
		moreToolDelta(idx, "call_second", "second_tool", `{"b":2}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 9)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "the second call with its own id and name must come out as a second call")
	assertToolCallsInOrder(t, resp,
		[]string{"", "call_second"},
		[]string{"first_tool", "second_tool"},
		[]map[string]any{{"a": float64(1)}, {"b": float64(2)}},
	)
	assertUsage(t, resp.Usage, 5, 9, 14)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamSameIndexNameWithoutIDThenIDWithSameNameIsOneCall(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "", "lookup", ""),
		moreToolDelta(idx, "call_same", "lookup", ""),
		moreToolDelta(idx, "", "", `{"q":"abc"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(6, 7)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "the same name with a later id at the same index stays one call")
	assertOneToolCall(t, resp, "call_same", "lookup", map[string]any{"q": "abc"})
	assertUsage(t, resp.Usage, 6, 7, 13)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamSameIndexDifferentIDWithoutNameAfterIDAndNameIsOneCall(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_first", "lookup", `{"q":`),
		moreToolDelta(idx, "call_later", "", `"abc"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(4, 5)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "a later different id without a name at the same index stays one call")
	assertOneToolCall(t, resp, "call_later", "lookup", map[string]any{"q": "abc"})
	assertUsage(t, resp.Usage, 4, 5, 9)
	assertNoWarnings(t, readLogs())
}

// ---------------------------------------------------------------------------
// 3. Controls that are green today
// ---------------------------------------------------------------------------

func TestLostMore_OpenAIStreamSameIDRepeatedEveryDeltaIsOneCall(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_same", "lookup", `{"q":`),
		moreToolDelta(idx, "call_same", "", `"abc`),
		moreToolDelta(idx, "call_same", "", `"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 9)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "the same id repeated in every delta is one call")
	assertOneToolCall(t, resp, "call_same", "lookup", map[string]any{"q": "abc"})
	assertUsage(t, resp.Usage, 5, 9, 14)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamIndicesZeroAndOneInterleavedPiecesStayTwoCalls(t *testing.T) {
	zero, one := moreIntPtr(0), moreIntPtr(1)
	body := buildSSE(t,
		moreToolDelta(zero, "call_zero", "alpha", `{"a":`),
		moreToolDelta(one, "call_one", "beta", `{"b":`),
		moreToolDelta(zero, "call_zero", "", `1}`),
		moreToolDelta(one, "call_one", "", `2}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 10)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "indices 0 and 1 interleaved piece by piece stay two calls")
	assertToolCallsInOrder(t, resp,
		[]string{"call_zero", "call_one"},
		[]string{"alpha", "beta"},
		[]map[string]any{{"a": float64(1)}, {"b": float64(2)}},
	)
	assertUsage(t, resp.Usage, 5, 10, 15)
	assertNoWarnings(t, readLogs())
}

// ---------------------------------------------------------------------------
// 4. A call without a name in the non-streamed and other adapters
// ---------------------------------------------------------------------------

func TestLostMore_OpenAINonStreamingNamelessCallFailsWithUsageAndWarning(t *testing.T) {
	const textMarker = "TEXT_SECRET_OPENAI_NAMELESS_4c8"
	const argMarker = "ARG_SECRET_OPENAI_NAMELESS_2d1"
	body := map[string]any{
		"object": "chat.completion",
		"choices": []any{map[string]any{
			"index": 0,
			"message": map[string]any{
				"role":    "assistant",
				"content": textMarker,
				"tool_calls": []any{map[string]any{
					"id":   "call_unnamed",
					"type": "function",
					"function": map[string]any{
						"arguments": `{"q":"` + argMarker + `"}`,
					},
				}},
			},
			"finish_reason": "tool_calls",
		}},
		"usage": usageMap(4, 6),
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(server.Close)
	readLogs := captureLogs(t)

	resp, callErr := callOpenAIChatStream(t, server.URL)
	assertIncompleteReplyFailure(t, resp, callErr, 4, 6, 10)
	assertOneWarningWithoutContent(t, readLogs(), textMarker, argMarker)
}

func TestLostMore_AnthropicStreamingNamelessCallFailsWithUsageAndWarning(t *testing.T) {
	const textMarker = "TEXT_SECRET_ANT_STREAM_NAMELESS_9e2"
	const argMarker = "ARG_SECRET_ANT_STREAM_NAMELESS_6b4"
	events := append(make([]map[string]any, 0, 16), anthropicMessageStart(9))
	events = append(events, anthropicTextBlockEvents(0, textMarker)...)
	events = append(events, anthropicToolUseBlockEvents(1, "toolu_nameless", "", `{"q":"`+argMarker+`"}`)...)
	events = append(events, anthropicStopEvents("tool_use", 5)...)
	stream := anthropicEventStream(t, events...)
	server := sseServer(t, stream)
	readLogs := captureLogs(t)

	p := anthropicprovider.NewProviderWithBaseURL("test-token", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, callErr := p.ChatStream(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"claude-sonnet-4-6",
		map[string]any{"max_tokens": 64},
		nil,
		nil,
	)
	assertIncompleteReplyFailure(t, resp, callErr, 9, 5, 14)
	assertOneWarningWithoutContent(t, readLogs(), textMarker, argMarker)
}

func TestLostMore_AnthropicNonStreamingNamelessCallFailsWithUsageAndWarning(t *testing.T) {
	const textMarker = "TEXT_SECRET_ANT_NONSTREAM_NAMELESS_7f3"
	const argMarker = "ARG_SECRET_ANT_NONSTREAM_NAMELESS_1a5"
	body := map[string]any{
		"id":    "msg_1",
		"type":  "message",
		"role":  "assistant",
		"model": "claude-sonnet-4-6",
		"content": []any{
			map[string]any{"type": "text", "text": textMarker},
			map[string]any{
				"type":  "tool_use",
				"id":    "toolu_nameless",
				"name":  "",
				"input": map[string]any{"q": argMarker},
			},
		},
		"stop_reason":   "tool_use",
		"stop_sequence": nil,
		"usage":         map[string]any{"input_tokens": 9, "output_tokens": 5},
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(server.Close)
	readLogs := captureLogs(t)

	p := anthropicprovider.NewProviderWithBaseURL("api-key", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, callErr := p.Chat(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"claude-sonnet-4-6",
		map[string]any{"max_tokens": 64},
	)
	assertIncompleteReplyFailure(t, resp, callErr, 9, 5, 14)
	assertOneWarningWithoutContent(t, readLogs(), textMarker, argMarker)
}

func TestLostMore_BedrockNamelessCallFailsWithUsageAndWarning(t *testing.T) {
	const textMarker = "TEXT_SECRET_BEDROCK_NAMELESS_3d7"
	const argMarker = "ARG_SECRET_BEDROCK_NAMELESS_8c2"
	body := map[string]any{
		"output": map[string]any{
			"message": map[string]any{
				"role": "assistant",
				"content": []any{
					map[string]any{"text": textMarker},
					map[string]any{"toolUse": map[string]any{
						"toolUseId": "call_nameless",
						"name":      "",
						"input":     map[string]any{"q": argMarker},
					}},
				},
			},
		},
		"stopReason": "tool_use",
		"usage":      map[string]any{"inputTokens": 7, "outputTokens": 3, "totalTokens": 10},
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(server.Close)
	readLogs := captureLogs(t)

	p, err := bedrock.NewProvider("fake-key", bedrock.WithBaseEndpoint(server.URL))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, callErr := p.Chat(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"test-model",
		nil,
	)
	assertIncompleteReplyFailure(t, resp, callErr, 7, 3, 10)
	assertOneWarningWithoutContent(t, readLogs(), textMarker, argMarker)
}

// ---------------------------------------------------------------------------
// Sibling rows: usage and warning line for the three audit cases
// ---------------------------------------------------------------------------

func TestLostMore_Sibling_AnthropicStreamingAnnouncedToolUseWithTextNoCallUsageAndWarning(t *testing.T) {
	const textMarker = "TEXT_SECRET_SIBLING_ANT_STREAM_5b9"
	events := append(make([]map[string]any, 0, 16), anthropicMessageStart(9))
	events = append(events, anthropicTextBlockEvents(0, textMarker)...)
	events = append(events, anthropicStopEvents("tool_use", 5)...)
	server := sseServer(t, anthropicEventStream(t, events...))
	readLogs := captureLogs(t)

	p := anthropicprovider.NewProviderWithBaseURL("test-token", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, callErr := p.ChatStream(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"claude-sonnet-4-6",
		map[string]any{"max_tokens": 64},
		nil,
		nil,
	)
	assertIncompleteReplyFailure(t, resp, callErr, 9, 5, 14)
	assertOneWarningWithoutContent(t, readLogs(), textMarker)
}

func TestLostMore_Sibling_OpenAINonStreamedAnnouncedToolCallsWithTextNoCallUsageAndWarning(t *testing.T) {
	const textMarker = "TEXT_SECRET_SIBLING_OPENAI_JSON_4e1"
	body := map[string]any{
		"object": "chat.completion",
		"choices": []any{map[string]any{
			"index": 0,
			"message": map[string]any{
				"role":    "assistant",
				"content": textMarker,
			},
			"finish_reason": "tool_calls",
		}},
		"usage": usageMap(4, 6),
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(server.Close)
	readLogs := captureLogs(t)

	resp, callErr := callOpenAIChatStream(t, server.URL)
	assertIncompleteReplyFailure(t, resp, callErr, 4, 6, 10)
	assertOneWarningWithoutContent(t, readLogs(), textMarker)
}

func TestLostMore_Sibling_BedrockAnnouncedToolUseWithTextNoCallUsageAndWarning(t *testing.T) {
	const textMarker = "TEXT_SECRET_SIBLING_BEDROCK_6f2"
	body := map[string]any{
		"output": map[string]any{
			"message": map[string]any{
				"role":    "assistant",
				"content": []any{map[string]any{"text": textMarker}},
			},
		},
		"stopReason": "tool_use",
		"usage":      map[string]any{"inputTokens": 4, "outputTokens": 6, "totalTokens": 10},
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(server.Close)
	readLogs := captureLogs(t)

	p, err := bedrock.NewProvider("fake-key", bedrock.WithBaseEndpoint(server.URL))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, callErr := p.Chat(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"test-model",
		nil,
	)
	assertIncompleteReplyFailure(t, resp, callErr, 4, 6, 10)
	assertOneWarningWithoutContent(t, readLogs(), textMarker)
}

// ---------------------------------------------------------------------------
// (a) Same index, no ids, different names: fail, never glue arguments
// ---------------------------------------------------------------------------

func TestLostMore_OpenAIStreamSameIndexNoIDsDifferentNamesFailsAndNeverGluesArguments(t *testing.T) {
	const textMarker = "TEXT_SECRET_SAME_INDEX_NO_ID_7c3"
	const firstArg = "ARG_SECRET_FIRST_NO_ID_4a8"
	const secondArg = "ARG_SECRET_SECOND_NO_ID_9e2"
	idx := moreIntPtr(0)
	body := buildSSE(t,
		textDeltaChunk("announcing "+textMarker),
		moreToolDelta(idx, "", "first_tool", `{"a":"`+firstArg+`"}`),
		moreToolDelta(idx, "", "second_tool", `{"b":"`+secondArg+`"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 11)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	assertIncompleteReplyFailure(t, resp, err, 5, 11, 16)
	require.False(t, errors.Is(err, common.ErrToolArgumentsUndecodable),
		"two id-less calls with different names must fail as a typed incomplete reply, never as glued/invalid arguments")
	assertOneWarningWithoutContent(t, readLogs(), textMarker, firstArg, secondArg)
}

// ---------------------------------------------------------------------------
// (b) Ordinary answers on every route: green before and after
// ---------------------------------------------------------------------------

func TestLostMore_Control_OpenAIStreamTextOnly(t *testing.T) {
	const text = "ORDINARY_STREAM_TEXT_3a1"
	body := buildSSE(t,
		textDeltaChunk(text),
		finishChunk("stop"),
		usageChunk(usageMap(5, 9)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "stop", 5, 9, 14, nil)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_Control_OpenAIStreamTwoCompleteCalls(t *testing.T) {
	const text = "ORDINARY_STREAM_TEXT_WITH_CALLS_8b2"
	body := buildSSE(t,
		textDeltaChunk(text),
		toolCallChunk(0, "call_a", "alpha", `{"a":"one"}`),
		toolCallChunk(1, "call_b", "beta", `{"b":"two"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 9)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "tool_calls", 5, 9, 14, []moreExpectedCall{
		{ID: "call_a", Name: "alpha", Arguments: map[string]any{"a": "one"}},
		{ID: "call_b", Name: "beta", Arguments: map[string]any{"b": "two"}},
	})
	assertNoWarnings(t, readLogs())
}

func openAINonStreamedBody(t *testing.T, text string, calls []map[string]any, finishReason string, prompt, completion int) []byte {
	t.Helper()
	message := map[string]any{"role": "assistant", "content": text}
	if calls != nil {
		message["tool_calls"] = calls
	}
	body := map[string]any{
		"object": "chat.completion",
		"choices": []any{map[string]any{
			"index":         0,
			"message":       message,
			"finish_reason": finishReason,
		}},
		"usage": usageMap(prompt, completion),
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	return raw
}

func TestLostMore_Control_OpenAINonStreamedTextOnly(t *testing.T) {
	const text = "ORDINARY_NONSTREAM_TEXT_6d4"
	raw := openAINonStreamedBody(t, text, nil, "stop", 4, 6)
	server := moreJSONServer(t, raw)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChat(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "stop", 4, 6, 10, nil)

	resp, err = callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "stop", 4, 6, 10, nil)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_Control_OpenAINonStreamedTwoCompleteCalls(t *testing.T) {
	const text = "ORDINARY_NONSTREAM_WITH_CALLS_2f7"
	raw := openAINonStreamedBody(t, text, []map[string]any{
		{"id": "call_a", "type": "function", "function": map[string]any{"name": "alpha", "arguments": `{"a":"one"}`}},
		{"id": "call_b", "type": "function", "function": map[string]any{"name": "beta", "arguments": `{"b":"two"}`}},
	}, "tool_calls", 4, 6)
	server := moreJSONServer(t, raw)
	readLogs := captureLogs(t)
	wantCalls := []moreExpectedCall{
		{ID: "call_a", Name: "alpha", Arguments: map[string]any{"a": "one"}},
		{ID: "call_b", Name: "beta", Arguments: map[string]any{"b": "two"}},
	}

	resp, err := callOpenAIChat(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "tool_calls", 4, 6, 10, wantCalls)

	resp, err = callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "tool_calls", 4, 6, 10, wantCalls)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_Control_AnthropicStreamingTextOnly(t *testing.T) {
	const text = "ORDINARY_ANTHROPIC_STREAM_TEXT_9c1"
	events := append(make([]map[string]any, 0, 16), anthropicMessageStart(12))
	events = append(events, anthropicTextBlockEvents(0, text)...)
	events = append(events, anthropicStopEvents("end_turn", 7)...)
	server := sseServer(t, anthropicEventStream(t, events...))
	readLogs := captureLogs(t)

	p := anthropicprovider.NewProviderWithBaseURL("test-token", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := p.ChatStream(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"claude-sonnet-4-6",
		map[string]any{"max_tokens": 64},
		nil,
		nil,
	)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "stop", 12, 7, 19, nil)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_Control_AnthropicStreamingTwoCompleteCalls(t *testing.T) {
	const text = "ORDINARY_ANTHROPIC_STREAM_CALLS_5e3"
	events := append(make([]map[string]any, 0, 16), anthropicMessageStart(12))
	events = append(events, anthropicTextBlockEvents(0, text)...)
	events = append(events, anthropicToolUseBlockEvents(1, "toolu_a", "alpha", `{"a":"one"}`)...)
	events = append(events, anthropicToolUseBlockEvents(2, "toolu_b", "beta", `{"b":"two"}`)...)
	events = append(events, anthropicStopEvents("tool_use", 7)...)
	server := sseServer(t, anthropicEventStream(t, events...))
	readLogs := captureLogs(t)

	p := anthropicprovider.NewProviderWithBaseURL("test-token", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := p.ChatStream(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"claude-sonnet-4-6",
		map[string]any{"max_tokens": 64},
		nil,
		nil,
	)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "tool_calls", 12, 7, 19, []moreExpectedCall{
		{ID: "toolu_a", Name: "alpha", Arguments: map[string]any{"a": "one"}},
		{ID: "toolu_b", Name: "beta", Arguments: map[string]any{"b": "two"}},
	})
	assertNoWarnings(t, readLogs())
}

func TestLostMore_Control_AnthropicNonStreamingTextOnly(t *testing.T) {
	const text = "ORDINARY_ANTHROPIC_CHAT_TEXT_4b6"
	body := map[string]any{
		"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-6",
		"content":       []any{map[string]any{"type": "text", "text": text}},
		"stop_reason":   "end_turn",
		"stop_sequence": nil,
		"usage":         map[string]any{"input_tokens": 13, "output_tokens": 6},
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := moreJSONServer(t, raw)
	readLogs := captureLogs(t)

	p := anthropicprovider.NewProviderWithBaseURL("api-key", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := p.Chat(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"claude-sonnet-4-6",
		map[string]any{"max_tokens": 64},
	)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "stop", 13, 6, 19, nil)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_Control_AnthropicNonStreamingTwoCompleteCalls(t *testing.T) {
	const text = "ORDINARY_ANTHROPIC_CHAT_CALLS_1d8"
	body := map[string]any{
		"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-6",
		"content": []any{
			map[string]any{"type": "text", "text": text},
			map[string]any{"type": "tool_use", "id": "toolu_a", "name": "alpha", "input": map[string]any{"a": "one"}},
			map[string]any{"type": "tool_use", "id": "toolu_b", "name": "beta", "input": map[string]any{"b": "two"}},
		},
		"stop_reason":   "tool_use",
		"stop_sequence": nil,
		"usage":         map[string]any{"input_tokens": 13, "output_tokens": 6},
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := moreJSONServer(t, raw)
	readLogs := captureLogs(t)

	p := anthropicprovider.NewProviderWithBaseURL("api-key", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := p.Chat(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"claude-sonnet-4-6",
		map[string]any{"max_tokens": 64},
	)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "tool_calls", 13, 6, 19, []moreExpectedCall{
		{ID: "toolu_a", Name: "alpha", Arguments: map[string]any{"a": "one"}},
		{ID: "toolu_b", Name: "beta", Arguments: map[string]any{"b": "two"}},
	})
	assertNoWarnings(t, readLogs())
}

func TestLostMore_Control_BedrockTextOnly(t *testing.T) {
	const text = "ORDINARY_BEDROCK_TEXT_7a4"
	body := map[string]any{
		"output": map[string]any{
			"message": map[string]any{
				"role":    "assistant",
				"content": []any{map[string]any{"text": text}},
			},
		},
		"stopReason": "end_turn",
		"usage":      map[string]any{"inputTokens": 11, "outputTokens": 8, "totalTokens": 19},
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := moreJSONServer(t, raw)
	readLogs := captureLogs(t)

	p, err := bedrock.NewProvider("fake-key", bedrock.WithBaseEndpoint(server.URL))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := p.Chat(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"test-model",
		nil,
	)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "stop", 11, 8, 19, nil)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_Control_BedrockTwoCompleteCalls(t *testing.T) {
	const text = "ORDINARY_BEDROCK_CALLS_3c9"
	body := map[string]any{
		"output": map[string]any{
			"message": map[string]any{
				"role": "assistant",
				"content": []any{
					map[string]any{"text": text},
					map[string]any{"toolUse": map[string]any{"toolUseId": "call_a", "name": "alpha", "input": map[string]any{"a": "one"}}},
					map[string]any{"toolUse": map[string]any{"toolUseId": "call_b", "name": "beta", "input": map[string]any{"b": "two"}}},
				},
			},
		},
		"stopReason": "tool_use",
		"usage":      map[string]any{"inputTokens": 11, "outputTokens": 8, "totalTokens": 19},
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	server := moreJSONServer(t, raw)
	readLogs := captureLogs(t)

	p, err := bedrock.NewProvider("fake-key", bedrock.WithBaseEndpoint(server.URL))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := p.Chat(ctx,
		[]providers.Message{{Role: "user", Content: "hi"}},
		nil,
		"test-model",
		nil,
	)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "tool_calls", 11, 8, 19, []moreExpectedCall{
		{ID: "call_a", Name: "alpha", Arguments: map[string]any{"a": "one"}},
		{ID: "call_b", Name: "beta", Arguments: map[string]any{"b": "two"}},
	})
	assertNoWarnings(t, readLogs())
}

// ---------------------------------------------------------------------------
// Lost call AFTER text was already shown: real adapter + real fallback chain
// ---------------------------------------------------------------------------

func TestLostMore_FallbackChainNoRetryAfterTextShownWhenCallIsLost(t *testing.T) {
	const shownMarker = "TEXT_SECRET_SHOWN_BEFORE_LOSS_7b2"
	const shownText = "calling a tool " + shownMarker
	const backupText = "BACKUP_ANSWER_MUST_NOT_BE_USED_4e9"

	primaryLostBody := buildSSE(t,
		textDeltaChunk(shownText),
		finishChunk("tool_calls"),
		usageChunk(usageMap(4, 6)),
	)
	backupCompleteBody := buildSSE(t,
		textDeltaChunk(backupText),
		finishChunk("stop"),
		usageChunk(usageMap(9, 9)),
	)

	var primaryRequests atomic.Int64
	primaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		primaryRequests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(primaryLostBody))
	}))
	t.Cleanup(primaryServer.Close)

	var backupRequests atomic.Int64
	backupServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		backupRequests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(backupCompleteBody))
	}))
	t.Cleanup(backupServer.Close)

	primaryProvider, err := openai_compat.NewProvider("key", primaryServer.URL, "")
	require.NoError(t, err)
	backupProvider, err := openai_compat.NewProvider("key", backupServer.URL, "")
	require.NoError(t, err)
	readLogs := captureLogs(t)

	// The same wiring as pkg/agent/loop_run_turn.go::callProviderOnce and
	// runProviderAttempt: attempt-local streamed-byte counter attached to the
	// chain ctx, reset at attempt entry, incremented by each visible text
	// delta before it is handed onward.
	var streamed atomic.Int64
	ctx := providers.WithStreamedBytesCheck(context.Background(), func() int64 {
		return streamed.Load()
	})
	var shown []string
	var lastShown string
	onChunk := func(accumulated string) {
		if len(accumulated) < len(lastShown) {
			return
		}
		delta := accumulated[len(lastShown):]
		lastShown = accumulated
		if delta != "" {
			streamed.Add(int64(len(delta)))
			shown = append(shown, delta)
		}
	}

	chain := providers.NewFallbackChain(providers.NewCooldownTracker())
	candidates := []providers.FallbackCandidate{
		{Provider: "primary", Model: "primary-model"},
		{Provider: "backup", Model: "backup-model"},
	}
	res, execErr := chain.Execute(ctx, candidates,
		func(attemptCtx context.Context, providerName, model string) (*providers.LLMResponse, error) {
			p := primaryProvider
			if providerName == "backup" {
				p = backupProvider
			}
			streamed.Store(0) // C-10 counts THIS attempt only
			return p.ChatStream(attemptCtx,
				[]providers.Message{{Role: "user", Content: "hi"}},
				nil,
				model,
				nil,
				onChunk,
				nil,
			)
		})

	require.NotNil(t, execErr, "a lost call after text was shown must end in an error, not a finished answer")
	require.Nil(t, res, "no answer is returned once a started tool call was lost")
	require.Equal(t, int64(1), primaryRequests.Load(), "exactly one request to the primary provider")
	require.Equal(t, int64(0), backupRequests.Load(), "the fallback model is never called after text was shown")

	require.Equal(t, []string{shownText}, shown, "the preamble text is shown exactly once")
	require.Equal(t, 1, strings.Count(strings.Join(shown, ""), shownMarker), "the shown text is not duplicated")
	require.Equal(t, int64(len(shownText)), streamed.Load(), "the streamed-byte check saw the shown bytes")

	var streamErr *common.StreamProviderError
	require.True(t, errors.As(execErr, &streamErr), "error = %T (%v), want the typed incomplete-reply error", execErr, execErr)
	require.True(t, errors.Is(execErr, common.ErrEmptyStream), "the lost call keeps the incomplete-reply identity; err=%v", execErr)
	assertUsage(t, streamErr.Usage, 4, 6, 10)

	assertOneWarningWithoutContent(t, readLogs(), shownMarker, backupText)
}

// ---------------------------------------------------------------------------
// Anthropic SSE event builders
// ---------------------------------------------------------------------------

func anthropicMessageStart(inputTokens int) map[string]any {
	return map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            "msg_1",
			"type":          "message",
			"role":          "assistant",
			"content":       []any{},
			"model":         "claude-sonnet-4-6",
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage":         map[string]any{"input_tokens": inputTokens, "output_tokens": 0},
		},
	}
}

func anthropicTextBlockEvents(index int, text string) []map[string]any {
	return []map[string]any{
		{"type": "content_block_start", "index": index, "content_block": map[string]any{"type": "text", "text": ""}},
		{"type": "content_block_delta", "index": index, "delta": map[string]any{"type": "text_delta", "text": text}},
		{"type": "content_block_stop", "index": index},
	}
}

func anthropicToolUseBlockEvents(index int, id, name, arguments string) []map[string]any {
	return []map[string]any{
		{"type": "content_block_start", "index": index, "content_block": map[string]any{
			"type": "tool_use", "id": id, "name": name, "input": map[string]any{},
		}},
		{"type": "content_block_delta", "index": index, "delta": map[string]any{
			"type": "input_json_delta", "partial_json": arguments,
		}},
		{"type": "content_block_stop", "index": index},
	}
}

func anthropicStopEvents(stopReason string, outputTokens int) []map[string]any {
	return []map[string]any{
		{"type": "message_delta", "delta": map[string]any{"stop_reason": stopReason}, "usage": map[string]any{"output_tokens": outputTokens}},
		{"type": "message_stop"},
	}
}

func anthropicEventStream(t *testing.T, events ...map[string]any) string {
	t.Helper()
	var b strings.Builder
	for _, event := range events {
		typ, _ := event["type"].(string)
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatalf("marshal Anthropic SSE event: %v", err)
		}
		b.WriteString("event: ")
		b.WriteString(typ)
		b.WriteString("\ndata: ")
		b.Write(raw)
		b.WriteString("\n\n")
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// A named delta at an index where a call is already open
//
// The rule these rows come from:
//   - other id, other name: a new call, also when the open call has no id yet;
//   - other id, same name: a new call only when the arguments collected so far
//     are complete JSON; otherwise the same call goes on and the last id wins;
//   - same id or no id, other name: the reply fails like the other lost-call
//     failures; with the same id, a new name that begins with the old one is
//     the growing name of the same call;
//   - same id or no id, same name: the same call.
// A delta without a name belongs to the open call.
// ---------------------------------------------------------------------------

func TestLostMore_OpenAIStreamNewIDAndSameNameOnEveryPieceIsOneCall(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_piece_1", "lookup", `{"q":`),
		moreToolDelta(idx, "call_piece_2", "lookup", `"ab`),
		moreToolDelta(idx, "call_piece_3", "lookup", `c"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 9)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "a new id on every piece of one unfinished call must not split it")
	assertOneToolCall(t, resp, "call_piece_3", "lookup", map[string]any{"q": "abc"})
	assertUsage(t, resp.Usage, 5, 9, 14)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamNewIDAndSameNameWithEmptyFirstPieceIsOneCall(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_piece_1", "lookup", ""),
		moreToolDelta(idx, "call_piece_2", "lookup", `{"q":`),
		moreToolDelta(idx, "call_piece_3", "lookup", `"abc"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(6, 8)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "a call with no arguments yet goes on when a new id repeats its name")
	assertOneToolCall(t, resp, "call_piece_3", "lookup", map[string]any{"q": "abc"})
	assertUsage(t, resp.Usage, 6, 8, 14)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamTwoCompleteCallsOfSameToolAtSameIndexStayTwo(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_first", "lookup", `{"q":`),
		moreToolDelta(idx, "", "", `"one"}`),
		moreToolDelta(idx, "call_second", "lookup", `{"q":`),
		moreToolDelta(idx, "", "", `"two"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(7, 11)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "a new id after complete arguments is a second call of the same tool")
	assertToolCallsInOrder(t, resp,
		[]string{"call_first", "call_second"},
		[]string{"lookup", "lookup"},
		[]map[string]any{{"q": "one"}, {"q": "two"}},
	)
	assertUsage(t, resp.Usage, 7, 11, 18)
	assertNoWarnings(t, readLogs())
}

// assertNoSilentLoss accepts two outcomes only: the typed failure of an
// incomplete reply with its one warning, or every named call coming out.
func assertNoSilentLoss(t *testing.T, resp *openai_compat.LLMResponse, err error, logs capturedLogs,
	promptTokens, completionTokens int, wantArgs map[string]map[string]any) {
	t.Helper()
	if err != nil {
		assertIncompleteReplyFailure(t, resp, err, promptTokens, completionTokens, promptTokens+completionTokens)
		assertOneWarningWithoutContent(t, logs)
		return
	}
	require.NotNil(t, resp)
	require.Len(t, resp.ToolCalls, len(wantArgs),
		"without an error every named call must come out; ToolCalls = %+v", resp.ToolCalls)
	got := map[string]map[string]any{}
	for _, call := range resp.ToolCalls {
		got[call.Name] = call.Arguments
	}
	require.Equal(t, wantArgs, got, "each named call comes out with its own arguments")
}

// The second name carries no arguments, so that dropping one of the two names
// cannot be hidden behind an error about glued arguments.
func TestLostMore_OpenAIStreamNameThenIDWithoutNameThenOtherNameIsNeverSilentlyOneCall(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "", "first_tool", `{"a":1}`),
		moreToolDelta(idx, "call_x", "", ""),
		moreToolDelta(idx, "call_x", "second_tool", ""),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 9)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	assertNoSilentLoss(t, resp, err, readLogs(), 5, 9, map[string]map[string]any{
		"first_tool":  {"a": float64(1)},
		"second_tool": {},
	})
}

func TestLostMore_OpenAIStreamSameIDOtherNameFailsWithoutArgumentTextInTheLog(t *testing.T) {
	const firstArgMarker = "ARG_SECRET_SAME_ID_FIRST_2d7"
	const secondArgMarker = "ARG_SECRET_SAME_ID_SECOND_9c4"
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_same", "first_tool", `{"a":"`+firstArgMarker+`"}`),
		moreToolDelta(idx, "call_same", "second_tool", `{"b":"`+secondArgMarker+`"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(6, 12)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	assertLostCallFailure(t, resp, err, 6, 12, 18)
	assertOneWarningWithoutContent(t, readLogs(), firstArgMarker, secondArgMarker)
}

func TestLostMore_OpenAIStreamSameIDGrowingNameIsOneCall(t *testing.T) {
	idx := moreIntPtr(0)
	body := buildSSE(t,
		moreToolDelta(idx, "call_same", "get_", ""),
		moreToolDelta(idx, "call_same", "get_weather", ""),
		moreToolDelta(idx, "", "", `{"city":"Oslo"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(4, 7)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err, "a name that begins with the old one, under the same id, is the same call")
	assertOneToolCall(t, resp, "call_same", "get_weather", map[string]any{"city": "Oslo"})
	assertUsage(t, resp.Usage, 4, 7, 11)
	assertNoWarnings(t, readLogs())
}

func TestLostMore_OpenAIStreamSecondIndexBetweenPiecesNeverLosesACallSilently(t *testing.T) {
	zero, one := moreIntPtr(0), moreIntPtr(1)
	body := buildSSE(t,
		moreToolDelta(zero, "", "first_tool", `{"a":1}`),
		moreToolDelta(one, "call_one", "other_tool", `{"c":3}`),
		moreToolDelta(zero, "call_x", "", ""),
		moreToolDelta(zero, "call_x", "second_tool", ""),
		finishChunk("tool_calls"),
		usageChunk(usageMap(8, 13)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	assertNoSilentLoss(t, resp, err, readLogs(), 8, 13, map[string]map[string]any{
		"first_tool":  {"a": float64(1)},
		"other_tool":  {"c": float64(3)},
		"second_tool": {},
	})
}

// Joining pieces that carry different ids into one call may be noted at most
// once per reply at Info level, without ids, arguments or reply text. Writing
// no line at all is allowed.
func TestLostMore_OpenAIStreamJoiningDifferentIDsLogsAtMostOneInfoLineWithoutContent(t *testing.T) {
	const textMarker = "TEXT_SECRET_JOINED_PIECES_5e8"
	const argMarker = "ARG_SECRET_JOINED_PIECES_1b6"
	ids := []string{"call_SECRET_JOIN_1", "call_SECRET_JOIN_2", "call_SECRET_JOIN_3"}

	for _, tc := range []struct {
		name   string
		pieces [3]string
	}{
		{"arguments in every piece", [3]string{`{"q":"`, argMarker, `"}`}},
		{"first piece empty", [3]string{"", `{"q":"` + argMarker, `"}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := moreIntPtr(0)
			body := buildSSE(t,
				textDeltaChunk(textMarker),
				moreToolDelta(idx, ids[0], "lookup", tc.pieces[0]),
				moreToolDelta(idx, ids[1], "lookup", tc.pieces[1]),
				moreToolDelta(idx, ids[2], "lookup", tc.pieces[2]),
				finishChunk("tool_calls"),
				usageChunk(usageMap(5, 9)),
			)
			server := sseServer(t, body)
			readLogs := captureLogs(t)
			// captureLogs records warnings and above; Info lines are wanted here.
			logger.SetLevel(logger.INFO)
			const probe = "probe: info lines are captured"
			logger.InfoC("openai_compat_test", probe)

			resp, err := callOpenAIChatStream(t, server.URL)
			require.NoError(t, err)
			require.Equal(t, textMarker, resp.Content, "answer text")
			assertOneToolCall(t, resp, ids[2], "lookup", map[string]any{"q": argMarker})

			logs := readLogs()
			probes := 0
			var infoLines []map[string]any
			for _, entry := range logs.entries {
				require.NotEqual(t, "error", entry["level"], "no error line; log:\n%s", logs.raw)
				if entry["level"] != "info" {
					continue
				}
				if entry["message"] == probe {
					probes++
					continue
				}
				infoLines = append(infoLines, entry)
			}
			require.Equal(t, 1, probes, "the capture must see Info lines; log:\n%s", logs.raw)
			assertNoWarnings(t, logs)
			require.LessOrEqual(t, len(infoLines), 1, "at most one Info line; log:\n%s", logs.raw)
			assertMarkersAbsent(t, logs, append([]string{textMarker, argMarker}, ids...)...)
		})
	}
}
