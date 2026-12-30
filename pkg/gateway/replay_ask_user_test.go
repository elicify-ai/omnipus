// replay_ask_user_test.go — askuserquestion-tool-spec v3 §0.6 cold-reload
// reconstruction: a session whose AskUserQuestion set resolved replays the
// COLLAPSED record (an ask_user_question frame rebuilt from the terminal
// PendingAskJSON record), and the §0.2 resume message never renders as a raw
// JSON user bubble (the card frame IS its render — presentation rule).
//
// Against the pre-fix behavior these tests fail: replay emitted the resume
// message as a raw replay_message and no ask_user_question frame at all.

package gateway

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// terminalAskFixture builds a terminal (answered) PendingSet like the one
// Registry.persistTerminal writes on submission.
func terminalAskFixture() *askuser.PendingSet {
	return &askuser.PendingSet{
		CardID:              "ask_replay_1",
		TranscriptSessionID: "session_test",
		AgentID:             "mia",
		Channel:             "webchat",
		ChatID:              "chat-1",
		CreatedAt:           time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC),
		Status:              askuser.StatusAnswered,
		Questions: []askuser.Question{{
			Header:   "Scope",
			Question: "Which scope?",
			Options:  []askuser.Option{{Label: "Backend"}, {Label: "Full stack"}},
		}},
		Answers: []askuser.Answer{{
			Header:       "Scope",
			QuestionText: "Which scope?",
			Selected:     []string{"Backend"},
		}},
	}
}

// runReplayWithAsk mirrors runReplay but passes a terminal AskUserQuestion
// record into streamReplay.
func runReplayWithAsk(t *testing.T, entries []session.TranscriptEntry, terminalAsk *askuser.PendingSet) []replayFrameDecoder {
	t.Helper()
	sink := &sliceSink{}
	rs := computeReplayStats(entries)
	_, err := streamReplay(context.Background(), "session_test", entries, rs, sink.emit, nil, nil, terminalAsk, nil)
	require.NoError(t, err)
	return sink.all()
}

// askReplayEntries builds the canonical resolved-card transcript: the user
// asks, the agent parks on AskUserQuestion (park-time "pending" tool stub,
// C-R2-1), the §0.2 resume message starts the resume turn, and the agent
// continues.
func askReplayEntries(t *testing.T, terminal *askuser.PendingSet) []session.TranscriptEntry {
	t.Helper()
	resumeText, err := askuser.ResumeMessage(terminal)
	require.NoError(t, err)
	return []session.TranscriptEntry{
		userEntry("please deploy the feature"),
		assistantEntry("Let me confirm the scope first.", "mia",
			toolCall("tc-ask-1", "AskUserQuestion", "success", 5,
				map[string]any{"questions": []any{}},
				map[string]any{"status": "pending", "card_id": terminal.CardID, "question_count": float64(1)})),
		userEntry(resumeText),
		assistantEntry("Proceeding with Backend.", "mia"),
	}
}

func TestReplay_TerminalAsk_CollapsedCardReplacesRawResumeBubble(t *testing.T) {
	terminal := terminalAskFixture()
	frames := runReplayWithAsk(t, askReplayEntries(t, terminal), terminal)

	askIdx, resultIdx, proceedIdx := -1, -1, -1
	askCount := 0
	for i, f := range frames {
		switch f.Type {
		case "ask_user_question":
			askCount++
			askIdx = i
			require.NotNil(t, f.Card, "ask_user_question frame must carry the card")
			assert.Equal(t, terminal.CardID, f.Card["card_id"])
			assert.Equal(t, "answered", f.Card["status"], "collapsed record renders the terminal status")
			answers, ok := f.Card["answers"].([]any)
			require.True(t, ok, "terminal card must carry the answers (§0.6: record is the render source)")
			require.Len(t, answers, 1)
		case "tool_call_result":
			if f.CallID == "tc-ask-1" {
				resultIdx = i
			}
		case "replay_message":
			assert.NotContains(t, f.Content, "Answers to your questions",
				"the §0.2 resume message must never replay as a raw JSON bubble")
			if f.Content == "Proceeding with Backend." {
				proceedIdx = i
			}
		}
	}
	assert.Equal(t, 1, askCount, "exactly one collapsed-card frame")
	require.GreaterOrEqual(t, resultIdx, 0, "park-time tool stub still replays")
	require.GreaterOrEqual(t, proceedIdx, 0)
	// The collapsed record lands where the resume happened: after the parked
	// tool pair, before the resume turn's assistant reply.
	assert.Greater(t, askIdx, resultIdx)
	assert.Less(t, askIdx, proceedIdx)
}

