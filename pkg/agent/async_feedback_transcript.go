// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"fmt"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// persistAsyncToolFeedback records the async tool feedback that is about to
// be shown to the chat (for example a background bash completion) as a
// system entry of the originating transcript, so the chat after a reload
// shows what was shown live (#1960 S-72, D-9). content is the same text that
// will be shown: the child's output was masked at its source (programs.Attach)
// and the sensitive-data filter ran on the published copy, so nothing else is
// stored. A failed result is stored with status "error", like the suppressed-
// feedback error notice (persistAsyncToolErrorNotice, S-73). It is written
// even when the live publish failed, so the result is not lost.
//
// It returns the persisted entry and the write error (P6 fix round 1, B3:
// the caller acts on the actual failure — no live row, ordinary outbound
// fallback — instead of only seeing written=false). A write failure is
// counted and logged at ERROR severity with the session and call context
// and the actual cause; this is the ONE diagnostic for the failure, so the
// caller must not log it again. Degenerate skip (no transcript session, or
// nothing to record) returns a zero entry and a nil error — nothing was
// persisted, and nothing failed. The caller must persist first, publish
// second (#823 BE-DESIGN.md §4.3): a snapshot or reload taken after the
// live frame always finds the row the frame carried.
func persistAsyncToolFeedback(ts *turnState, toolCallID, content string, isError bool) (session.TranscriptEntry, error) {
	if ts == nil || ts.transcriptStore == nil || ts.transcriptSessionID == "" || content == "" {
		return session.TranscriptEntry{}, nil
	}
	now := time.Now().UTC()
	status := ""
	if isError {
		status = "error"
	}
	entry := session.TranscriptEntry{
		ID:        fmt.Sprintf("async-tool-result-%s-%d", toolCallID, now.UnixNano()),
		Type:      session.EntryTypeSystem,
		Role:      "system",
		AgentID:   ts.resolveActiveAgentID(),
		Content:   programs.MaskTokens(content), // B3 (FR-020)
		Timestamp: now,
		Status:    status,
		TurnID:    ts.turnID,
	}
	if err := ts.transcriptStore.AppendTranscriptStrict(ts.transcriptSessionID, entry); err != nil {
		transcriptWriteFailures.Add(1)
		logger.ErrorCF("agent", "could not record async tool feedback to transcript",
			map[string]any{
				"session_id":   ts.transcriptSessionID,
				"tool_call_id": toolCallID,
				"error":        err.Error(),
			})
		return session.TranscriptEntry{}, err
	}
	return entry, nil
}

// ResolveErrorKind is the ONE error-kind rule shared by the live
// async-feedback notice (emitAsyncFeedbackChatNotice) and the gateway's
// reload path (replay.go::resolveErrorKind delegates here): live and reload
// must classify the same entry text alike (P6 fix round 1, B1).
func ResolveErrorKind(content string) string {
	if strings.HasPrefix(content, "rate limit:") {
		return "rate_limit"
	}
	return "error"
}

// emitAsyncFeedbackChatNotice pushes a just-persisted async tool feedback
// entry to a live tab as the exact replay row a reload renders (P6 visual-audit
// follow-up F-b, #2059; fix round 1 B1). Before this, the "Background
// session … finished" line reached the transcript only: the webchat outbound
// fallback (webchatChannel.Send) drops a late completion on a stale
// streamed flag from the originating turn, and its non-stale fallback
// delivers assistant-style TokenFrame text — never the system row — so the
// gray line appeared only after a page reload.
//
// The wire shape is the EXISTING replay frame pair (Hard Constraint #8: no
// new frame or field): a normal entry goes out as the replay_message system
// row (including an intentional kill, which is not an error); an entry
// saved with status "error" (non-zero exit, timeout)
// goes out as the replay_error frame the reload path sends for the same
// entry (replay.go::buildReplayErrorFrame — same entry_id, message, kind and
// timestamp), so the live and reloaded presentations cannot disagree. The
// transport is the existing ErrorPayload.ChatNotice / ErrorPayload.ErrorNotice
// event carriers: the gateway's hubError publishes a well-formed notice
// exactly once through the session hub (websocket_forward_hub.go), the same
// transport reportAsyncNotifyFailure already uses for its post-turn
// not-woken warning. The replay_message mirrors
// replay.go::buildEntryMessage's field selection (Id, Timestamp, AgentId,
// TurnId, each only when set), so the live row and the reloaded row are one
// message to the SPA's by-id dedup.
//
// Call only from the feedback branch handleAsyncResult already admitted
// (BoundaryAsyncToolFeedback allowed): the event inherits that decision and
// never adds a second audience path.
func emitAsyncFeedbackChatNotice(al *AgentLoop, ts *turnState, entry session.TranscriptEntry) {
	if al == nil || ts == nil || entry.ID == "" || ts.transcriptSessionID == "" {
		return
	}
	payload := ErrorPayload{
		Stage:     "async_tool_feedback",
		Message:   entry.Content,
		SessionID: ts.transcriptSessionID,
	}
	if entry.Status == "error" {
		// B1 (fix round 1): a failed completion is delivered live as the same
		// replay_error frame a reload renders for this entry — mirror
		// replay.go::buildReplayErrorFrame's field selection. These entries
		// never carry ErrorCode/ProviderMessage, so Payload stays unset, like
		// the reload's frame for the same entry.
		errFrame := generated.ReplayErrorFrame{
			Type:      string(generated.WsFrameTypeReplayError),
			SessionId: ts.transcriptSessionID,
			EntryId:   entry.ID,
			// Format as RFC 3339 (matches AsyncAPI `format: date-time`), the
			// same formatting the reload path uses.
			Timestamp: entry.Timestamp.UTC().Format(time.RFC3339Nano),
			Kind:      ResolveErrorKind(entry.Content),
			Message:   entry.Content,
		}
		if entry.AgentID != "" {
			agentID := entry.AgentID
			errFrame.AgentId = &agentID
		}
		payload.ErrorNotice = &errFrame
	} else {
		frame := generated.ReplayMessageFrame{
			Type:      string(generated.WsFrameTypeReplayMessage),
			SessionId: ts.transcriptSessionID,
			Role:      entry.Role,
			Content:   entry.Content,
			Id:        &entry.ID,
		}
		if !entry.Timestamp.IsZero() {
			stamp := entry.Timestamp.UTC().Format(time.RFC3339Nano)
			frame.Timestamp = &stamp
		}
		if entry.AgentID != "" {
			agentID := entry.AgentID
			frame.AgentId = &agentID
		}
		if entry.TurnID != "" {
			turnID := entry.TurnID
			frame.TurnId = &turnID
		}
		payload.ChatNotice = &frame
	}
	al.emitEvent(
		EventKindError,
		EventMeta{
			AgentID:    entry.AgentID,
			Source:     "async_tool_feedback",
			SessionKey: ts.transcriptSessionID,
		},
		payload,
	)
}
