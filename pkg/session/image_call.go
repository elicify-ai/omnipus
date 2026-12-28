// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package session

import (
	"context"
	"errors"
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

// EntryTypeImageCall marks the entry that counts one paid picture. No reader
// of the chat shows it (isHiddenFromChat); only the statistics use it.
const EntryTypeImageCall EntryType = "image_call"

// maxReportedTokens is the largest token number that is believed.
const maxReportedTokens = 1_000_000_000

// ImageCall is one picture that a provider delivered.
type ImageCall struct {
	AgentID  string
	Provider string
	Model    string
	Usage    images.Usage
}

// AppendImageCall writes one image_call entry into an existing session (FR-39).
// It returns when ctx ends; a write that has already started may still land.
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

	// The store takes no context and may wait for the session's lock.
	done := make(chan error, 1)
	go func() { done <- us.AppendTranscriptStrict(sessionID, entry) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("unified_store: append image call: %w", ctx.Err())
	}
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
