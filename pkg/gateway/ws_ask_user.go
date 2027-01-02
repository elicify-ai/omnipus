// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ws_ask_user.go — the gateway half of AskUserQuestion (askuserquestion-
// tool-spec v3 §3, ADR-074 D4b; W9b): bridges pkg/askuser's narrow seams to
// the wire.
//
//   - askUserCardSink (askuser.CardSink) → broadcasts an ask_user_question
//     frame (generated.AskUserQuestionFrame) to every connected WS client at
//     park time, on default-safe auto-resolutions, and on terminal
//     transitions.
//   - askUserResumeDispatcher (askuser.ResumeDispatcher) → publishes the
//     §0.2 correlated user-role answers message into the owner session's
//     turn machinery via the message bus (the same PublishInbound path the
//     WS chat handler uses).
//   - askUserAuditSink (askuser.AuditSink) → audit.EventAskUserAutoDefault
//     per 30-minute auto-resolution.
//   - handleAskUserAnswer → the inbound ask_user_answer frame handler:
//     Registry.Submit (server-validated, first-valid-wins) or CancelByUser.
//   - session_state's pending_asks snapshot is built in ws_tool_approval.go's
//     emitSessionState from Registry.PendingAll via toAskUserCard here.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/bus"
)

// toAskUserCard converts a pkg/askuser.PendingSet into the wire card shape.
// defaultSafeDelay is the registry's effective timer (30 minutes in
// production) — default_safe_at is materialized here so the SPA countdown
// needs no knowledge of the server constant.
func toAskUserCard(set *askuser.PendingSet, defaultSafeDelay time.Duration) generated.AskUserQuestionCard {
	card := generated.AskUserQuestionCard{
		CardId:    set.CardID,
		SessionId: set.TranscriptSessionID,
		AgentId:   set.AgentID,
		Status:    string(set.Status),
		CreatedAt: set.CreatedAt.UTC().Format(time.RFC3339),
	}
	// #1449 C-I6: the provenance stored at creation, on live, snapshot and
	// terminal cards alike.
	// Same wire-length guards as the approval card's projection.
	if set.RoomRef != nil && fitsWireLength(set.RoomRef.RoomName, approvalRoomNameMaxLen) {
		ref := *set.RoomRef
		card.RoomRef = &ref
	}
	if set.OriginLabel != "" && fitsWireLength(set.OriginLabel, approvalOriginLabelMaxLen) {
		label := set.OriginLabel
		card.OriginLabel = &label
	}

	// Elements are grown zero-valued and assigned field-by-field through
	// pointers into the generated slices (the setGoalStatusCriteria pattern)
	// — no locally-declared struct types, so the generated shapes stay the
	// only wire types in play (check-no-handwritten-wire-types).
	hasDefaultSafe := false
	card.Questions = slices.Grow(card.Questions, len(set.Questions))[:len(set.Questions)]
	for i := range set.Questions {
		q := &set.Questions[i]
		if q.DefaultSafe {
			hasDefaultSafe = true
		}
		dst := &card.Questions[i]
		dst.Header = q.Header
		dst.Question = q.Question
		dst.Options = slices.Grow(dst.Options, len(q.Options))[:len(q.Options)]
		for j := range q.Options {
			o := &q.Options[j]
			od := &dst.Options[j]
			od.Label = o.Label
			if o.Description != "" {
				desc := o.Description
				od.Description = &desc
			}
		}
		if q.MultiSelect {
			v := true
			dst.MultiSelect = &v
		}
		if q.DefaultSafe {
			v := true
			dst.DefaultSafe = &v
		}
		if q.Recommended != "" {
			rec := q.Recommended
			dst.Recommended = &rec
		}
		if q.Context != "" {
			ctxText := q.Context
			dst.Context = &ctxText
		}
	}

	if hasDefaultSafe && set.Status == askuser.StatusPending {
		at := set.CreatedAt.Add(defaultSafeDelay).UTC().Format(time.RFC3339)
		card.DefaultSafeAt = &at
	}
	for header := range set.AutoResolved {
		card.AutoResolved = append(card.AutoResolved, header)
	}
	if len(set.Answers) > 0 {
		card.Answers = slices.Grow(card.Answers, len(set.Answers))[:len(set.Answers)]
		for i := range set.Answers {
			a := &set.Answers[i]
			wa := &card.Answers[i]
			wa.AutoDefault = a.AutoDefault
			wa.Header = a.Header
			wa.Question = a.QuestionText
			if a.FreeText != nil {
				ft := *a.FreeText
				wa.FreeText = &ft
			}
			if len(a.Selected) > 0 {
				wa.Selected = append([]string(nil), a.Selected...)
			}
		}
	}
	return card
}

