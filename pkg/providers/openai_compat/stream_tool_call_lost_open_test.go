package openai_compat_test

// Further rows for #1969: a started tool call can no longer be lost without a
// trace. They pin the two diagnostic lines field by field, a reply that mixes a
// named and a nameless call, the reasoning-byte part of the output-token
// limit, and successful replies that must stay untouched.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	anthropicprovider "github.com/elicify-ai/omnipus/pkg/providers/anthropic"
	"github.com/elicify-ai/omnipus/pkg/providers/bedrock"
	"github.com/elicify-ai/omnipus/pkg/providers/openai_compat"
)

const (
	lostOpenWarnMessage = "provider ended the response without delivering all expected tool calls; reply discarded"
	lostOpenInfoMessage = "provider changed the identifier during a streamed tool call"
	lostOpenInfoProbe   = "probe: info lines are captured"
)

// lostOpenFields returns what a log entry carries beyond the logger's own keys.
func lostOpenFields(entry map[string]any) map[string]any {
	fields := map[string]any{}
	for key, value := range entry {
		if !logMetadataKeys[key] {
			fields[key] = value
		}
	}
	return fields
}

func assertLostOpenWarning(t *testing.T, logs capturedLogs, finishReason string,
	started, assembled, completionTokens int) {
	t.Helper()
	warns := warningEntries(logs.entries)
	require.Len(t, warns, 1, "exactly one warning; log:\n%s", logs.raw)
	require.Equal(t, lostOpenWarnMessage, warns[0]["message"], "warning message")
	require.Equal(t, map[string]any{
		"finish_reason":        finishReason,
		"tool_calls_started":   float64(started),
		"tool_calls_assembled": float64(assembled),
		"completion_tokens":    float64(completionTokens),
	}, lostOpenFields(warns[0]), "warning fields; log:\n%s", logs.raw)
}

// captureLostOpenInfo captures Info lines too, and writes a probe line so that
// an assertion about absent Info lines cannot pass on a blind capture.
func captureLostOpenInfo(t *testing.T) func() (capturedLogs, []map[string]any) {
	t.Helper()
	readLogs := captureLogs(t)
	logger.SetLevel(logger.INFO)
	logger.InfoC("openai_compat_test", lostOpenInfoProbe)
	return func() (capturedLogs, []map[string]any) {
		t.Helper()
		logs := readLogs()
		probes := 0
		infos := make([]map[string]any, 0, len(logs.entries))
		for _, entry := range logs.entries {
			require.NotEqual(t, "error", entry["level"], "no error line; log:\n%s", logs.raw)
			switch {
			case entry["level"] != "info":
			case entry["message"] == lostOpenInfoProbe:
				probes++
			default:
				infos = append(infos, entry)
			}
		}
		require.Equal(t, 1, probes, "the capture must see Info lines; log:\n%s", logs.raw)
		return logs, infos
	}
}

