package browser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// breakSteps puts a folder in the place of steps.md, so that it can't be saved again.
func breakSteps(t *testing.T, rec *recording) {
	t.Helper()
	list := filepath.Join(rec.place, recordingSteps)
	require.NoError(t, os.Remove(list))
	require.NoError(t, os.Mkdir(list, 0o755))
}

// notesOf are the texts that the agent reads about its recordings with its next result.
func notesOf(ctx context.Context, scope turnScope) []string {
	notes := recordingNotes(ctx, scope)
	texts := make([]string, 0, len(notes))
	for _, note := range notes {
		texts = append(texts, fmt.Sprint(note.value))
	}
	return texts
}

// The turn ends, and the list can't be saved: the agent hears it once, with its next
// result, also when it starts another recording first.
func TestRecordingEnd_WhatTheTurnEndCouldNotSaveIsTold(t *testing.T) {
	for _, again := range []bool{false, true} {
		t.Run(fmt.Sprintf("another recording first %t", again), func(t *testing.T) {
			m, scope, ctx, h := recordingAuditFixture(t)
			rec, refusal := startRecording(ctx, scope, h.log, false)
			require.Nil(t, refusal)
			breakSteps(t, rec)
			m.EndTurn("turn-1")

			next := tools.WithTurnID(auditToolCtx("recorder"), "turn-2")
			if again {
				_, refusal = startRecording(next, scope, h.log, false)
				require.Nil(t, refusal)
			}
			told := notesOf(next, scope)
			require.Len(t, told, 1)
			require.Contains(t, told[0], "part of it is missing")
			require.Contains(t, told[0], "failed to save")
			require.Contains(t, told[0], rec.place)
			require.Empty(t, notesOf(next, scope), "told once")
		})
	}
}

func TestRecordingEnd_TheTurnEndReportsTheFailure(t *testing.T) {
	m, scope, ctx, h := recordingAuditFixture(t)
	rec, refusal := startRecording(ctx, scope, h.log, false)
	require.Nil(t, refusal)
	breakSteps(t, rec)
	m.turnEnds.mu.Lock()
	var steps []*turnEndStep
	for _, step := range m.turnEnds.byTurn["turn-1"] {
		if step.what == "recording" {
			steps = append(steps, step)
		}
	}
	m.turnEnds.mu.Unlock()
	require.Len(t, steps, 1)
	require.ErrorContains(t, steps[0].run(context.Background(), context.Background()), rec.folder)
}

// It reached a limit, and its last list can't be saved: the note says both.
func TestRecordingEnd_ALimitNamesWhatIsMissing(t *testing.T) {
	_, scope, ctx, h := recordingAuditFixture(t)
	rec, refusal := startRecording(ctx, scope, h.log, false)
	require.Nil(t, refusal)
	breakSteps(t, rec)
	rec.reached("3 pictures")
	told := notesOf(ctx, scope)
	require.Len(t, told, 1)
	require.True(t, strings.HasPrefix(told[0], "the recording stopped: 3 pictures reached. It is kept in "+rec.place), told[0])
	require.Contains(t, told[0], "failed to save")
}

func TestRecordingEnd_ACompleteOneIsNotMentioned(t *testing.T) {
	m, scope, ctx, h := recordingAuditFixture(t)
	_, refusal := startRecording(ctx, scope, h.log, false)
	require.Nil(t, refusal)
	m.EndTurn("turn-1")
	require.Empty(t, notesOf(ctx, scope))
}