// broadcastAskUserCard sends an ask_user_question frame to every connected
// WS client (single-user model — mirrors broadcastToolApprovalRequired).
// Best-effort: a disconnected client re-hydrates from session_state's
// pending_asks snapshot on reconnect.
func (h *WSHandler) broadcastAskUserCard(card generated.AskUserQuestionCard) {
	frame := generated.AskUserQuestionFrame{
		Type: string(generated.WsFrameTypeAskUserQuestion),
		Card: card,
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		slog.Error("ws: marshal ask_user_question", "card_id", card.CardId, "error", err)
		return
	}
	// This caller reports one aggregate lifecycle outcome, so suppress the
	// shared helper's per-connection warning. dropCount counts connections
	// that were already closed or closing (#823: a live connection's queue
	// never drops; it reconnects and re-hydrates from session_state).
	fanoutCount, dropCount := h.broadcastRaw(raw, "")
	attrs := []any{
		"card_id", card.CardId,
		"status", card.Status,
		"fanout_count", fanoutCount,
		"enqueued_count", fanoutCount - dropCount,
		"drop_count", dropCount,
	}
	if dropCount > 0 {
		slog.Warn("ws: ask_user_question broadcast", attrs...)
		return
	}
	slog.Info("ws: ask_user_question broadcast", attrs...)
}

// askUserCardSink adapts the registry's CardSink seam onto the WS broadcast.
// delayFn is bound to the live registry's EffectiveDefaultSafeDelay after
// construction (the registry needs the sink at construction time — the two
// are wired in setupAndStartServices).
type askUserCardSink struct {
	h       *WSHandler
	delayFn func() time.Duration
}

func (s *askUserCardSink) EmitCard(set *askuser.PendingSet) {
	if s.h == nil || set == nil {
		return
	}
	delay := askuser.DefaultSafeDelay
	if s.delayFn != nil {
		delay = s.delayFn()
	}
	s.h.broadcastAskUserCard(toAskUserCard(set, delay))
	// A pending question while the member works on a group-chat request
	// shows the room "waiting for you" (FR-169). A question that carries a
	// group reference flips only its own request (#1449 FR-053).
	s.h.roomCardFor(set.TranscriptSessionID, set.RoomRef, "ask:"+set.CardID, set.Status == askuser.StatusPending)
	s.h.notifyQuestionCard(set)
}

// askUserResumeDispatcher publishes the §0.2 resume message as a
// user-role bus.InboundMessage into the owner session — the same
// PublishInbound path the WS chat handler drives ordinary turns through.
type askUserResumeDispatcher struct {
	msgBus *bus.MessageBus
}

// resumeIsUserInitiated is the origin heuristic for the resume turn: a
// resume driven by a human submission/cancel is user-initiated; the server's
// all-default auto-submit (US-3 S3 — nobody was there) is not. Every
// auto-submitted answer carries AutoDefault, so "any non-auto answer" ⇔ a
// human acted; a cancelled set (no answers) reaches the dispatcher only via
// the card's Cancel button (session Stop skips the resume entirely), which
// is likewise a human action.
func resumeIsUserInitiated(set *askuser.PendingSet) bool {
	if set.Status == askuser.StatusCancelled {
		return true
	}
	for i := range set.Answers {
		if !set.Answers[i].AutoDefault {
			return true
		}
	}
	return false
}

func (d *askUserResumeDispatcher) DispatchResume(set *askuser.PendingSet, resumeText string) error {
	if d.msgBus == nil {
		err := errors.New("askuser: resume dispatcher has no message bus")
		slog.Warn("ws: ask_user resume dispatch completed",
			"card_id", set.CardID,
			"answer_count", len(set.Answers),
			"outcome", "stranded",
			"reason", "no_message_bus")
		return err
	}
	userInitiated := resumeIsUserInitiated(set)
	msg := bus.InboundMessage{
		Channel:       set.Channel,
		ChatID:        set.ChatID,
		SessionID:     set.TranscriptSessionID,
		Content:       resumeText,
		UserInitiated: userInitiated,
		// The answer resumes the turn that asked, on the model picked for it.
		ContinuesChat: true,
		Sender: bus.SenderInfo{
			CanonicalID: "webchat_user",
		},
		GatewayUserID: set.Owner,
		// The resume keeps the asking turn's provenance stored on the set;
		// missing or empty is unresolved (fail closed, I-2). The session's
		// stored lineage, if any, is still joined at turn start.
		Provenance: agent.StoredProvenance(set.ProvenanceOrigins),
	}
	if set.AgentID != "" {
		msg.Metadata = map[string]string{"agent_id": set.AgentID}
	}
	// #1449 C-I6: the resumed work keeps the question's group origin, so its
	// next approval appears in the group too (S-76). Server-set only.
	agent.StampResumeProvenance(&msg, set.RoomRef, set.OriginLabel)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := d.msgBus.PublishInbound(ctx, msg)
	if err == nil {
		slog.Info("ws: ask_user resume dispatch completed",
			"card_id", set.CardID,
			"answer_count", len(set.Answers),
			"outcome", "delivered",
			"delivery_stage", "message_bus")
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		slog.Warn("ws: ask_user resume dispatch completed",
			"card_id", set.CardID,
			"answer_count", len(set.Answers),
			"outcome", "timed_out")
		return err
	}
	if errors.Is(err, bus.ErrBusClosed) {
		slog.Warn("ws: ask_user resume dispatch completed",
			"card_id", set.CardID,
			"answer_count", len(set.Answers),
			"outcome", "stranded",
			"reason", "bus_closed")
		return err
	}
	slog.Warn("ws: ask_user resume dispatch completed",
		"card_id", set.CardID,
		"answer_count", len(set.Answers),
		"outcome", "stranded",
		"reason", "publish_failed",
		"error_type", fmt.Sprintf("%T", err))
	return err
}

