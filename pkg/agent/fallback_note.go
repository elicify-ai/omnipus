// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// fallback_note.go — provider-messages spec §7.4 fallback note (D7, MAJ-010,
// MIN-102/MIN-103, C-17/C-18). On fallback success the agent emits one
// provider_fallback frame per fallback event and queues ONE transcript note
// per (session/answered pair). Notes are written at turn end AFTER the
// assistant answer entry (MIN-103/FB-2) — the queue is registered in
// runTurn's defer chain (loop.go) to run after finalizeStreamer.
package agent

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/google/uuid"
)

// fallbackNoteSuppressed counts every queueProviderFallbackNote call dropped
// because no transcript store/session is wired — without it a live fallback
// note (and its provider_fallback frame) vanishes with zero trace (gate
// finding F6). Mirrors turn_transcript.go::transcriptSuppressedErrors.
var fallbackNoteSuppressed atomic.Uint64

// fallbackNoteText — the §6 fallback-note sentence. Never "backup". When the
// failed attempt was a bad_model — the provider said the model was not found
// or not offered (founder decision 2026-10-24, Q70) — the sentence says so
// plainly, instead of the generic "was unavailable" that hides the
// misconfiguration. The D12 hint appears ONLY when unavailable_code is
// model_retired.
//
// Notifications spec §11.4 item 3 and S-107 (FR-051): when the first model's
// answer carried the provider's own words, the note quotes them, extracted
// and masked (§13.3, §15.1), before its closing period: `… was unavailable:
// "overloaded".` Without them the note is unchanged.
func fallbackNoteText(answeredModel, unavailableModel, unavailableCode string, attemptErr error) string {
	quote := ""
	if says := attemptProviderSays(attemptErr); says != "" {
		var b strings.Builder
		b.WriteString(`: "`)
		b.WriteString(says)
		b.WriteByte('"')
		quote = b.String()
	}
	if fallbackAttemptBadModel(attemptErr) {
		return fmt.Sprintf("Answered by the Fallback model (%s) because %s was not found or is not offered by its provider%s.", answeredModel, unavailableModel, quote)
	}
	text := fmt.Sprintf("Answered by the Fallback model (%s) because %s was unavailable%s.", answeredModel, unavailableModel, quote)
	if unavailableCode == string(CodeModelRetired) {
		text += " Pick a new model in the agent's settings."
	}
	return text
}

// fallbackAttemptBadModel reports whether the failed attempt the note is
// written for was classified bad_model. The chain's mark-and-move-on attempt
// record stores the classified *providers.FailoverError as the attempt's
// error, so the verdict is read off the type, never off message text.
func fallbackAttemptBadModel(attemptErr error) bool {
	if attemptErr == nil {
		return false
	}
	var fe *providers.FailoverError
	return errors.As(attemptErr, &fe) && fe.Reason == providers.FailoverBadModel
}

// fallbackCodeModelNotFound is the unavailable_code enum value for a bad_model
// hop (contract ProviderFallbackFrame.yaml, added by founder decision
// 2026-10-24, Q70): the provider reported the model as not found or not
// offered, and the hop fell back to the next candidate. No existing
// LLMErrorCode constant spells this value (CodeBadModel is "bad_model", the
// terminal error code — a different surface), so it is spelled here next to
// the enum it names.
const fallbackCodeModelNotFound = "model_not_found"

// fallbackUnavailableCode maps a failed primary attempt to the frame's
// unavailable_code enum {rate_limited, model_retired, model_not_found}
// (contract ProviderFallbackFrame.yaml). A bad_model attempt (Q70) reads
// model_not_found. model_retired is read off the attempt's own error chain (a
// *common.ProviderError with a 404 + retirement phrase — the user-side C-24
// detector); a cooldown-skip (C-18) and every other condition read
// rate_limited — unavailable_code's only consumer is the D12 hint gate, which
// still fires only for model_retired.
func fallbackUnavailableCode(attemptErr error) string {
	if fallbackAttemptBadModel(attemptErr) {
		return fallbackCodeModelNotFound
	}
	var pe *common.ProviderError
	if errors.As(attemptErr, &pe) && isModelRetiredBody(pe.Body, pe.Status) {
		return string(CodeModelRetired)
	}
	return string(CodeRateLimited)
}