// A set cancelled via session Stop (CancelOnSessionStop) dispatches NO resume
// turn — there is no resume message in the transcript to anchor on. The
// terminal record must still reach the client: it is appended at the end of
// the stream, before the done frame.
func TestReplay_TerminalAsk_NoResumeMessage_CardAppendedAtEnd(t *testing.T) {
	terminal := terminalAskFixture()
	terminal.Status = askuser.StatusCancelled
	terminal.Answers = nil
	entries := []session.TranscriptEntry{
		userEntry("please deploy the feature"),
		assistantEntry("Let me confirm the scope first.", "mia",
			toolCall("tc-ask-1", "AskUserQuestion", "success", 5,
				map[string]any{"questions": []any{}},
				map[string]any{"status": "pending", "card_id": terminal.CardID, "question_count": float64(1)})),
	}
	frames := runReplayWithAsk(t, entries, terminal)

	askIdx := -1
	for i, f := range frames {
		if f.Type == "ask_user_question" {
			require.Equal(t, -1, askIdx, "exactly one collapsed-card frame")
			askIdx = i
			assert.Equal(t, "cancelled", f.Card["status"])
			assert.Nil(t, f.Card["answers"], "a cancelled record carries no answers")
		}
	}
	require.GreaterOrEqual(t, askIdx, 0, "terminal record with no resume anchor must still emit its card")
	require.Equal(t, "done", frames[len(frames)-1].Type)
	assert.Equal(t, len(frames)-2, askIdx, "appended at the end of the stream, before done")
}

// A resume message whose terminal record is gone (PendingAskJSON holds only
// the LATEST set — an older set's record is overwritten by the next
// CreatePending) is STILL suppressed: raw JSON must never render (§0.2), and
// the park-time tool stub remains as the historical trace.
func TestReplay_ResumeMessageWithoutRecord_SuppressedNeverRawJSON(t *testing.T) {
	terminal := terminalAskFixture()
	frames := runReplayWithAsk(t, askReplayEntries(t, terminal), nil)

	for _, f := range frames {
		assert.NotEqual(t, "ask_user_question", f.Type, "no record -> nothing to reconstruct")
		if f.Type == "replay_message" {
			assert.NotContains(t, f.Content, "Answers to your questions",
				"resume message must be suppressed even without a matching record")
		}
	}
}

// A still-PENDING record never replays: the live registry owns pending cards
// (session_state's pending_asks snapshot). streamReplay drops it defensively
// even if a caller passes one.
func TestReplay_PendingAskRecord_NotReplayed(t *testing.T) {
	pending := terminalAskFixture()
	pending.Status = askuser.StatusPending
	pending.Answers = nil
	entries := []session.TranscriptEntry{
		assistantEntry("Let me confirm the scope first.", "mia",
			toolCall("tc-ask-1", "AskUserQuestion", "success", 5,
				map[string]any{"questions": []any{}},
				map[string]any{"status": "pending", "card_id": pending.CardID, "question_count": float64(1)})),
	}
	for _, f := range runReplayWithAsk(t, entries, pending) {
		assert.NotEqual(t, "ask_user_question", f.Type)
	}
}

