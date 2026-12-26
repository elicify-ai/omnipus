package anthropicprovider

// Claude Opus 5.6 and Claude Sonnet 5.6 (issue #2333).
//
// Docs (fetched 2026-12-25):
//   - Model ids claude-opus-5-6 and claude-sonnet-5-6:
//     https://platform.claude.com/docs/en/models/overview
//   - Both run the prefix check on replayed thinking, result "400 error":
//     https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks#outcomes
//   - Both run adaptive thinking when the request names none, and reject
//     "disabled": https://platform.claude.com/docs/en/build-with-claude/thinking/reference/configuration
//   - Both reject sampling settings (same page, "Sampling parameters").
//   - Stop reason schema_enforcement_failed: "Discard the response, and don't
//     run its tool calls", "retry a limited number of times"; a strict tool
//     call that does not match can leave its block open on a stream:
//     https://platform.claude.com/docs/en/build-with-claude/structured-outputs/troubleshooting#schema-enforcement-failed

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

var claude56Models = []string{"claude-opus-5-6", "claude-sonnet-5-6"}

// The second step of a tool turn replays the first step's thinking after the
// clock note changed. The fake answers 400 unless the request asks the API to
// drop what it cannot verify. An earlier turn's thinking is left out.
func TestClaude56_SecondStepAfterToolCallSucceeds(t *testing.T) {
	for _, model := range claude56Models {
		for _, stream := range []bool{false, true} {
			t.Run(model+map[bool]string{false: " chat", true: " stream"}[stream], func(t *testing.T) {
				p, fake := newBindingProvider(t, "anthropic", stream)
				stale := `{"type":"thinking","thinking":"","signature":"fake-sig-from-an-earlier-turn"}`
				turn := []Message{
					{Role: "system", Content: "You are the training designer."},
					{Role: "user", Content: "First request."},
					{Role: "assistant", Content: "Earlier answer.", ThinkingBlocks: []string{stale}},
					{Role: "user", Content: "Design the module."},
				}
				first, err := bindingCallModel(t, p, stream, model, append(slices.Clone(turn), clockNote(25)), nil)
				require.NoError(t, err, "step 1")
				assert.Zero(t, fake.last().thinkingCount, "the earlier turn's thinking is not sent again")
				require.Len(t, first.ThinkingBlocks, 1)
				require.Len(t, first.ToolCalls, 1)

				second := append(slices.Clone(turn), loopReplay(first)...)
				second = append(second, clockNote(26))
				_, err = bindingCallModel(t, p, stream, model, second, nil)
				require.NoError(t, err, "step 2")

				got := fake.last()
				assert.Equal(t, 1, got.thinkingCount, "this turn's thinking is replayed")
				assert.Equal(t, map[string]any{
					"type":          "adaptive",
					"block_binding": map[string]any{"prefix_mismatch_behavior": "drop_block"},
				}, got.thinking)
				assert.True(t, hasBeta(got.betas, bindingBeta), "betas = %v", got.betas)
			})
		}
	}
}

func TestClaude56_SamplingSettingsLeftOut(t *testing.T) {
	for _, model := range claude56Models {
		t.Run(model, func(t *testing.T) {
			// Named in the list itself, not covered only because the id
			// starts like claude-opus-5 or claude-sonnet-5.
			assert.Contains(t, samplingRejectedModels, model)
			for _, id := range []string{model, model + "-20261201"} {
				params, err := buildParams([]Message{{Role: "user", Content: "hello"}}, nil, id,
					map[string]any{"reasoning_effort": "provider_default", "temperature": 0.7})
				require.NoError(t, err)
				body := marshalParams(t, params)
				for _, field := range []string{"temperature", "top_p", "top_k"} {
					assert.NotContains(t, body, field, id)
				}
			}
		})
	}
}

const (
	// schemaFailureCache is the cached part of the fixtures' usage. With 9 input
	// and 7 output tokens the billed total is 9 + 20 + 5 + 7 = 41.
	schemaFailureCache = `"cache_read_input_tokens":20,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}`
	// privateArgument stands for private text in a tool call's arguments.
	privateArgument = "DUMMY_PRIVATE_ARGUMENT"
)

// requireSchemaFailure asserts the one outcome of the stop reason: an error
// that names it, keeps the whole billed usage and never shows a tool argument,
// and no response whose tool calls could run.
func requireSchemaFailure(t *testing.T, resp *LLMResponse, err error) {
	t.Helper()
	require.Nil(t, resp, "the response must be discarded with its tool calls")
	var streamErr *common.StreamProviderError
	require.True(t, errors.As(err, &streamErr), "err = %v", err)
	assert.Equal(t, "schema_enforcement_failed", streamErr.Code)
	assert.Contains(t, streamErr.Message, "none of its tool calls ran")
	assert.NotContains(t, err.Error(), privateArgument, "tool arguments are private")
	require.NotNil(t, streamErr.Usage, "the failed response is billed")
	assert.Equal(t, UsageInfo{
		PromptTokens: 9, CompletionTokens: 7, TotalTokens: 41,
		CacheReadTokens: 20, CacheWriteTokens: 5, CacheWrite5mTokens: 2, CacheWrite1hTokens: 3,
	}, *streamErr.Usage)
}