// fallbackAttemptPair returns the note's pair facts from the chain's FIRST
// attempt record — the primary (first candidate) per MIN-103, whether it
// hard-failed or was cooldown-skipped (C-18).
func fallbackAttemptPair(attempts []providers.FallbackAttempt) (unavailableProvider, unavailableModel string, attemptErr error) {
	if len(attempts) == 0 {
		return "", "", nil
	}
	a := attempts[0]
	return a.Provider, a.Model, a.Error
}

// recoveredErrorCodeMax bounds the provider error code a recovered-rejection
// warning carries.
const recoveredErrorCodeMax = 64

// logRecoveredRejections keeps a rejection the fallback recovered from
// visible to the operator (review round 2, sfh-R2-3): the chat says only that
// the first model "was unavailable", and the turn succeeds, so without this a
// recurring request bug (a binding signature, an unsupported field, a bad tool
// schema) disappears behind a working fallback. One warning per rejected
// attempt, at the shipped level: failed provider and model, status,
// classification, turn id and the provider's own error code — never a body,
// thinking or a signature.
func (ts *turnState) logRecoveredRejections(fb *providers.FallbackResult) {
	if fb == nil {
		return
	}
	for _, a := range fb.Attempts {
		if a.Skipped || a.Reason != providers.FailoverFormat {
			continue
		}
		logger.WarnCF("agent", "provider rejected the request; the fallback answered", map[string]any{
			"provider":          a.Provider,
			"model":             a.Model,
			"status":            providers.HTTPStatusOf(a.Error),
			"reason":            string(a.Reason),
			"error_code":        safeProviderErrorCode(a.Error),
			"turn_id":           ts.turnID,
			"answered_provider": fb.Provider,
			"answered_model":    fb.Model,
		})
	}
}

// safeProviderErrorCode is the provider's structured error code for a log
// line: the error body's code member or a stream error's code, kept only when
// it is a short identifier (letters, digits, "_", "-", "."), else "".
func safeProviderErrorCode(err error) string {
	code := ""
	var spe *common.StreamProviderError
	var pe *common.ProviderError
	switch {
	case errors.As(err, &spe):
		code = spe.Code
	case errors.As(err, &pe):
		code = common.StructuredErrorCode(pe.Body)
	}
	if code == "" || len(code) > recoveredErrorCodeMax {
		return ""
	}
	for _, r := range code {
		ok := r == '_' || r == '-' || r == '.' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !ok {
			return ""
		}
	}
	return code
}

