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

// requireSchemaFailure asserts the one outcome of the stop reason: an error
// that names it and keeps the billed usage, and no response whose tool calls
// could run.
func requireSchemaFailure(t *testing.T, resp *LLMResponse, err error) {
	t.Helper()
	require.Nil(t, resp, "the response must be discarded with its tool calls")
	var streamErr *common.StreamProviderError
	require.True(t, errors.As(err, &streamErr), "err = %v", err)
	assert.Equal(t, "schema_enforcement_failed", streamErr.Code)
	assert.Contains(t, streamErr.Message, "none of its tool calls ran")
	require.NotNil(t, streamErr.Usage, "the failed response is billed")
	assert.Equal(t, 9, streamErr.Usage.PromptTokens)
	assert.Equal(t, 7, streamErr.Usage.CompletionTokens)
}

func TestSchemaEnforcementFailed_ChatDiscardsTheResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-6",
			"content":[{"type":"tool_use","id":"toolu_1","name":"answer_request","input":{"text":"x"}}],
			"stop_reason":"schema_enforcement_failed","stop_details":null,"usage":{"input_tokens":9,"output_tokens":7}}`))
	}))
	t.Cleanup(srv.Close)
	resp, err := NewProviderWithBaseURL("test-token", srv.URL).Chat(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, bindingTools(), "claude-opus-5-6", map[string]any{"max_tokens": 256})
	requireSchemaFailure(t, resp, err)
	assert.Contains(t, err.Error(), "tools: answer_request")
}

func TestSchemaEnforcementFailed_StreamDiscardsTheResponse(t *testing.T) {
	const (
		toolStart = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"answer_request\",\"input\":{}}}\n\n"
		blockStop = "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"
		end       = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"schema_enforcement_failed\"},\"usage\":{\"output_tokens\":7}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	)
	args := func(partial string) string {
		return "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"" + partial + "\"}}\n\n"
	}
	for name, events := range map[string][]string{
		"complete tool call stays":           {toolStart, args(`{\"text\":\"x\"}`), blockStop},
		"tool call cut short and left open":  {toolStart, args(`{\"text\":`)},
		"no content":                         {},
		"text shown before the check failed": {evBlockStart, evTextDelta, blockStop},
	} {
		t.Run(name, func(t *testing.T) {
			p := anthropicScriptedStream(t, append(append([]string{evMessageStart}, events...), end)...)
			resp, err := p.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}},
				bindingTools(), "claude-opus-5-6", map[string]any{"max_tokens": 256}, nil, nil)
			requireSchemaFailure(t, resp, err)
		})
	}
}
