// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// The fixed chat lines of #2043 (session-kind-vs-channel-spec.md, amendment
// 2026-12-03, table L: L-1, L-2, L-3, L-6, W; table C: C-b, C-c and the
// C-a fallback). They go to the chat that typed the redirect. A line is its
// opening sentence(s), then W (mainRedirectNotWithdrawnLine) when the
// withdrawal failed, then "Send it again." when the line has it, joined by
// single spaces. Keep them byte-exact to the spec.
const (
	mainRedirectStoppedLine       = "Your instruction was stopped."
	mainRedirectShutdownLine      = "I was shut down before your instruction finished."
	mainRedirectNotFinishedLine   = "Your instruction did not finish."
	mainRedirectSendAgainLine     = "Send it again."
	mainRedirectNotWithdrawnLine  = "It could not be withdrawn, so an answer may still arrive here."
	redirectStoppedBeforeRunLine  = "Stopped. Your instruction was not run."
	mainRedirectStoppedByAgent    = "An agent stopped it."
	mainRedirectStoppedByOmnipus  = "It was stopped automatically."
	mainRedirectNoReasonGivenLine = "No reason was given."
)

// redirectStopRead is the three-way answer of one read of the Main's stored
// stop record (brief: "decide by the stored stop record, never by the error
// type"): stopped by a person, stopped by something else, not stopped, or
// unreadable. receiverStopped is not reused: it reads "unreadable" as
// "stopped", which is right for holding a request but wrong for discarding one.
type redirectStopRead int

const (
	redirectNotStopped redirectStopRead = iota
	redirectStoppedByPerson
	redirectStoppedByOther
	redirectStopUnreadable
)

// redirectStopBaseline is the Main's stop state just before the redirected turn
// starts. The redirect's own Stop is already on the record then; only a Stop
// that came after it counts as stopping the redirected turn.
type redirectStopBaseline struct {
	readable bool
	stopped  bool
	note     *session.StopNote // a copy of the note at the baseline, if any
	err      error             // the read error when not readable
}

// readRedirectStopBaseline reads the baseline. A missing store or record is a
// readable "not stopped" (nothing can be stamped without one).
func (al *AgentLoop) readRedirectStopBaseline(mainID string) redirectStopBaseline {
	lc := al.GetSessionLifecycleStore()
	if lc == nil {
		return redirectStopBaseline{readable: true}
	}
	rec, err := lc.Load(mainID)
	if errors.Is(err, session.ErrLifecycleNotFound) {
		return redirectStopBaseline{readable: true}
	}
	if err != nil {
		logger.WarnCF("agent", "redirect: the Main's stop record could not be read before the instruction's turn",
			map[string]any{"session_id": mainID, "error": err.Error()})
		return redirectStopBaseline{err: err}
	}
	base := redirectStopBaseline{readable: true, stopped: rec.Stopped()}
	if rec.StopNote != nil {
		note := *rec.StopNote
		base.note = &note
	}
	return base
}

// sameStopNote reports whether a and b are the same stop note. A revival of a
// stopped (not terminal) record keeps its generation and clears the note, and
// every new Stop writes a new note, so the note, not the generation, tells the
// redirect's own Stop from a later one.
func sameStopNote(a, b *session.StopNote) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.At.Equal(b.At) && a.By == b.By && a.Seq == b.Seq && a.Cause == b.Cause
}

// readRedirectStop reads the Main's stop record once, when the redirected turn
// has ended, and reports who (if anyone) stopped that turn. A record that was
// already stopped at the baseline and still carries the same stop note still
// shows the redirect's own Stop: the turn never ran past it, so it is "not
// stopped" here. An unreadable record (now or at the baseline) comes back with
// its read error.
func (al *AgentLoop) readRedirectStop(mainID string, base redirectStopBaseline) (redirectStopRead, string, error) {
	if !base.readable {
		return redirectStopUnreadable, "", base.err
	}
	lc := al.GetSessionLifecycleStore()
	if lc == nil {
		return redirectNotStopped, "", nil
	}
	rec, err := lc.Load(mainID)
	if errors.Is(err, session.ErrLifecycleNotFound) {
		return redirectNotStopped, "", nil
	}
	if err != nil {
		return redirectStopUnreadable, "", err
	}
	if !rec.Stopped() || (base.stopped && sameStopNote(rec.StopNote, base.note)) {
		return redirectNotStopped, "", nil
	}
	// FR-032: the retained note names who stopped it; a missing note or any
	// actor other than "human:<id>" is not a person.
	if rec.StopNote == nil {
		return redirectStoppedByOther, "", nil
	}
	kind, _, _ := strings.Cut(rec.StopNote.By, ":")
	if session.PrincipalKind(kind) == session.PrincipalKindHuman {
		return redirectStoppedByPerson, rec.StopNote.By, nil
	}
	return redirectStoppedByOther, rec.StopNote.By, nil
}

