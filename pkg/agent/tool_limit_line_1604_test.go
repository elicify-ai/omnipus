package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #1604 TASK-T A1–A5; notifications spec §11.1 LK-7 and §11.2.
const (
	toolLimitExecText1604 = "Tool call rate limited (exec)"
	toolLimitRule1604     = "internal_tool_quota_1604"
)

func denyRateLimit1604(al *AgentLoop, ts *turnState, resource, rule, tool string) {
	al.recordRateLimitDenial(ts, resource, RateLimitPayload{
		Scope: "agent", Resource: resource, PolicyRule: rule, RetryAfterSeconds: 30,
		AgentID: ts.agentID, ChatID: "rate-limit-chat", SessionID: ts.transcriptSessionID, Tool: tool,
	}, nil)
}

func readRateLimitTranscript1604(t *testing.T, store *session.UnifiedStore, sid string) []session.TranscriptEntry {
	t.Helper()
	reopened, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err, "reopen the saved transcript")
	t.Cleanup(func() { assert.NoError(t, reopened.Close()) })
	entries, err := reopened.ReadTranscript(sid)
	require.NoError(t, err, "read the chat transcript")
	return entries
}

func requireToolLimitLines1604(t *testing.T, store *session.UnifiedStore, sid string, texts ...string) {
	t.Helper()
	entries := readRateLimitTranscript1604(t, store, sid)
	require.Len(t, entries, len(texts), "exact transcript count, including any unexpected error entries")
	ids := make(map[string]bool)
	for i, e := range entries {
		assert.Equal(t, session.EntryTypeSystem, e.Type, "entry %d type", i)
		assert.Equal(t, "system_line", e.SystemSubtype, "entry %d subtype", i)
		assert.Equal(t, texts[i], e.Content, "entry %d saved sentence", i)
		assert.Empty(t, e.ErrorCode, "entry %d must not carry an error code", i)
		assert.NotEqual(t, "error", e.Status, "entry %d must not end the reply as an error", i)
		require.NotNil(t, e.SystemLine, "entry %d structured warning", i)
		assert.Equal(t, "warning", e.SystemLine.LineType, "entry %d line type", i)
		assert.Equal(t, "normal", e.SystemLine.MinLevel, "entry %d detail level", i)
		assert.Equal(t, texts[i], e.SystemLine.Text, "entry %d structured sentence", i)
		assert.True(t, strings.HasPrefix(e.SystemLine.LineId, "tool-limit:"), "entry %d line id: %q", i, e.SystemLine.LineId)
		assert.Equal(t, e.SystemLine.LineId, e.ID, "entry %d identity for history", i)
		assert.False(t, ids[e.ID], "entry %d must have a distinct id: %q", i, e.ID)
		ids[e.ID] = true

		encoded, err := json.Marshal(e)
		require.NoError(t, err, "encode the entire saved entry for the leakage check")
		saved := strings.ToLower(string(encoded))
		for _, forbidden := range []string{`"error_code"`, toolLimitRule1604, "test-agent", "rate limit:", "retry after", "model provider"} {
			assert.NotContains(t, saved, forbidden, "entry %d must not persist %q", i, forbidden)
		}
	}
}

