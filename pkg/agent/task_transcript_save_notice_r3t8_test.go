// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T8 (be-report.md Round 3; the Mac review's SFH-2, fixed by 254b5d600):
// an external-CLI task run with a LATCHED transcript-save failure announces
// the failure ONCE — one classified error row is saved (the notice's durable
// half) — and the task result stays a success (the save failure never fails
// the run, ruling R1-d).
//
// Oracle: the be-report R3-T8 row and the fix's ruling, never this code.
// The arrange drives the real task path and latches the save failure the way
// a failing accounting flush latches it (turnState.setCallAccountingError —
// pkg/agent/prompt_cache_accounting.go), then completes the run. The
// announcement's once-only guarantee is externalSaveFailureAnnounced's CAS
// (external_live_view.go::announceExternalSaveFailure): one announcement =
// one row, so the row count IS the once-observation in this fixture; the
// chat-facing frame half is audience-gated (gateway wiring, covered by the
// #1895 helper tests) and is not this fixture's claim.
//
// Red proof: FAILS on 254b5d600^ (3a056d1ed removed the latch from the turn
// error WITHOUT announcing it — the notice never appears), PASSES on
// 9fc9e8118.
import (
	"errors"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

func TestR3T8_LatchedTranscriptSaveFailureIsAnnouncedOnceAndNeverFailsTheRun(t *testing.T) {
	al, tk, fr, turnKey, sessionID := runExternalTaskToActive(t)
	ts := al.getActiveTurnState(turnKey)
	require.NotNil(t, ts, "instrument: the run's turn is still active while the driver holds")

	// Latch a transcript-save failure the way a failing accounting flush
	// would during the run.
	ts.setCallAccountingError(errors.New("r3t8: disk full during the transcript flush"))

	require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindOutput, Output: &runner.OutputEvent{
		Text: "The R3T8 report is ready.\n[goal:evidence] the r3t8 report is ready\nTASK_STATUS: success",
	}}))
	require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindEnd}))
	fr.Cancel()

	final := waitTaskTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status,
		"R3-T8: the latched save failure never fails the run (ruling R1-d)")

	// The notice's durable half: exactly ONE classified error row for the
	// save failure is saved — the once-only announcement observed through
	// what it saves. The row's text is the contract's catalogue sentence for
	// code transcript_save_failed (LLMError.yaml x-user-messages, founder
	// approved 2026-11-18), the whole catalogue sentence.
	entries, err := al.GetSessionStore().ReadTranscript(sessionID)
	require.NoError(t, err)
	wantSaveNotice := UserMessageForCode(CodeTranscriptSaveFailed)
	require.NotEmpty(t, wantSaveNotice, "R3-T8 instrument: transcript_save_failed has a catalogue sentence")
	rows := 0
	for _, e := range entries {
		if e.Type == session.EntryTypeSystem && e.Status == "error" &&
			strings.Contains(e.Content, wantSaveNotice) {
			rows++
		}
	}
	require.Equal(t, 1, rows,
		"R3-T8: the latched save failure is announced ONCE — exactly one classified error row (got %d)", rows)
}