// loadTerminalAskRecord reads the record handleAttachSession hands to
// streamReplay: terminal records load, pending/corrupt/absent return nil.
func TestLoadTerminalAskRecord(t *testing.T) {
	store, err := session.NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	closeStoreAtCleanup(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "web", "mia")
	require.NoError(t, err)
	sid := meta.ID

	setMetaAsk := func(v string) {
		require.NoError(t, store.SetMeta(sid, session.MetaPatch{PendingAskJSON: &v}))
	}

	assert.Nil(t, loadTerminalAskRecord(nil, sid), "nil store")
	assert.Nil(t, loadTerminalAskRecord(store, sid), "no record yet")

	setMetaAsk(`{not json`)
	assert.Nil(t, loadTerminalAskRecord(store, sid), "corrupt record is skipped, not fatal")

	setMetaAsk(`{"card_id":"ask_p","transcript_session_id":"` + sid + `","status":"pending"}`)
	assert.Nil(t, loadTerminalAskRecord(store, sid), "pending record belongs to the live registry")

	setMetaAsk(`{"card_id":"ask_t","transcript_session_id":"` + sid + `","status":"answered","answers":[{"header":"Scope","question":"Which scope?","selected":["Backend"],"auto_default":false}]}`)
	got := loadTerminalAskRecord(store, sid)
	require.NotNil(t, got)
	assert.Equal(t, "ask_t", got.CardID)
	assert.Equal(t, askuser.StatusAnswered, got.Status)
	require.Len(t, got.Answers, 1)
	assert.True(t, strings.HasPrefix(got.Answers[0].QuestionText, "Which scope"))
}

// ─────────────────────────────────────────────────────────────────────────────
// #1229 — a PARKED AskUserQuestion call must not replay as Failed
// ─────────────────────────────────────────────────────────────────────────────

// parkedAskParams builds the AskUserQuestion arguments a parked turn stores:
// one question, two options.
func parkedAskParams() map[string]any {
	return map[string]any{
		"questions": []any{map[string]any{
			"header":   "Scope",
			"question": "Single or multiplayer?",
			"options": []any{
				map[string]any{"label": "Single", "description": "one player"},
				map[string]any{"label": "Multi", "description": "two players"},
			},
		}},
	}
}

// parkedAskResultStub is the park-time tool result stored beside the parked
// call: the card reference, status still pending — the card is NOT answered,
// so there is no terminal ask record to hand to streamReplay (terminalAsk nil,
// the reload/restart shape of #1229).
func parkedAskResultStub(cardID string) map[string]any {
	return map[string]any{"status": "pending", "card_id": cardID, "question_count": float64(1)}
}

// replayResultStatusesForCall returns the status carried by every
// tool_call_result frame replay emits for callID.
func replayResultStatusesForCall(t *testing.T, entries []session.TranscriptEntry, callID string) []string {
	t.Helper()
	frames, _ := runReplay(t, entries)
	var statuses []string
	for _, f := range frames {
		if f.Type == "tool_call_result" && f.CallID == callID {
			statuses = append(statuses, f.Status)
		}
	}
	return statuses
}