// mainRedirectTurnEnded runs on the redirected turn's goroutine when the turn
// ended: cause is nil for a normal end, else its error (a panic included). It
// reports true when it settled the captured request and told the chat, so the
// caller publishes nothing of the turn's own (a plain answer of a Main
// connector turn would raise a false refusal and an owner-wake against a
// request just withdrawn).
//
// A request already answered or settled is left alone. Settling happens here,
// on the turn's own goroutine, before any later turn of the Main can end and
// take its one reminder, so a withdrawn request is never reminded.
func (al *AgentLoop) mainRedirectTurnEnded(msg bus.InboundMessage, mainID, requestID string, base redirectStopBaseline, cause error) bool {
	if _, open := al.pendingRequests.Load(requestID); !open {
		return false
	}
	read, actor, readErr := al.readRedirectStop(mainID, base)
	fields := map[string]any{"session_id": mainID, "request_id": requestID, "stopped_by": actor}
	if cause != nil {
		fields["error"] = cause.Error()
	}
	if read == redirectStopUnreadable {
		// Case 5: never a silent withdrawal; it continues as case 4 or case 3.
		logger.WarnCF("agent", "redirect: the Main's stop record could not be read when the instruction's turn ended",
			map[string]any{"session_id": mainID, "request_id": requestID, "read_error": fmt.Sprint(readErr)})
	}
	switch {
	case read == redirectStoppedByPerson:
		// Case 1: a person's Stop, wherever it was pressed, also when the turn
		// then ended normally or with text.
		logger.InfoCF("agent", "redirect: a person stopped the instruction's turn; its request is withdrawn", fields)
		al.endMainRedirect(msg, mainID, requestID, mainRedirectStoppedLine, "")
		return true
	case read == redirectNotStopped && cause != nil && al.inboundRunContext().Err() != nil:
		// Case 2: not stopped, shutting down. A pending request does not
		// survive a restart anyway; the line is best effort.
		logger.WarnCF("agent", "redirect: shut down before the instruction's turn finished; its request is withdrawn", fields)
		al.endMainRedirect(msg, mainID, requestID, mainRedirectShutdownLine, mainRedirectSendAgainLine)
		return true
	case read == redirectStoppedByOther:
		// Case 3, stopped by an agent (C-b) or automatically (C-c), whatever
		// the turn returned.
		logger.WarnCF("agent", "redirect: the instruction's turn was stopped, not by a person; its request is withdrawn", fields)
		al.endMainRedirect(msg, mainID, requestID, mainRedirectNotFinishedLine+" "+redirectStoppedByOtherReason(actor), mainRedirectSendAgainLine)
		return true
	case cause != nil:
		// Case 3, an error (C-a; also with an unreadable record, case 5, and
		// then also during shutdown).
		logger.ErrorCF("agent", "redirect: the instruction's turn failed; its request is withdrawn", fields)
		al.endMainRedirect(msg, mainID, requestID, mainRedirectNotFinishedLine+" "+redirectFailureReason(cause), mainRedirectSendAgainLine)
		return true
	}
	// Case 4 (and case 5 with a normal end): the request works like every
	// captured request: answered, or else its one reminder.
	return false
}

// redirectStoppedByOtherReason is the reason sentence for a stop that no
// person made.
func redirectStoppedByOtherReason(actor string) string {
	kind, _, _ := strings.Cut(actor, ":")
	if session.PrincipalKind(kind) == session.PrincipalKindAgent {
		return mainRedirectStoppedByAgent
	}
	return mainRedirectStoppedByOmnipus
}

