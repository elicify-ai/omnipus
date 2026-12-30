// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/testseam"
)

// EntryTypeImageCall marks the entry that counts one paid picture. No reader
// of the chat shows it (isHiddenFromChat); only the statistics use it.
const EntryTypeImageCall EntryType = "image_call"

// maxReportedTokens is the largest token number that is believed.
const maxReportedTokens = 1_000_000_000

// ErrImageCallOutcomeUnknown is returned by AppendImageCall when the caller
// stopped waiting after the write had started: the entry may still land or
// fail. The store logs which of the two happened.
var ErrImageCallOutcomeUnknown = errors.New("the write has started and its outcome is not known yet")

// ImageCall is one picture that a provider delivered.
type ImageCall struct {
	CallID   string // the tool call, for the log only
	AgentID  string
	Provider string
	Model    string
	Usage    images.Usage
}

// AppendImageCall writes one image_call entry into an existing session (FR-39).
// It returns when ctx ends, and what it then says depends on how far the write
// came:
//
//   - still waiting for the lock of the session: the entry is not written any
//     more, and the error wraps the one of ctx. This also holds when the lock
//     comes free after ctx has ended and before the caller has noticed it;
//   - started: the error wraps ErrImageCallOutcomeUnknown and the one of ctx,
//     and the outcome is logged when the write ends;
//   - ended: the outcome of the write.
//
// There is one write at most.
func (us *UnifiedStore) AppendImageCall(ctx context.Context, sessionID string, call ImageCall) error {
	if call.Model == "" {
		return errors.New("unified_store: append image call: model is required")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("unified_store: append image call: %w", err)
	}
	entry := TranscriptEntry{
		Type:       EntryTypeImageCall,
		AgentID:    call.AgentID,
		ProviderID: call.Provider,
		ModelID:    call.Model,
	}
	entry.PromptTokens, entry.CompletionTokens, entry.Tokens = imageCallTokens(call.Usage)

	// The writer may wait for admission; cancellation afterward has an unknown outcome.
	wait := &imageCallWait{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		begun := false
		_, err := us.appendTranscriptAdmitted(ctx, sessionID, entry, "append image call", nil, func() bool {
			if begun = wait.start(ctx.Err()); begun {
				testseam.ImageCallWriteBegun(sessionID)
			}
			return begun
		})
		late := wait.end(err)
		if late {
			logLateImageCall(sessionID, call, err)
		}
		if begun {
			testseam.ImageCallWriteEnded(sessionID, late, err)
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	return wait.leave(ctx.Err())
}

// imageCallWait is the state one AppendImageCall shares with its write.
type imageCallWait struct {
	mu      sync.Mutex
	started bool // the write was admitted
	ended   bool // the write returned; err is its outcome
	left    bool // the caller returned before the write ended
	err     error
}

// start admits the write unless the caller has left or its waiting has ended.
// ctxErr is the error of the caller's context at this moment: the caller may
// not have run yet to notice that its time is up (FR-37).
func (w *imageCallWait) start(ctxErr error) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.started = !w.left && ctxErr == nil
	return w.started
}

// end takes the outcome of the write. It reports whether the caller left
// after the write had started, so that the outcome is known from the log only.
func (w *imageCallWait) end(err error) (late bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ended, w.err = true, err
	return w.left && w.started
}

// leave is the answer for the caller. ctxErr is the error of the context the
// caller waited with; it is not used when the write has ended.
func (w *imageCallWait) leave(ctxErr error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	// A write refused because the waiting had ended is answered like one
	// that is still waiting: with the error of the context.
	if w.ended && (ctxErr == nil || !errors.Is(w.err, errAppendNotAdmitted)) {
		return w.err
	}
	w.left = true
	if w.started {
		return fmt.Errorf("unified_store: append image call: %w: %w", ErrImageCallOutcomeUnknown, ctxErr)
	}
	return fmt.Errorf("unified_store: append image call: %w", ctxErr)
}

// logLateImageCall says how a write ended whose caller had already left.
func logLateImageCall(sessionID string, call ImageCall, err error) {
	if err != nil {
		slog.Warn("unified_store: image call not counted after its caller stopped waiting",
			"session_id", oneLineLogText(sessionID), "call_id", oneLineLogText(call.CallID),
			"provider", oneLineLogText(call.Provider), "model", oneLineLogText(call.Model),
			"error", oneLineLogText(err.Error()))
		return
	}
	slog.Info("unified_store: image call counted after its caller stopped waiting",
		"session_id", oneLineLogText(sessionID), "call_id", oneLineLogText(call.CallID),
		"provider", oneLineLogText(call.Provider), "model", oneLineLogText(call.Model))
}

// imageCallTokens turns the reported numbers into the stored ones. A total is
// worked out only from both parts, never estimated from one (FR-39).
func imageCallTokens(usage images.Usage) (in, out, total int) {
	in, hasIn := believedTokens(usage.Input)
	out, hasOut := believedTokens(usage.Output)
	total, hasTotal := believedTokens(usage.Total)
	if !hasTotal && hasIn && hasOut {
		total = in + out
	}
	return in, out, total
}

func believedTokens(reported *int) (int, bool) {
	if reported == nil || *reported < 0 || *reported > maxReportedTokens {
		return 0, false
	}
	return *reported, true
}

// addImageCallStats counts one image_call entry: its tokens and one picture for
// the model, but no message and no cost (FR-39, FR-40).
func addImageCallStats(stats *SessionStats, entry TranscriptEntry) {
	stats.TokensIn += entry.PromptTokens
	stats.TokensOut += entry.CompletionTokens
	stats.TokensTotal += entry.Tokens

	modelID := entry.ModelID
	if modelID == "" {
		modelID = entry.Model
	}
	// An entry without any model still counts its tokens, but it has no row.
	if modelID != "" {
		addEntryTokens(&stats.ByModel, modelID, entry)
		cell := stats.ByModel[modelID]
		cell.Pictures++
		stats.ByModel[modelID] = cell
	}

	if entry.PromptTokens > 0 || entry.CompletionTokens > 0 || entry.Tokens > 0 {
		addEntryTokens(&stats.ByProvider, entry.ProviderID, entry)
	}
}

// isHiddenFromChat reports whether rec is not part of the chat: model-view
// records and image calls. Every reader of the chat asks it.
func isHiddenFromChat(rec ArchiveRecord) bool {
	return rec.ViewMembership == ViewMembershipModel || rec.Type == EntryTypeModelRef || rec.Type == EntryTypeImageCall
}