func TestLostOpen_TwoJoinedCallsInOneReplyLogOneInfoLineWithModelToolAndProviderOnly(t *testing.T) {
	zero, one := moreIntPtr(0), moreIntPtr(1)
	body := buildSSE(t,
		textDeltaChunk("TEXT_MARKER_JOIN"),
		moreToolDelta(zero, "call_MARKER_a1", "lookup", `{"q":"`),
		moreToolDelta(one, "call_MARKER_b1", "lookup", `{"q":"`),
		moreToolDelta(zero, "call_MARKER_a2", "lookup", `ARG_MARKER_A"}`),
		moreToolDelta(one, "call_MARKER_b2", "lookup", `ARG_MARKER_B"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 9)),
	)
	server := sseServer(t, body)
	p, err := openai_compat.NewProvider("key", server.URL, "", openai_compat.WithProviderID("test-provider"))
	require.NoError(t, err)
	read := captureLostOpenInfo(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := p.ChatStream(ctx, []openai_compat.Message{{Role: "user", Content: "hi"}},
		nil, "test-model", nil, nil, nil)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, "TEXT_MARKER_JOIN", "tool_calls", 5, 9, 14, []moreExpectedCall{
		{ID: "call_MARKER_a2", Name: "lookup", Arguments: map[string]any{"q": "ARG_MARKER_A"}},
		{ID: "call_MARKER_b2", Name: "lookup", Arguments: map[string]any{"q": "ARG_MARKER_B"}},
	})

	logs, infos := read()
	require.Len(t, infos, 1, "one Info line per reply, not one per call; log:\n%s", logs.raw)
	require.Equal(t, lostOpenInfoMessage, infos[0]["message"], "Info message")
	require.Equal(t, map[string]any{
		"model":     "test-model",
		"tool_name": "lookup",
		"provider":  "test-provider",
	}, lostOpenFields(infos[0]), "Info fields; log:\n%s", logs.raw)
	assertNoWarnings(t, logs)
	assertMarkersAbsent(t, logs, "TEXT_MARKER_JOIN", "ARG_MARKER_A", "ARG_MARKER_B", "call_MARKER_")
}

func TestLostOpen_NamedAndNamelessCallInOneStreamedReplyFailsWithCounts(t *testing.T) {
	body := buildSSE(t,
		textDeltaChunk("TEXT_MARKER_MIXED"),
		toolCallChunk(0, "call_named", "lookup", `{"q":"ARG_MARKER_NAMED"}`),
		toolCallChunk(1, "call_nameless", "", `{"q":"ARG_MARKER_NAMELESS"}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(5, 12)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	assertLostCallFailure(t, resp, err, 5, 12, 17)
	logs := readLogs()
	assertLostOpenWarning(t, logs, "tool_calls", 2, 1, 12)
	assertMarkersAbsent(t, logs, "TEXT_MARKER_MIXED", "ARG_MARKER_NAMED", "ARG_MARKER_NAMELESS")
}

func TestLostOpen_SiblingRepliesWarnWithExactMessageAndCounts(t *testing.T) {
	const marker = "TEXT_MARKER_SIBLING"
	chat := []providers.Message{{Role: "user", Content: "hi"}}
	marshal := func(t *testing.T, body map[string]any) []byte {
		t.Helper()
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		return raw
	}

	for _, tc := range []struct {
		name                          string
		call                          func(t *testing.T, ctx context.Context) (*providers.LLMResponse, error)
		finishReason                  string
		started, assembled            int
		prompt, completion, wantTotal int
	}{
		{
			name: "Anthropic stream",
			call: func(t *testing.T, ctx context.Context) (*providers.LLMResponse, error) {
				events := append(make([]map[string]any, 0, 8), anthropicMessageStart(9))
				events = append(events, anthropicTextBlockEvents(0, marker)...)
				events = append(events, anthropicStopEvents("tool_use", 5)...)
				server := sseServer(t, anthropicEventStream(t, events...))
				p := anthropicprovider.NewProviderWithBaseURL("test-token", server.URL)
				return p.ChatStream(ctx, chat, nil, "claude-sonnet-4-6",
					map[string]any{"max_tokens": 64}, nil, nil)
			},
			finishReason: "tool_use", prompt: 9, completion: 5, wantTotal: 14,
		},
		{
			name: "Anthropic JSON reply",
			call: func(t *testing.T, ctx context.Context) (*providers.LLMResponse, error) {
				server := moreJSONServer(t, marshal(t, map[string]any{
					"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-6",
					"content":     []any{map[string]any{"type": "text", "text": marker}},
					"stop_reason": "tool_use",
					"usage":       map[string]any{"input_tokens": 9, "output_tokens": 5},
				}))
				p := anthropicprovider.NewProviderWithBaseURL("api-key", server.URL)
				return p.Chat(ctx, chat, nil, "claude-sonnet-4-6", map[string]any{"max_tokens": 64})
			},
			finishReason: "tool_use", prompt: 9, completion: 5, wantTotal: 14,
		},
		{
			name: "OpenAI-compatible JSON reply, announced without a call",
			call: func(t *testing.T, _ context.Context) (*providers.LLMResponse, error) {
				server := moreJSONServer(t, openAINonStreamedBody(t, marker, nil, "tool_calls", 4, 6))
				return callOpenAIChatStream(t, server.URL)
			},
			finishReason: "tool_calls", prompt: 4, completion: 6, wantTotal: 10,
		},
		{
			name: "OpenAI-compatible JSON reply, one named and one nameless",
			call: func(t *testing.T, _ context.Context) (*providers.LLMResponse, error) {
				calls := []map[string]any{
					{"id": "call_named", "type": "function", "function": map[string]any{"name": "lookup", "arguments": `{}`}},
					{"id": "call_nameless", "type": "function", "function": map[string]any{"arguments": `{}`}},
				}
				server := moreJSONServer(t, openAINonStreamedBody(t, marker, calls, "tool_calls", 4, 6))
				return callOpenAIChatStream(t, server.URL)
			},
			finishReason: "tool_calls", started: 2, assembled: 1, prompt: 4, completion: 6, wantTotal: 10,
		},
		{
			name: "Bedrock reply",
			call: func(t *testing.T, ctx context.Context) (*providers.LLMResponse, error) {
				server := moreJSONServer(t, marshal(t, map[string]any{
					"output": map[string]any{"message": map[string]any{
						"role": "assistant", "content": []any{map[string]any{"text": marker}},
					}},
					"stopReason": "tool_use",
					"usage":      map[string]any{"inputTokens": 4, "outputTokens": 6, "totalTokens": 10},
				}))
				p, err := bedrock.NewProvider("fake-key", bedrock.WithBaseEndpoint(server.URL))
				require.NoError(t, err)
				return p.Chat(ctx, chat, nil, "test-model", nil)
			},
			finishReason: "tool_use", prompt: 4, completion: 6, wantTotal: 10,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readLogs := captureLogs(t)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			resp, err := tc.call(t, ctx)
			assertIncompleteReplyFailure(t, resp, err, tc.prompt, tc.completion, tc.wantTotal)
			logs := readLogs()
			assertLostOpenWarning(t, logs, tc.finishReason, tc.started, tc.assembled, tc.completion)
			assertMarkersAbsent(t, logs, marker)
		})
	}
}

// Text 30 bytes and reasoning 60 bytes allow (30+60)/3+24 = 54 tokens. 45 is
// within that limit, but above the 34 that the text alone would allow.
func TestLostOpen_ReasoningBytesKeepAnswerUnderTheOutputTokenLimit(t *testing.T) {
	text := strings.Repeat("t", 30)
	logs, resp, err := runOutputHeuristicCase(t, text, strings.Repeat("r", 60), "stop", usageMap(5, 45))
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, text, "stop", 5, 45, 50, nil)
	assertNoOutputMismatchLine(t, logs)
}

