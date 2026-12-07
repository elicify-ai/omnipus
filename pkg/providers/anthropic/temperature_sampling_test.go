package anthropicprovider

// temperature_sampling_test.go — Claude 5.5 models reject temperature.
//
// Docs (fetched 2026-12-04):
// https://platform.claude.com/docs/en/build-with-claude/thinking
// "Sampling parameters": on Claude Fable 5.2 / Mythos 5.2 / Fable 5.1 /
// Mythos 5.1 / Fable 5 / Mythos 5 / Mythos Preview / Opus 5.5 / Opus 5 /
// Opus 4.8 / Opus 4.7 / Sonnet 5.5 / Sonnet 5 / Haiku 5.5, non-default
// temperature, top_p or top_k returns 400 on every request.
// https://platform.claude.com/docs/en/models/haiku-5-5/migration-guide
// "Remove sampling parameters": "On Claude Haiku 5.5, omit temperature,
// top_p, and top_k".
// The pinned SDK sends anthropic-version 2023-06-01, so Claude Sonnet 4.6
// still accepts temperature when thinking is off.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSamplingRejected_TemperatureOmittedFromRequestBody(t *testing.T) {
	user := []Message{{Role: "user", Content: "hello"}}

	t.Run("haiku-5-5 provider default drops a configured temperature", func(t *testing.T) {
		params, err := buildParams(user, nil, "claude-haiku-5-5", map[string]any{
			"reasoning_effort": "provider_default",
			"temperature":      0.7,
		})
		require.NoError(t, err)
		body := marshalParams(t, params)
		assert.NotContains(t, body, "temperature",
			"claude-haiku-5-5 rejects temperature; provider default must omit it")
	})

	t.Run("haiku-5-5 effort low follow-up without thinking blocks drops temperature", func(t *testing.T) {
		loop := []Message{
			{Role: "user", Content: "go"},
			{Role: "assistant", Content: "", ToolCalls: []ToolCall{{ID: "t1", Function: &FunctionCall{Name: "shell"}}}},
			{Role: "tool", Content: "done", ToolCallID: "t1"},
		}
		params, err := buildParams(loop, nil, "claude-haiku-5-5", map[string]any{
			"reasoning_effort": "low",
			"temperature":      0.7,
		})
		require.NoError(t, err)
		body := marshalParams(t, params)
		assert.NotContains(t, body, "temperature",
			"a follow-up in the tool loop must not send temperature after it was cleared")
		assert.NotContains(t, body, "thinking",
			"the continuation guard still withholds thinking when the tool call has no thinking blocks")
	})

	t.Run("sonnet-4-6 provider default keeps temperature", func(t *testing.T) {
		params, err := buildParams(user, nil, "claude-sonnet-4-6", map[string]any{
			"reasoning_effort": "provider_default",
			"temperature":      0.7,
		})
		require.NoError(t, err)
		body := marshalParams(t, params)
		temp, ok := body["temperature"].(float64)
		require.True(t, ok, "claude-sonnet-4-6 still accepts temperature when thinking is off")
		assert.Equal(t, 0.7, temp)
	})

	t.Run("dated and suffixed haiku-5-5 ids drop temperature", func(t *testing.T) {
		for _, model := range []string{"claude-haiku-5-5-20260101", "claude-haiku-5-5@20260101"} {
			t.Run(model, func(t *testing.T) {
				params, err := buildParams(user, nil, model, map[string]any{
					"reasoning_effort": "provider_default",
					"temperature":      0.2,
				})
				require.NoError(t, err)
				body := marshalParams(t, params)
				assert.NotContains(t, body, "temperature",
					"a dated or suffixed id of a rejecting model is treated the same")
			})
		}
	})

	t.Run("sonnet-4-6 effort low follow-up keeps temperature cleared", func(t *testing.T) {
		loop := []Message{
			{Role: "user", Content: "go"},
			{Role: "assistant", Content: "", ToolCalls: []ToolCall{{ID: "t1", Function: &FunctionCall{Name: "shell"}}}},
			{Role: "tool", Content: "done", ToolCallID: "t1"},
		}
		params, err := buildParams(loop, nil, "claude-sonnet-4-6", map[string]any{
			"reasoning_effort": "low",
			"temperature":      0.7,
		})
		require.NoError(t, err)
		body := marshalParams(t, params)
		assert.NotContains(t, body, "temperature",
			"thinking enabled for the turn keeps temperature cleared on the follow-up, even on a model that accepts temperature")
	})
}
