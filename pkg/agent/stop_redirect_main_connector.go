// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"maps"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// Curated causes of a Main connector redirect that was not applied (#1931
// FR-028 (a4)). Diagnostics (paths, pair ids, store errors) go to the log only.
const (
	mainRedirectNotStarted       = "the instruction could not be started"
	mainRedirectNotWithdrawnTail = " and could not be withdrawn; an answer may still arrive here"
)

// continueMainConnectorRedirect continues a Main session's /stop-redirect that
// was typed in a bound connector chat (#1931 FR-028). The instruction is
// admitted through the ordinary bound-connector admission, pinned to this
// Main, so it becomes a captured request of the chat that typed it; the new
// turn runs with the admitted message, and the agent answers that request the
// way every Main answers a connector (answer_request / send_message reply_to).
// A plain answer still reaches no connector (refuseMainConnectorDefaultSend).
//
// msg is the original continuation: every not-applied notice is built from it
// (raw instruction, the chat that typed it), never from the admitted copy,
// whose content is the model envelope.
func (al *AgentLoop) continueMainConnectorRedirect(ctx context.Context, msg bus.InboundMessage) {
	mainID := msg.SessionID
	admitted := msg
	admitted.SessionID = ""                      // admission takes only messages without one
	admitted.Metadata = maps.Clone(msg.Metadata) // admission writes into it
	admitted.TranscriptEntryID = ""              // set only by a successful capture
	refusal, err := al.admitBoundConnectorInputForMain(ctx, &admitted, mainID)
	if err != nil {
		logger.ErrorCF("agent", "redirect: connector admission of the instruction refused",
			map[string]any{"session_id": mainID, "error": err.Error()})
	}
	if refusal != "" || err != nil || admitted.SessionID != mainID || admitted.TranscriptEntryID == "" {
		if admitted.TranscriptEntryID != "" {
			// A capture exists but is not the expected one (defensive: the
			// pinned admission cannot produce this today). Never leave it
			// answerable: withdraw it from the session that holds it.
			al.withdrawMainConnectorRedirect(msg, admitted.SessionID, admitted.TranscriptEntryID)
			return
		}
		if refusal == "" {
			refusal = "This conversation can't be handled right now."
		}
		al.reportUndeliveredOrdinaryRedirect(msg, errors.New(refusal))
		return
	}
	route, _, err := al.resolveMessageRoute(admitted)
	// F-SF1: the turn runs detached, so a failure after it was admitted
	// (stop fence, unreadable lifecycle, failed route, panic) must withdraw the
	// capture and tell the chat here, or the answer is suppressed and nobody
	// hears. A request already answered or settled is left alone.
	onFailed := func(cause error) bool {
		if _, open := al.pendingRequests.Load(admitted.TranscriptEntryID); !open {
			return false
		}
		logger.ErrorCF("agent", "redirect: the admitted instruction's turn failed",
			map[string]any{"session_id": mainID, "request_id": admitted.TranscriptEntryID, "error": cause.Error()})
		al.withdrawMainConnectorRedirect(msg, mainID, admitted.TranscriptEntryID)
		return true
	}
	if err == nil && al.runRevivedOrdinaryTurnNotifying(admitted, resolveScopeKey(route, admitted.SessionKey), onFailed) {
		return
	}
	if err != nil {
		logger.ErrorCF("agent", "redirect: route the admitted instruction",
			map[string]any{"session_id": mainID, "request_id": admitted.TranscriptEntryID, "error": err.Error()})
	}
	al.withdrawMainConnectorRedirect(msg, mainID, admitted.TranscriptEntryID)
}

// withdrawMainConnectorRedirect discards a captured redirect whose turn could
// not start (FR-028 (a3)), with the mechanisms admission itself uses after a
// failed append, then tells the chat. The transcript entry stays as history.
//
// heldBy is the session whose ledger holds the capture; the notice always goes
// to the chat that typed the redirect (msg).
func (al *AgentLoop) withdrawMainConnectorRedirect(msg bus.InboundMessage, heldBy, requestID string) {
	al.settleRequest(requestID)
	var dErr error
	if ledger := al.RequestLedger(); ledger == nil {
		dErr = errors.New("request ledger unavailable")
	} else {
		dErr = ledger.Discard(heldBy, requestID)
	}
	cause := mainRedirectNotStarted
	if dErr != nil {
		logger.ErrorCF("agent", "redirect: captured connector request could not be withdrawn",
			map[string]any{"session_id": heldBy, "request_id": requestID, "error": dErr.Error()})
		cause += mainRedirectNotWithdrawnTail
	}
	al.reportUndeliveredOrdinaryRedirect(msg, errors.New(cause))
}