// Outside a stream the API leaves out the call that did not match, so a call
// still in the reply is an earlier one: the error must not name it.
func TestSchemaEnforcementFailed_ChatDiscardsTheResponse(t *testing.T) {
	for name, content := range map[string]string{
		"earlier tool call stays": `{"type":"tool_use","id":"toolu_1","name":"answer_request","input":{"text":"` + privateArgument + `"}}`,
		"no content":              ``,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-6",
					"content":[` + content + `],
					"stop_reason":"schema_enforcement_failed","stop_details":null,"usage":{"input_tokens":9,"output_tokens":7,` + schemaFailureCache + `}}`))
			}))
			t.Cleanup(srv.Close)
			resp, err := NewProviderWithBaseURL("test-token", srv.URL).Chat(context.Background(),
				[]Message{{Role: "user", Content: "hi"}}, bindingTools(), "claude-opus-5-6", map[string]any{"max_tokens": 256})
			requireSchemaFailure(t, resp, err)
			assert.EqualError(t, err, "provider ended the response with an error (schema_enforcement_failed: "+
				"the reply did not match the required format; none of its tool calls ran and it is not added to the agent's conversation history, but text already shown can stay in the chat)")
		})
	}
}

func TestSchemaEnforcementFailed_StreamDiscardsTheResponse(t *testing.T) {
	const (
		start      = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude-opus-5-6\",\"stop_reason\":null,\"usage\":{\"input_tokens\":9,\"output_tokens\":0," + schemaFailureCache + "}}}\n\n"
		toolStart  = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"answer_request\",\"input\":{}}}\n\n"
		blockStop  = "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"
		stopReason = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"schema_enforcement_failed\"},\"usage\":{\"output_tokens\":7}}\n\n"
		end        = "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
		badIndex   = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":99,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"
	)
	args := func(partial string) string {
		return "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"" + partial + "\"}}\n\n"
	}
	for name, tc := range map[string]struct {
		events    []string
		keepsText string // the original read error the message must keep
	}{
		"complete tool call stays":           {[]string{toolStart, args(`{\"text\":\"` + privateArgument + `\"}`), blockStop, stopReason, end}, ""},
		"tool call cut short and left open":  {[]string{toolStart, args(`{\"text\":\"` + privateArgument), stopReason, end}, "error converting accumulated message to JSON"},
		"no content":                         {[]string{stopReason, end}, ""},
		"text shown before the check failed": {[]string{evBlockStart, evTextDelta, blockStop, stopReason, end}, ""},
		"unrelated read error afterwards":    {[]string{stopReason, badIndex, end}, "content block at index 99"},
	} {
		t.Run(name, func(t *testing.T) {
			p := anthropicScriptedStream(t, append([]string{start}, tc.events...)...)
			resp, err := p.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}},
				bindingTools(), "claude-opus-5-6", map[string]any{"max_tokens": 256}, nil, nil)
			requireSchemaFailure(t, resp, err)
			assert.NotContains(t, err.Error(), "answer_request", "a call in the reply is not named as the cause")
			if tc.keepsText == "" {
				assert.NotContains(t, err.Error(), "reading the reply also failed")
			} else {
				assert.Contains(t, err.Error(), tc.keepsText)
			}
		})
	}
}

// The same broken event after an ordinary stop is a plain read error: only the
// stop reason itself makes a reply a schema failure.
func TestSchemaEnforcementFailed_NotAfterAnOrdinaryStop(t *testing.T) {
	const (
		ordinaryStop = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":7}}\n\n"
		badIndex     = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":99,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"
	)
	resp, err := anthropicScriptedStream(t, evMessageStart, ordinaryStop, badIndex).ChatStream(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, nil, "claude-opus-5-6", map[string]any{"max_tokens": 256}, nil, nil)
	require.Nil(t, resp)
	require.ErrorContains(t, err, "content block at index 99")
	assert.NotContains(t, err.Error(), "schema_enforcement_failed")
	var streamErr *common.StreamProviderError
	require.True(t, errors.As(err, &streamErr), "err = %v", err)
	assert.NotEqual(t, "schema_enforcement_failed", streamErr.Code)
	require.NotNil(t, streamErr.Usage)
	assert.Equal(t, UsageInfo{PromptTokens: 9, CompletionTokens: 7, TotalTokens: 16}, *streamErr.Usage)
}