func askUserAnswerRejectionReason(err error) string {
	switch {
	case errors.Is(err, askuser.ErrNoPending):
		return "no_pending"
	case errors.Is(err, askuser.ErrSessionMismatch):
		return "session_mismatch"
	case errors.Is(err, askuser.ErrNotOwner):
		return "not_owner"
	case errors.Is(err, askuser.ErrAlreadyResolved):
		return "already_resolved"
	default:
		return "invalid_answer"
	}
}

func askUserResumeFailureOutcome(err error) (outcome, reason string) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed_out", "message_bus_timeout"
	case errors.Is(err, bus.ErrBusClosed):
		return "stranded", "bus_closed"
	default:
		return "stranded", "resume_dispatch_failed"
	}
}

// askUserAuditSink records one audit entry per default-safe auto-resolution
// (spec §4 / US-3 S2).
type askUserAuditSink struct {
	al *agent.AgentLoop
}

func (s *askUserAuditSink) RecordAutoDefault(cardID, sessionID, header, label string) {
	if s.al == nil {
		return
	}
	audit.Emit(context.Background(), s.al.AuditLogger(), audit.EventAskUserAutoDefault,
		audit.SeverityInfo, map[string]any{
			"card_id":    cardID,
			"session_id": sessionID,
			"header":     header,
			"label":      label,
		})
}

// handleAskUserAnswer bridges an inbound ask_user_answer frame to the
// registry: cancel:true → CancelByUser; otherwise Submit (server-validated,
// first-valid-wins). A validation rejection is surfaced back to the submitting
// client as an error frame and leaves the card pending. A failure to resume
// after acceptance is also surfaced, but the already-consumed card remains
// terminal; its log record distinguishes that outcome from a rejection.
func (h *WSHandler) handleAskUserAnswer(wc *wsConn, f generated.AskUserAnswerFrame) {
	reg := h.askUserReg
	if reg == nil {
		sendConnGenFrame(wc, string(generated.WsFrameTypeError), generated.ErrorFrame{
			Type:    string(generated.WsFrameTypeError),
			Message: "ask_user_answer: no pending-question registry on this deployment",
		})
		return
	}

	var err error
	if f.Cancel != nil && *f.Cancel {
		err = reg.CancelByUser(f.CardId, f.SessionId)
	} else {
		answers := make([]askuser.SubmittedAnswer, 0, len(f.Answers))
		for i := range f.Answers {
			a := &f.Answers[i]
			sa := askuser.SubmittedAnswer{Header: a.Header}
			if a.FreeText != nil {
				ft := *a.FreeText
				sa.FreeText = &ft
			}
			if len(a.Selected) > 0 {
				sa.Selected = append([]string(nil), a.Selected...)
			}
			if a.AutoDefault != nil {
				sa.AutoDefault = *a.AutoDefault
			}
			answers = append(answers, sa)
		}
		err = reg.Submit(f.CardId, f.SessionId, wc.userID, answers)
	}
	if err != nil {
		if errors.Is(err, askuser.ErrResumeDispatch) {
			outcome, reason := askUserResumeFailureOutcome(err)
			slog.Warn("ws: ask_user_answer accepted; resume failed",
				"card_id", f.CardId,
				"session_id", f.SessionId,
				"outcome", outcome,
				"reason", reason,
				"error", err) // the real cause, for the operator; the client frame stays fixed text
			sendConnGenFrame(wc, string(generated.WsFrameTypeError), generated.ErrorFrame{
				Type:    string(generated.WsFrameTypeError),
				Message: "ask_user_answer: your answer was accepted but the paused turn could not resume. Details are in the server log.",
			})
			return
		}
		slog.Info("ws: ask_user_answer rejected",
			"card_id", f.CardId,
			"session_id", f.SessionId,
			"reason", askUserAnswerRejectionReason(err))
		sendConnGenFrame(wc, string(generated.WsFrameTypeError), generated.ErrorFrame{
			Type:    string(generated.WsFrameTypeError),
			Message: "ask_user_answer: " + err.Error(),
		})
	}
}
