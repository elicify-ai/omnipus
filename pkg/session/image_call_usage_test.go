package session

import (
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/stretchr/testify/require"
)

// T-48 / FR-42: rebuild the usage report after a full close and open,
// including a picture-only model and the model with 900 ordinary chat tokens.
func TestLaneB22310ImageCallUsageSurvivesReopeningInEveryGrouping(t *testing.T) {
	const mixedModel, picturesOnly, provider = "picture-mixed", "picture-only", "openrouter"
	root := t.TempDir()
	var firstID, secondID string
	if !t.Run("write_and_close", func(t *testing.T) {
		s, err := NewUnifiedStore(root)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, s.Close()) })
		first, err := s.NewSession(SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		second, err := s.NewSession(SessionTypeChat, "webchat", "jim")
		require.NoError(t, err)
		firstID, secondID = first.ID, second.ID
		require.NoError(t, s.AppendTranscriptStrict(firstID, TranscriptEntry{ID: "chat-900", Role: "assistant",
			Content: "ordinary chat", AgentID: "mia", Model: mixedModel, ProviderID: "chat-provider",
			PromptTokens: 400, CompletionTokens: 500, Tokens: 900, Timestamp: time.Now().UTC()}))
		for _, call := range []struct {
			sid, agent, model string
			usage             images.Usage
		}{
			{firstID, "mia", mixedModel, images.Usage{}},
			{firstID, "mia", mixedModel, images.Usage{Input: imageCallNum(10), Output: imageCallNum(20), Total: imageCallNum(25)}},
			{firstID, "mia", picturesOnly, images.Usage{}},
			{secondID, "jim", picturesOnly, images.Usage{}},
		} {
			write := imageCallRecorderForTest(t, s, call.agent, provider, call.model, call.usage)
			require.NoError(t, write(t.Context(), call.sid))
		}
	}) {
		return
	}
	s, err := NewUnifiedStore(root)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	metas, err := s.ListSessions()
	require.NoError(t, err)
	require.Len(t, metas, 2)
	type counts struct{ in, out, total, pictures int }
	both := counts{410, 520, 925, 4}
	for _, tc := range []struct {
		dimension UsageDimension
		rows      map[string]counts
	}{
		{UsageDimensionModel, map[string]counts{mixedModel: {410, 520, 925, 2}, picturesOnly: {0, 0, 0, 2}}},
		{UsageDimensionAgent, map[string]counts{"mia": {410, 520, 925, 3}, "jim": {0, 0, 0, 1}}},
		{UsageDimensionSession, map[string]counts{firstID: {410, 520, 925, 3}, secondID: {0, 0, 0, 1}}},
	} {
		t.Run(string(tc.dimension), func(t *testing.T) {
			report := AggregateUsage(metas, UsageOptions{Dimension: tc.dimension, Period: UsagePeriodAll, Now: time.Now().UTC()})
			assertCell := func(cell UsageBucket, want counts) {
				t.Helper()
				require.Equal(t, []int{want.in, want.out, want.total}, []int{cell.In, cell.Out, cell.Total})
				imageCallPictures(t, cell, want.pictures)
			}
			assertCell(report.Total, both)
			require.Len(t, report.Buckets, len(tc.rows))
			seen := make(map[string]bool)
			for _, cell := range report.Buckets {
				want, ok := tc.rows[cell.Key]
				require.True(t, ok, "unexpected bucket %q", cell.Key)
				require.False(t, seen[cell.Key], "duplicate bucket %q", cell.Key)
				seen[cell.Key] = true
				assertCell(cell, want)
			}
			require.Len(t, report.ByProvider, 2)
			assertCell(report.ByProvider[provider], counts{10, 20, 25, 0})
			assertCell(report.ByProvider["chat-provider"], counts{400, 500, 900, 0})
		})
	}
}