// redirectFailureReason is the curated user copy of the turn's error (the
// error catalogue, ADR-051 §RD5), never the raw error text.
func redirectFailureReason(cause error) string {
	reason := strings.TrimSpace(userVisibleTurnError(cause))
	if reason == "" {
		return mainRedirectNoReasonGivenLine
	}
	if !strings.HasSuffix(reason, ".") && !strings.HasSuffix(reason, "?") && !strings.HasSuffix(reason, "!") {
		reason += "."
	}
	return reason
}

// endMainRedirect withdraws the captured request (settled in memory first,
// then discarded from the ledger) and tells the chat that typed the redirect
// one line: opening, the not-withdrawn sentence when the discard failed, then
// closing. A failed discard is logged and said in the line, never only logged.
func (al *AgentLoop) endMainRedirect(msg bus.InboundMessage, mainID, requestID, opening, closing string) {
	al.settleRequest(requestID)
	var dErr error
	if ledger := al.RequestLedger(); ledger == nil {
		dErr = errors.New("request ledger unavailable")
	} else {
		dErr = ledger.Discard(mainID, requestID)
	}
	parts := []string{opening}
	if dErr != nil {
		logger.ErrorCF("agent", "redirect: the instruction's request could not be withdrawn",
			map[string]any{"session_id": mainID, "request_id": requestID, "error": dErr.Error()})
		parts = append(parts, mainRedirectNotWithdrawnLine)
	}
	if closing != "" {
		parts = append(parts, closing)
	}
	al.tellRedirectChat(msg, strings.Join(parts, " "))
}

// tellRedirectChat sends one fixed line to the chat that typed the redirect.
// In a web chat the line is first saved in the chat's transcript as a system
// entry and then shown live as that entry (#2043 HO-14): a plain reply there
// is shown only as tokens of a turn, which the web app drops after a Stop and
// which nothing saves. A connector chat gets the line as a plain message.
// A failed save or send is logged at error level: the line is best effort
// (shutdown); a line that could not be saved is still sent live.
func (al *AgentLoop) tellRedirectChat(msg bus.InboundMessage, line string) {
	out := bus.OutboundMessage{
		Channel: msg.Channel, ChatID: msg.ChatID, SessionID: msg.SessionID, Content: line,
	}
	if msg.Channel == "webchat" {
		out.SystemEntry = al.saveRedirectChatLine(msg, line)
	}
	replyCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := al.bus.PublishOutbound(replyCtx, out); err != nil {
		logger.ErrorCF("agent", "redirect: the line to the chat could not be sent",
			map[string]any{"session_id": msg.SessionID, "line": line, "error": fmt.Sprint(err)})
	}
}

// saveRedirectChatLine saves line in the web chat's transcript as a chat
// system entry and returns its reference for the live frame. The reference is
// returned also when the save failed (logged at error level), so the line is
// still shown live as a system entry; it is then missing after a reload.
func (al *AgentLoop) saveRedirectChatLine(msg bus.InboundMessage, line string) *bus.SystemEntryRef {
	entry := session.TranscriptEntry{
		ID: uuid.NewString(), Type: session.EntryTypeSystem, Role: "system",
		Content: line, AgentID: msg.Metadata["agent_id"], Timestamp: time.Now().UTC(),
		ViewMembership: session.ViewMembershipChat,
	}
	ref := &bus.SystemEntryRef{ID: entry.ID, Timestamp: entry.Timestamp}
	store := al.ResolveSessionStore(msg.SessionID)
	if store == nil {
		logger.ErrorCF("agent", "redirect: the line to the chat could not be saved: no session store owns this chat",
			map[string]any{"session_id": msg.SessionID, "line": line})
		return ref
	}
	if err := store.AppendTranscriptStrict(msg.SessionID, entry); err != nil {
		logger.ErrorCF("agent", "redirect: the line to the chat could not be saved",
			map[string]any{"session_id": msg.SessionID, "line": line, "error": err.Error()})
	}
	return ref
}