// queueProviderFallbackNote is the §7.4 fallback-success hook, called from
// callProviderOnce on every fallback success. Always emits the
// EventKindProviderFallback frame (§7.4: a later iteration re-frames); queues
// the transcript note only when the (unavailable, answered) pair is fresh
// for this turn — checked against this turn's queued set (MIN-102) and the
// session transcript (restart-safe once per turn and pair, §11.4 item 5).
func (ts *turnState) queueProviderFallbackNote(answeredModel string, attempts []providers.FallbackAttempt) {
	if ts.transcriptStore == nil || ts.transcriptSessionID == "" {
		fallbackNoteSuppressed.Add(1)
		logger.WarnCF("agent", "provider_fallback note suppressed (no transcript store wired) — the fallback note and frame will NOT appear in replay",
			map[string]any{"session_id": ts.transcriptSessionID, "answered_model": answeredModel})
		return
	}
	unavailableProvider, unavailableModel, attemptErr := fallbackAttemptPair(attempts)
	if unavailableProvider == "" && unavailableModel == "" {
		return
	}
	code := fallbackUnavailableCode(attemptErr)
	// §11.4 item 3: the frame's text is byte-identical to the saved note.
	noteText := fallbackNoteText(answeredModel, unavailableModel, code, attemptErr)
	ts.al.emitEvent(
		EventKindProviderFallback,
		ts.eventMeta("runTurn", "turn.llm.fallback"),
		ProviderFallbackPayload{
			// A helper's cancellation scope can be its parent; this notice
			// belongs to the producing session, just like the saved note.
			SessionID:        ts.transcriptSessionID,
			TurnID:           ts.turnID,
			AnsweredModel:    answeredModel,
			UnavailableModel: unavailableModel,
			UnavailableCode:  code,
			Text:             noteText,
		},
	)

	// Within-turn check first (MIN-102): a pair already queued this turn is
	// not re-queued.
	ts.mu.Lock()
	for _, e := range ts.pendingFallbackNotes {
		if e.UnavailableModel == unavailableModel && e.Model == answeredModel {
			ts.mu.Unlock()
			return
		}
	}
	ts.mu.Unlock()

	// Session-level check (restart-safe once per turn and pair, §11.4 item
	// 5): the transcript is the authority.
	noted, err := sessionTranscriptHasFallbackNote(ts.transcriptStore, ts.transcriptSessionID, ts.turnID, unavailableModel, answeredModel)
	if err != nil {
		// Read failure: suppress the note (fail toward silence, never toward
		// duplicate notes — a chat must not fill with notes, C-17).
		logger.WarnCF("agent", "fallback note: transcript read failed; note suppressed",
			map[string]any{"session_id": ts.transcriptSessionID, "error": err.Error()})
		return
	}
	if noted {
		return
	}
	note := session.TranscriptEntry{
		ID:               uuid.New().String(),
		Type:             session.EntryTypeProviderFallback,
		Role:             "system",
		Content:          noteText,
		Timestamp:        time.Now().UTC(),
		AgentID:          ts.resolveActiveAgentID(),
		TurnID:           ts.turnID,
		Model:            answeredModel,
		UnavailableModel: unavailableModel,
		UnavailableCode:  code,
	}
	ts.mu.Lock()
	// Re-check under the lock: two candidates may queue in the same turn.
	for _, e := range ts.pendingFallbackNotes {
		if e.UnavailableModel == unavailableModel && e.Model == answeredModel {
			ts.mu.Unlock()
			return
		}
	}
	ts.pendingFallbackNotes = append(ts.pendingFallbackNotes, note)
	ts.mu.Unlock()
}

// writePendingFallbackNotes writes the turn's queued fallback notes to the
// session transcript. Registered in runTurn's defer chain BEFORE the
// finalizeStreamer defer, so LIFO runs it AFTER finalizeStreamer — the note
// lands after the assistant answer entry (MIN-103/FB-2), on the streaming
// and non-streaming paths alike.
func (ts *turnState) writePendingFallbackNotes() error {
	ts.mu.Lock()
	pending := ts.pendingFallbackNotes
	ts.pendingFallbackNotes = nil
	ts.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	var saveErr error
	for _, note := range pending {
		if ts.abandoned.Load() {
			return saveErr
		}
		if err := ts.transcriptStore.AppendTranscriptStrict(ts.transcriptSessionID, note); err != nil {
			transcriptWriteFailures.Add(1)
			logger.WarnCF("agent", "could not record fallback note to transcript",
				map[string]any{"session_id": ts.transcriptSessionID, "error": err.Error()})
			saveErr = errors.Join(saveErr, err)
		}
	}
	return saveErr
}

// sessionTranscriptHasFallbackNote reports whether the session transcript
// already holds a provider_fallback note for the pair in this turn
// (notifications spec §11.4 item 5: once per turn, unavailable model and
// answering model, so a later reply saves and quotes its own cause).
func sessionTranscriptHasFallbackNote(store *session.UnifiedStore, sessionID, turnID, unavailableModel, answeredModel string) (bool, error) {
	entries, err := store.ReadTranscript(sessionID)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.Type == session.EntryTypeProviderFallback &&
			e.TurnID == turnID &&
			e.UnavailableModel == unavailableModel &&
			e.Model == answeredModel {
			return true, nil
		}
	}
	return false, nil
}

// turnWaitBudgetForChain returns this turn's D14 wait budget, creating it on
// first use — one budget per TURN, shared by every chain call of the turn.
func (ts *turnState) turnWaitBudgetForChain() *providers.WaitBudget {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.turnWaitBudget == nil {
		budget := providers.MaxWaitBudgetPerTurn
		if ts.al != nil {
			if d := time.Duration(ts.al.turnWaitBudgetOverride.Load()); d > 0 {
				budget = d
			}
		}
		ts.turnWaitBudget = providers.NewWaitBudget(budget)
	}
	return ts.turnWaitBudget
}