func TestLostOpen_RepeatedIDAndNameContinueTheOpenCall(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pieces []string
	}{
		{"while the arguments are incomplete", []string{`{"q":`, `"one`, `"}`}},
		{"after the arguments are complete", []string{`{"q":"one"}`, ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunks := make([]map[string]any, 0, len(tc.pieces)+2)
			for _, piece := range tc.pieces {
				chunks = append(chunks, toolCallChunk(0, "call_one", "lookup", piece))
			}
			chunks = append(chunks, finishChunk("tool_calls"), usageChunk(usageMap(5, 9)))
			server := sseServer(t, buildSSE(t, chunks...))
			read := captureLostOpenInfo(t)

			resp, err := callOpenAIChatStream(t, server.URL)
			require.NoError(t, err)
			assertOrdinaryAnswer(t, resp, "", "tool_calls", 5, 9, 14, []moreExpectedCall{
				{ID: "call_one", Name: "lookup", Arguments: map[string]any{"q": "one"}},
			})
			logs, infos := read()
			require.Empty(t, infos, "no identifier changed, so no Info line; log:\n%s", logs.raw)
			assertNoWarnings(t, logs)
		})
	}
}

// Calls come out sorted by index, and in order of arrival within one index.
func TestLostOpen_SeveralSuccessfulCallsKeepIDsOrderAndUsageWithoutWarning(t *testing.T) {
	zero, one := moreIntPtr(0), moreIntPtr(1)
	body := buildSSE(t,
		moreToolDelta(one, "call_three", "third_tool", `{"c":3}`),
		moreToolDelta(zero, "call_one", "first_tool", `{"a":`),
		moreToolDelta(zero, "", "", `1}`),
		moreToolDelta(zero, "call_two", "second_tool", `{"b":2}`),
		finishChunk("tool_calls"),
		usageChunk(usageMap(8, 13)),
	)
	server := sseServer(t, body)
	readLogs := captureLogs(t)

	resp, err := callOpenAIChatStream(t, server.URL)
	require.NoError(t, err)
	assertOrdinaryAnswer(t, resp, "", "tool_calls", 8, 13, 21, []moreExpectedCall{
		{ID: "call_one", Name: "first_tool", Arguments: map[string]any{"a": float64(1)}},
		{ID: "call_two", Name: "second_tool", Arguments: map[string]any{"b": float64(2)}},
		{ID: "call_three", Name: "third_tool", Arguments: map[string]any{"c": float64(3)}},
	})
	assertNoWarnings(t, readLogs())
}