func TestToolLimitLine1604(t *testing.T) {
	t.Run("one neutral warning is saved", func(t *testing.T) {
		al, ts := newTestAgentLoopForRateLimit(t)
		store, sid := newRateLimitTranscript(t, ts)
		denyRateLimit1604(al, ts, "tool_call", toolLimitRule1604, "exec")
		requireToolLimitLines1604(t, store, sid, toolLimitExecText1604)
	})

	t.Run("only the rate limit event goes live", func(t *testing.T) {
		al, ts := newTestAgentLoopForRateLimit(t)
		_, sid := newRateLimitTranscript(t, ts)
		var events []Event
		al.SetEventSyncTap(func(event Event) {
			switch event.Kind {
			case EventKindRateLimit, EventKindSystemLine, EventKindError:
				events = append(events, event)
			}
		})
		t.Cleanup(func() { al.SetEventSyncTap(nil) })
		denyRateLimit1604(al, ts, "tool_call", toolLimitRule1604, "exec")
		require.Len(t, events, 1, "one live notice, no additional system_line or error: %+v", events)
		require.Equal(t, EventKindRateLimit, events[0].Kind, "the only live notice is rate_limit")
		payload, ok := events[0].Payload.(RateLimitPayload)
		require.True(t, ok, "live rate_limit payload type: %T", events[0].Payload)
		assert.Equal(t, "tool_call", payload.Resource, "live notice resource")
		assert.Equal(t, "exec", payload.Tool, "live notice tool name")
		assert.Equal(t, sid, payload.SessionID, "live notice routes to the saved chat")
	})

	t.Run("deduplication is scoped to one tool in one turn", func(t *testing.T) {
		al, first := newTestAgentLoopForRateLimit(t)
		store, sid := newRateLimitTranscript(t, first)
		for range 3 {
			denyRateLimit1604(al, first, "tool_call", toolLimitRule1604, "exec")
		}
		requireToolLimitLines1604(t, store, sid, toolLimitExecText1604)
		denyRateLimit1604(al, first, "tool_call", toolLimitRule1604, "read_file")
		requireToolLimitLines1604(t, store, sid, toolLimitExecText1604, "Tool call rate limited (read_file)")

		second := &turnState{
			agent: first.agent, agentID: first.agentID, turnID: "second-tool-limit-turn",
			transcriptStore: store, transcriptSessionID: sid,
		}
		denyRateLimit1604(al, second, "tool_call", toolLimitRule1604, "exec")
		requireToolLimitLines1604(t, store, sid, toolLimitExecText1604, "Tool call rate limited (read_file)", toolLimitExecText1604)
	})

	t.Run("abandoned turn cannot save a late warning", func(t *testing.T) {
		al, ts := newTestAgentLoopForRateLimit(t)
		store, sid := newRateLimitTranscript(t, ts)
		ts.MarkAbandoned()
		requireToolLimitLines1604(t, store, sid)
		denyRateLimit1604(al, ts, "tool_call", toolLimitRule1604, "exec")
		requireToolLimitLines1604(t, store, sid)

		// Use the very same transcript for a non-abandoned turn to prove it is writable.
		control := &turnState{
			agent: ts.agent, agentID: ts.agentID, turnID: "accepted-tool-limit-turn",
			transcriptStore: store, transcriptSessionID: sid,
		}
		denyRateLimit1604(al, control, "tool_call", toolLimitRule1604, "exec")
		requireToolLimitLines1604(t, store, sid, toolLimitExecText1604)
	})

	t.Run("an unnamed tool has no parentheses or placeholder", func(t *testing.T) {
		al, ts := newTestAgentLoopForRateLimit(t)
		store, sid := newRateLimitTranscript(t, ts)
		denyRateLimit1604(al, ts, "tool_call", toolLimitRule1604, "")
		requireToolLimitLines1604(t, store, sid, "Tool call rate limited")
	})

	t.Run("a model request denial still saves just one error", func(t *testing.T) {
		al, ts := newTestAgentLoopForRateLimit(t)
		store, sid := newRateLimitTranscript(t, ts)
		denyRateLimit1604(al, ts, "llm_call", "agent_max_llm_per_hour", "")
		entries := readRateLimitTranscript1604(t, store, sid)
		require.Len(t, entries, 1, "only the model-request error is saved")
		assert.Equal(t, session.EntryTypeSystem, entries[0].Type, "saved error type")
		assert.Equal(t, "error", entries[0].Status, "model request denial ends as an error")
		assert.Equal(t, "agent_request_limit", entries[0].ErrorCode, "model request denial code")
		assert.NotEqual(t, "system_line", entries[0].SystemSubtype, "no saved warning subtype")
		assert.Nil(t, entries[0].SystemLine, "no saved warning payload")
	})
}
