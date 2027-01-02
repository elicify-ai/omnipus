// License: MIT
// Copyright (c) 2026 Omnipus contributors

package askuser

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cancelledPayload is written out here, not read from the code under test: it
// is the agreed text the agent must receive when a person cancels a question.
const cancelledPayload = `{"status":"cancelled","instruction":"The person cancelled this question. Do not do what you asked about, and do not pick an option for them. Ask what they want instead."}`

func deleteQuestion() Question {
	return Question{
		Header: "Which Delete", Question: "Which one should I delete?", Recommended: "Item A",
		Options: []Option{{Label: "Item A"}, {Label: "Item B"}},
	}
}

func resumePayloadText(t *testing.T, text, cardID string) string {
	t.Helper()
	prefix := "Answers to your questions (card_id=" + cardID + "): "
	require.True(t, strings.HasPrefix(text, prefix), "unexpected message form: %q", text)
	return strings.TrimPrefix(text, prefix)
}

// A person cancels a question whose recommended answer deletes something. The
// agent must be told, in the message itself, not to go ahead with it.
func TestCancelByUser_TellsAgentNotToActOrChoose(t *testing.T) {
	store := newTestStore(t)
	sid := newOwnerSession(t, store)
	resume := &fakeResume{}
	reg := NewRegistry(store, resume, Options{})
	t.Cleanup(reg.Quiesce)
	set := testSet(sid, deleteQuestion())
	require.NoError(t, reg.CreatePending(set))

	require.NoError(t, reg.CancelByUser(set.CardID, sid))

	require.Equal(t, 1, resume.count())
	text := resume.last(t).Text
	assert.Equal(t, cancelledPayload, resumePayloadText(t, text, set.CardID))

	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, text, entries[0].Content, "the saved message is the one the agent received")

	// The readers of this message still recognise it.
	id, ok := ParseResumeCardID(text)
	assert.True(t, ok)
	assert.Equal(t, set.CardID, id)
	parsed, ok, err := ParseResumeMessage(text)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, ResumeAnswers{CardID: set.CardID, Status: StatusCancelled}, parsed)
}

// One question already took its automatic choice, the other still waits. A
// cancel then discards both, and the agent gets the same sentence.
func TestCancelByUser_AfterPartialAutomaticChoice(t *testing.T) {
	store := newTestStore(t)
	sid := newOwnerSession(t, store)
	resume := &fakeResume{}
	audit := &fakeAudit{}
	reg := NewRegistry(store, resume, Options{DefaultSafeDelay: 20 * time.Millisecond, Audit: audit})
	t.Cleanup(reg.Quiesce)
	automatic := Question{
		Header: "Backup", Question: "Keep a copy?", Recommended: "Yes", DefaultSafe: true,
		Options: []Option{{Label: "Yes"}, {Label: "No"}},
	}
	set := testSet(sid, automatic, deleteQuestion())
	require.NoError(t, reg.CreatePending(set))
	waitFor(t, "the automatic choice", func() bool { return audit.count() == 1 })
	reg.Quiesce()

	require.NoError(t, reg.CancelByUser(set.CardID, sid))

	require.Equal(t, 1, resume.count())
	assert.Equal(t, cancelledPayload, resumePayloadText(t, resume.last(t).Text, set.CardID))
}

// Answers, given by a person or by the agreed automatic choice, stay exactly
// as they were: no instruction is added to them.
func TestResume_AnswersCarryNoInstruction(t *testing.T) {
	assertAnswered := func(t *testing.T, text, cardID string, automatic bool) {
		t.Helper()
		var payload map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(resumePayloadText(t, text, cardID)), &payload))
		require.Len(t, payload, 2, "only status and answers: %s", text)
		assert.JSONEq(t, `"answered"`, string(payload["status"]))
		var answers []Answer
		require.NoError(t, json.Unmarshal(payload["answers"], &answers))
		assert.Equal(t, []Answer{{
			Header: "Which Delete", QuestionText: "Which one should I delete?",
			Selected: []string{"Item A"}, AutoDefault: automatic,
		}}, answers)
	}

	t.Run("answered by a person", func(t *testing.T) {
		store := newTestStore(t)
		sid := newOwnerSession(t, store)
		resume := &fakeResume{}
		reg := NewRegistry(store, resume, Options{})
		t.Cleanup(reg.Quiesce)
		set := testSet(sid, deleteQuestion())
		require.NoError(t, reg.CreatePending(set))
		require.NoError(t, reg.Submit(set.CardID, sid, "", []SubmittedAnswer{{Header: "Which Delete", Selected: []string{"Item A"}}}))
		assertAnswered(t, resume.last(t).Text, set.CardID, false)
	})

	t.Run("automatic choice after the waiting time", func(t *testing.T) {
		store := newTestStore(t)
		sid := newOwnerSession(t, store)
		resume := &fakeResume{}
		reg := NewRegistry(store, resume, Options{DefaultSafeDelay: 20 * time.Millisecond})
		t.Cleanup(reg.Quiesce)
		question := deleteQuestion()
		question.DefaultSafe = true
		set := testSet(sid, question)
		require.NoError(t, reg.CreatePending(set))
		waitFor(t, "the automatic answer", func() bool { return resume.count() == 1 })
		assertAnswered(t, resume.last(t).Text, set.CardID, true)
	})
}