// TestReplay_ParkedAskUserQuestionCallIsNotFailed pins the #1229 contract:
// a person must never be told that a parked AskUserQuestion call failed.
//
// Oracle (CA ruling 06:26Z 16 Dec 2026 + contracts/components/schemas/
// ToolCallResultFrame.yaml): the wire result-frame status enum is exactly
// success|error|cancelled — none is truthful for a call that is WAITING for
// the person's answer. Replay must therefore WITHHOLD the result frame for a
// stored parked call whose card is still pending, exactly as it already does
// while a call is pending/running. The parked chip itself (tool_call_start)
// must still exist — the call happened; it just has no outcome yet.
//
// The defect #1229 records: a stored parked status falls through to the
// result builder, the only legal wire values force a clamp, and the person
// reloading (or after a restart) sees a red Failed chip for a card that is
// still waiting. Companion subtests pin the contracted terminal statuses so a
// fix cannot loosen them for real failures.
func TestReplay_ParkedAskUserQuestionCallIsNotFailed(t *testing.T) {
	t.Run("replay_withholds_result_frame_for_parked_call", func(t *testing.T) {
		tc := toolCall("ask-park-1", tools.AskUserQuestionToolName, "parked", 6,
			parkedAskParams(), parkedAskResultStub("ask_park_card"))
		entries := []session.TranscriptEntry{
			userEntry("please deploy the feature"),
			assistantEntry("Let me confirm the scope first.", "mia", tc),
		}
		frames, _ := runReplay(t, entries)

		starts, results := 0, 0
		for _, f := range frames {
			if f.CallID != "ask-park-1" {
				continue
			}
			switch f.Type {
			case "tool_call_start":
				starts++
			case "tool_call_result":
				results++
				t.Logf("forbidden result frame observed: status=%q result=%v", f.Status, f.Result)
			}
		}
		assert.Equal(t, 1, starts,
			"the parked chip must exist: exactly one tool_call_start for the parked AskUserQuestion call")
		assert.Equal(t, 0, results,
			"a parked AskUserQuestion call whose card is still pending must replay with NO tool_call_result frame: "+
				"the result-status enum (success|error|cancelled) has no truthful waiting value, and emitting any of them — "+
				"today error — shows the person a Failed chip for a card that is still waiting (#1229)")
	})

	t.Run("stored_error_still_replays_as_error", func(t *testing.T) {
		tc := toolCall("ask-err-1", tools.AskUserQuestionToolName, "error", 6,
			parkedAskParams(), nil)
		statuses := replayResultStatusesForCall(t, []session.TranscriptEntry{assistantEntry("", "mia", tc)}, "ask-err-1")
		require.Len(t, statuses, 1, "an errored call replays exactly one result frame")
		assert.Equal(t, "error", statuses[0],
			"a genuinely failed call must keep its error result — the #1229 fix must not withhold real failures")
	})

	t.Run("stored_success_still_replays_as_success", func(t *testing.T) {
		tc := toolCall("ask-ok-1", tools.AskUserQuestionToolName, "success", 6,
			parkedAskParams(), map[string]any{"answer": "Single"})
		statuses := replayResultStatusesForCall(t, []session.TranscriptEntry{assistantEntry("", "mia", tc)}, "ask-ok-1")
		require.Len(t, statuses, 1, "a succeeded call replays exactly one result frame")
		assert.Equal(t, "success", statuses[0], "a succeeded call keeps its success result")
	})

	t.Run("stored_cancelled_still_replays_as_cancelled", func(t *testing.T) {
		tc := toolCall("ask-cancel-1", tools.AskUserQuestionToolName, "cancelled", 6,
			parkedAskParams(), nil)
		statuses := replayResultStatusesForCall(t, []session.TranscriptEntry{assistantEntry("", "mia", tc)}, "ask-cancel-1")
		require.Len(t, statuses, 1, "a cancelled call replays exactly one result frame")
		assert.Equal(t, "cancelled", statuses[0], "a cancelled call keeps its cancelled result")
	})
}

// TestReplay_ParkedNonAskToolCallReplaysWithoutResultFrame pins the OPEN-4 gap
// of the #1229 check (check-grok-2026-12-16.md, mutant D): the withhold applies
// to EVERY flat tool call whose stored status is "parked", not only
// AskUserQuestion.
//
// Oracle (CA ruling 06:26Z 16 Dec 2026, restated in the CA-yes of 09:09Z):
// "the withhold applies to every flat call whose stored status is parked", and
// contracts/components/schemas/ToolCallResultFrame.yaml allows only
// success|error|cancelled, none of which is truthful for a call that has no
// outcome yet. So a parked call on any tool replays with exactly one
// tool_call_start and ZERO tool_call_result frames. Tool names are the real
// registered ones: "bash" (pkg/tools/shell.go ExecTool.Name) and "fetch_url"
// (pkg/tools/web.go). The expected counts come from the ruling, not from
// reading replay.go.
func TestReplay_ParkedNonAskToolCallReplaysWithoutResultFrame(t *testing.T) {
	for _, tool := range []string{"bash", "fetch_url"} {
		t.Run(tool, func(t *testing.T) {
			const callID = "parked-non-ask-1"
			tc := toolCall(callID, tool, "parked", 6,
				map[string]any{"note": "stored parked on a non-AskUserQuestion tool"}, nil)
			entries := []session.TranscriptEntry{
				userEntry("please run it"),
				assistantEntry("Working on it.", "mia", tc),
			}
			frames, _ := runReplay(t, entries)

			starts, results := 0, 0
			for _, f := range frames {
				if f.CallID != callID {
					continue
				}
				switch f.Type {
				case "tool_call_start":
					starts++
				case "tool_call_result":
					results++
					t.Logf("forbidden result frame observed: tool=%s status=%q result=%v", tool, f.Status, f.Result)
				}
			}
			assert.Equal(t, 1, starts,
				"a parked %s call keeps its chip: exactly one tool_call_start", tool)
			assert.Equal(t, 0, results,
				"a parked %s call must replay with NO tool_call_result frame (CA ruling: every flat call whose stored status is parked is withheld; the result enum success|error|cancelled has no waiting value)", tool)
		})
	}
}
