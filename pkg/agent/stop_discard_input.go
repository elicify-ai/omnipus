// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// FR-024 (session-core): Stop discards the person's web/channel input that was
// admitted but not yet committed into the agent's model input. The archived
// message stays; it is labelled "discarded / stopped_before_delivery" in a
// read-only sidecar so REST and replay can show it, and the caller of the Stop
// learns which messages were discarded so a live client can be told at once.
package agent

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// DiscardedInput names one undelivered person's message a Stop discarded.
type DiscardedInput struct {
	// SessionID is the session whose queue held the message.
	SessionID string
	// MessageID is the original archive entry id of the message.
	MessageID string
}

// discardUndeliveredHumanInput removes sessionID's queued human input (items
// without a delegate steer receipt that are not upward wakes) and labels each
// archived original discarded. Input already committed into a running turn is
// not in the queue and is untouched. A failure to label one message is returned
// (joined) - the message is still discarded, its reply authority still revoked
// and it is still reported, never left to be consumed.
func (al *AgentLoop) discardUndeliveredHumanInput(sessionID string) ([]DiscardedInput, error) {
	if al == nil || al.steering == nil {
		return nil, nil
	}
	scopes := []string{sessionID}
	// An ordinary chat's turn is registered (and its queue scoped) under the
	// agent-scoped key agent:<agent>:session:<id>, not the bare session id;
	// liveTurnForSession resolves both that and a helper's bare-id turn.
	if ts := al.liveTurnForSession(sessionID); ts != nil && ts.sessionKey != "" && ts.sessionKey != sessionID {
		scopes = append(scopes, ts.sessionKey)
	}
	var out []DiscardedInput
	var errs []error
	for _, scope := range scopes {
		for _, item := range al.steering.takeHumanItemsScope(scope) {
			if item.transcriptEntryID == "" {
				continue // never archived (no entry to label)
			}
			// The message has left the queue whether or not its label can be
			// written, so a label failure is reported but must never stop the
			// reply authority from being revoked or the caller from learning
			// the message was discarded.
			if store := al.ResolveSessionStore(sessionID); store == nil {
				errs = append(errs, fmt.Errorf("label discarded input %q: no session store owns %q", item.transcriptEntryID, sessionID))
			} else if err := store.RecordInputDiscarded(sessionID, item.transcriptEntryID, ""); err != nil {
				errs = append(errs, fmt.Errorf("label discarded input %q: %w", item.transcriptEntryID, err))
			}
			// F4: when the discarded input is an admitted U8 request, its reply
			// authority ends with it. A message with no capture is a no-op.
			if dErr := al.DiscardRequest(sessionID, item.transcriptEntryID); dErr != nil {
				errs = append(errs, fmt.Errorf("revoke reply authority of discarded input %q: %w", item.transcriptEntryID, dErr))
			}
			out = append(out, DiscardedInput{SessionID: sessionID, MessageID: item.transcriptEntryID})
		}
	}
	err := errors.Join(errs...)
	if err != nil {
		logger.ErrorCF("agent", "stop: discarded input could not be labelled",
			map[string]any{"session_id": sessionID, "error": err.Error()})
	}
	return out, err
}

// #1512 (spec section 11 test 15; Chief Architect pass value relayed 16 Dec
// 2026 06:04Z): a person's message that reaches a STOPPED session within the
// Stop grace (cancelHardAbortDelay after the Stop) does not run. It is dropped
// and reported the same way as the queued input the Stop itself discarded
// (discardUndeliveredHumanInput): its archive entry is labelled discarded,
// its reply authority revoked, and the Stop caller's OnInputDiscarded hook is
// told. A message after the grace runs normally.

type stopGraceKey struct {
	al        *AgentLoop
	sessionID string
}

type stopGraceEntry struct {
	until  time.Time
	notify func(DiscardedInput)
}

var (
	stopGraceMu sync.Mutex
	// stopGraces holds each session's open Stop grace; an entry is removed
	// when it is read after its end.
	stopGraces = map[stopGraceKey]stopGraceEntry{}
)

// noteStopGrace opens sessionID's Stop grace: from start until start plus
// cancelHardAbortDelay (read once, here). notify is the accepted Stop's
// OnInputDiscarded hook (may be nil).
func (al *AgentLoop) noteStopGrace(sessionID string, start time.Time, notify func(DiscardedInput)) {
	sessionID = strings.TrimSpace(sessionID)
	if al == nil || sessionID == "" {
		return
	}
	until := start.Add(cancelHardAbortDelay)
	stopGraceMu.Lock()
	defer stopGraceMu.Unlock()
	stopGraces[stopGraceKey{al: al, sessionID: sessionID}] = stopGraceEntry{until: until, notify: notify}
}

// inStopGrace reports whether sessionID is inside an open Stop grace now, and
// the hook of the Stop that opened it. An ended grace is removed.
func (al *AgentLoop) inStopGrace(sessionID string, now time.Time) (func(DiscardedInput), bool) {
	key := stopGraceKey{al: al, sessionID: strings.TrimSpace(sessionID)}
	stopGraceMu.Lock()
	defer stopGraceMu.Unlock()
	entry, ok := stopGraces[key]
	if !ok {
		return nil, false
	}
	if !now.Before(entry.until) {
		delete(stopGraces, key)
		return nil, false
	}
	return entry.notify, true
}

// discardStopGraceInput drops a person's message that reached sessionID inside
// its Stop grace: no turn starts on it. entryID is the archive entry the
// sender already wrote for it (bus.InboundMessage.TranscriptEntryID); it is
// labelled discarded / stopped_before_delivery, its reply authority revoked,
// and notify (the Stop's OnInputDiscarded hook) told. A message with no
// archive entry has nothing to label and is dropped, as queued input with no
// entry is at Stop. A label failure is returned; the message is still dropped
// and reported.
func (al *AgentLoop) discardStopGraceInput(sessionID, entryID string, notify func(DiscardedInput)) error {
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		logger.WarnCF("agent", "#1512: a message without an archive entry reached a stopped session inside the Stop grace; dropped",
			map[string]any{"session_id": sessionID})
		return nil
	}
	var errs []error
	if store := al.ResolveSessionStore(sessionID); store == nil {
		errs = append(errs, fmt.Errorf("label discarded input %q: no session store owns %q", entryID, sessionID))
	} else if err := store.RecordInputDiscarded(sessionID, entryID, ""); err != nil {
		errs = append(errs, fmt.Errorf("label discarded input %q: %w", entryID, err))
	}
	if dErr := al.DiscardRequest(sessionID, entryID); dErr != nil {
		errs = append(errs, fmt.Errorf("revoke reply authority of discarded input %q: %w", entryID, dErr))
	}
	notifyDiscarded(notify, []DiscardedInput{{SessionID: sessionID, MessageID: entryID}})
	err := errors.Join(errs...)
	if err != nil {
		logger.ErrorCF("agent", "#1512: a message dropped inside the Stop grace could not be labelled",
			map[string]any{"session_id": sessionID, "entry_id": entryID, "error": err.Error()})
	}
	return err
}
