//go:build goolm && stdjson

package agent

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

func TestWindowReliefShortResults2501(t *testing.T) {
	const (
		oldID    = "short-old"
		newID    = "short-new"
		longID   = "long-neighbor"
		oldError = "Error: folder not found."
		newError = "Error: nothing to read."
	)
	for _, tc := range []struct {
		name       string
		force, mix bool
	}{
		{"before-send/mixed", false, true},
		{"before-send/short-only", false, false},
		{"after-refusal/mixed", true, true},
		{"after-refusal/short-only", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			al, agent := midTurnFixture(t, 40_000, 0)
			const key = "agent:mia:short-results-2501"
			ctx := t.Context()
			control := providers.Message{Role: "user", Content: "Keep the answers from both tool steps."}
			calls := []providers.ToolCall{toolCallFor(newID, "new")}
			if tc.mix {
				calls = append(calls, toolCallFor(longID, "long"))
			}
			messages := []providers.Message{
				control,
				{Role: "assistant", ToolCalls: []providers.ToolCall{toolCallFor(oldID, "old")}},
				{Role: "tool", ToolCallID: oldID, Content: oldError},
				{Role: "assistant", ToolCalls: calls},
				{Role: "tool", ToolCallID: newID, Content: newError},
			}
			budget := agentContextBudget(agent)
			longBody := proseOfTokens(budget / 2)
			if tc.mix {
				messages = append(messages, providers.Message{Role: "tool", ToolCallID: longID, Content: longBody})
			}
			live, ts := seedMidTurn(t, agent, key, messages)
			ts.protectWindowControls([]providers.Message{control}) // Exercise in-place relief, not whole-step eviction.
			if !tc.force {
				// Immutable request-only instructions make even the short-only case overflow.
				live = append(live, providers.Message{Role: "system", Content: proseOfTokens(budget * 6 / 5)})
				require.Greater(t, requestTokens(live, nil), budget)
			}
			store := plainHistoryStore(t, agent)
			before, err := store.WindowView(ctx, key)
			require.NoError(t, err)
			out, changed, err := al.checkpointWindow(ctx, ts, live, nil, tc.force)
			require.NoError(t, err)
			results := msgsByToolCallID(out)
			assert.Equal(t, oldError, results[oldID].Content, "older error must survive exactly")
			assert.Equal(t, newError, results[newID].Content, "newest error must survive exactly")
			assert.Equal(t, tc.mix, changed, "only the long neighbor can make progress")
			after, err := store.WindowView(ctx, key)
			require.NoError(t, err)
			if !tc.mix {
				assert.Equal(t, live, out, "short-only cleanup must terminate without changing the request")
				assert.Equal(t, before.State, after.State, "no refused replacement should be committed")
				return
			}
			assert.Less(t, len(results[longID].Content), len(longBody), "the long neighbor must actually shrink")
			assert.Contains(t, results[longID].Content, `"error":"tool_result_recall_mark"`, "shortening must leave the archive address")
			for _, projectionKey := range []memory.ProjectionKey{{ToolCallID: oldID, ArchiveLine: 2}, {ToolCallID: newID, ArchiveLine: 4}} {
				assert.NotContains(t, after.State.Projection.Entries, projectionKey)
			}
		})
	}
}

func TestWindowReliefEqualLengthReplacement2501(t *testing.T) {
	al, agent := midTurnFixture(t, 40_000, 0)
	const key, id = "agent:mia:equal-result-2501", "equal-old"
	// The mark includes the source length as a decimal number. Calibrate only
	// the input width, keeping the number in the same three-digit band.
	mark, err := buildRecallMark("emptied", "big_tool", id, 2, strings.Repeat("x", 100), 2)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(mark), 100)
	require.Less(t, len(mark), 1000)
	original := strings.Repeat("x", len(mark))
	live, ts := seedMidTurn(t, agent, key, []providers.Message{
		{Role: "user", Content: "Call the tool."},
		{Role: "assistant", ToolCalls: []providers.ToolCall{toolCallFor(id, "equal")}},
		{Role: "tool", ToolCallID: id, Content: original},
	})
	p, _, err := newWindowCheckpoint(t.Context(), ts, live, al.GetConfig().Context)
	require.NoError(t, err)
	replacement, err := projectSource(p.archive(), 2, 0, "big_tool", id)
	require.NoError(t, err)
	require.Len(t, replacement, len(original), "fixture must reach the equal-length boundary")
	changed, err := p.shortenResult(2, false)
	require.NoError(t, err)
	assert.False(t, changed, "equal bytes do not count as relief")
	assert.Equal(t, original, p.messages[2].Content)
	assert.Empty(t, p.state.Projection.Entries)
}
