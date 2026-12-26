package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// schedulePostFinishWakes hands each accepted wake to a tracked consumer, not
// just an operator log. The parent already has the descendant's durable
// message; check its identity before losing the finishing-window copy.
func (al *AgentLoop) schedulePostFinishWakes(rec *session.LifecycleRecord, wakes []steeringQueueItem) error {
	if len(wakes) == 0 {
		return nil
	}
	inbox := al.GetMessageInboxStore()
	if inbox == nil {
		return errors.New("steer: post-finish wake: durable inbox is not wired")
	}
	entries, err := inbox.Entries(rec.SessionID)
	if err != nil {
		return fmt.Errorf("steer: post-finish wake: inspect inbox %q: %w", rec.SessionID, err)
	}
	var pending []steeringQueueItem
	var invalid []error
	for _, item := range wakes {
		id := item.wake.messageID
		if id == "" || item.wake.transcriptSessionID != rec.SessionID {
			invalid = append(invalid, fmt.Errorf("steer: post-finish wake %q: invalid inbox owner %q (want %q)",
				id, item.wake.transcriptSessionID, rec.SessionID))
			continue
		}
		found := false
		for _, entry := range entries {
			if entry.Kind == session.InboxEntryMessage && entry.Message != nil && messageIDOf(*entry.Message) == id {
				found = true
				break
			}
		}
		if !found {
			invalid = append(invalid, fmt.Errorf("steer: post-finish wake %q: no durable inbox entry under %q", id, rec.SessionID))
			continue
		}
		acked, ackErr := deliverEntryIsAcked(inbox, rec.SessionID, "", id)
		if ackErr != nil {
			invalid = append(invalid, fmt.Errorf("steer: post-finish wake %q: inspect acknowledgement: %w", id, ackErr))
			continue
		}
		if !acked {
			pending = append(pending, item)
		}
	}
	for _, item := range wakes {
		if !slices.ContainsFunc(pending, func(p steeringQueueItem) bool { return p.wake.messageID == item.wake.messageID }) {
			al.releaseWakePublication(rec.SessionID, item.wake.messageID)
		}
	}
	if len(pending) > 0 {
		al.goSteeredTurn(func() {
			for _, item := range pending {
				if wakeErr := al.replayPostFinishWake(rec.SessionID, item.wake.messageID); wakeErr != nil {
					text := fmt.Sprintf("Descendant wake %s could not be consumed: %v", item.wake.messageID, wakeErr)
					logger.ErrorCF("agent", "steer: post-finish durable wake replay failed",
						map[string]any{"session_id": rec.SessionID, "message_id": item.wake.messageID, "error": wakeErr.Error()})
					al.deliverSubagentMessage(rec.SteeringSessionID(), rec, "error", text, nil)
				}
			}
		})
		logger.InfoCF("agent", "steer: post-finish durable inbox replay scheduled",
			map[string]any{"session_id": rec.SessionID, "pending_wakes": len(pending)})
	}
	return errors.Join(invalid...)
}

// replayPostFinishWake uses the message in the durable inbox, not the
// discarded in-memory copy. A terminal recipient must be revived before the
// existing wake consumer can admit a turn and acknowledge the message ID.
// A round that loses the race with another run (#1979) is run again, but
// only when it revived the helper or found it running and published the
// wake under that generation, which is the next round's baseline. A round
// that could not revive or publish ends the loop: the result stays
// unconsumed and the error is returned.
func (al *AgentLoop) replayPostFinishWake(sessionID, messageID string) error {
	replay := &steeredWakeReplay{sessionID: sessionID, messageID: messageID}
	ctx := context.WithValue(context.Background(), steeredWakeReplayKey{}, replay)
	for {
		replay.progressed = false
		err := al.replayPostFinishWakeRound(ctx, sessionID, messageID)
		var retry *steeredWakeRetryError
		if !errors.As(err, &retry) {
			return err
		}
		if !replay.progressed {
			return retry.cause
		}
	}
}

// replayPostFinishWakeRound is one round of replayPostFinishWake.
func (al *AgentLoop) replayPostFinishWakeRound(ctx context.Context, sessionID, messageID string) error {
	inbox := al.GetMessageInboxStore()
	lifecycle := al.GetSessionLifecycleStore()
	if inbox == nil || lifecycle == nil {
		return errors.New("steer: post-finish wake: messaging stores are not wired")
	}
	entries, err := inbox.Entries(sessionID)
	if err != nil {
		return fmt.Errorf("steer: post-finish wake: inspect inbox %q: %w", sessionID, err)
	}
	var durable *generated.SessionMessage
	for _, entry := range entries {
		if entry.Kind == session.InboxEntryMessage && entry.Message != nil && messageIDOf(*entry.Message) == messageID {
			durable = entry.Message
			break
		}
	}
	if durable == nil {
		return fmt.Errorf("steer: post-finish wake %q: durable inbox entry missing under %q", messageID, sessionID)
	}
	acked, err := deliverEntryIsAcked(inbox, sessionID, "", messageID)
	if err != nil {
		return fmt.Errorf("steer: post-finish wake %q: inspect acknowledgement: %w", messageID, err)
	}
	if acked {
		return nil
	}
	rec, err := lifecycle.Load(sessionID)
	if err != nil {
		return fmt.Errorf("steer: post-finish wake: load recipient %q: %w", sessionID, err)
	}
	if rec.Stopped() {
		return fmt.Errorf("steer: post-finish wake %q: recipient %q was stopped; entry remains unacknowledged", messageID, sessionID)
	}
	// Hold the retained external-CLI conversation (when the recipient has one)
	// before reviving, exactly as reviveStoppedSession does: this path revives a
	// terminal recipient too, and without the hold an already-started external
	// recipient would change generation before its conversation was known to
	// exist, and an unwinding completion could release the driver underneath the
	// woken turn. A recipient with no retained conversation refuses here, with the
	// entry left unacknowledged. The hold is the turn's to retire (beginExternalRun
	// or the end of that generation's turn); it is cancelled only on failure.
	var externalHold *externalConversationReservation
	handed := false
	defer func() {
		if !handed {
			externalHold.cancel()
		}
	}()
	revived := false
	if rec.Terminal() {
		hold, holdErr := al.reserveExternalConversation(sessionID, rec)
		if holdErr != nil {
			return fmt.Errorf("steer: post-finish wake %q: recipient %q: %w", messageID, sessionID, holdErr)
		}
		externalHold = hold
		if _, reviveErr := al.steerCanceller().Revive(context.Background(), sessionID,
			steer.Principal{Kind: steer.PrincipalKindAgent, ID: rec.AgentID}); reviveErr != nil {
			return fmt.Errorf("steer: post-finish wake: revive recipient %q: %w", sessionID, reviveErr)
		}
		al.clearRevivalFailure(sessionID)
		al.resetUnifiedMetaStatusActive(sessionID)
		rec, err = lifecycle.Load(sessionID)
		if err != nil {
			return fmt.Errorf("steer: post-finish wake: reload recipient %q: %w", sessionID, err)
		}
		externalHold.bind(rec.Generation, "")
		revived = true
	}
	content := deliverySummary(*durable)
	if ts := al.getActiveTurnState(sessionID); ts != nil && ts.IsAlive() {
		if enqueueErr := al.EnqueueSteeringWake(sessionID, rec.AgentID, sessionID, messageID,
			providers.Message{Role: "user", Content: content}); enqueueErr == nil {
			handed = true
			return nil
		} else if !errors.Is(enqueueErr, errSteeringScopeClosed) {
			return fmt.Errorf("steer: post-finish wake: enqueue live turn: %w", enqueueErr)
		}
	}
	message := bus.InboundMessage{
		Channel:                  "system",
		AsyncOriginAgentID:       rec.AgentID,
		AsyncTranscriptSessionID: sessionID,
		Content:                  content,
		// A delivery summary adds no origin (I-2): it carries the steered
		// session's own stored lineage, so the wake neither widens nor
		// voids it (a root has none and stays unresolved).
		Provenance: al.wakeProvenance(sessionID),
		Metadata: map[string]string{
			"steer_message_id": messageID,
			"steer_generation": strconv.Itoa(rec.Generation),
		},
	}
	if replay, ok := ctx.Value(steeredWakeReplayKey{}).(*steeredWakeReplay); ok {
		replay.progressed = revived || rec.State == session.LifecycleRunning
	}
	_, err = al.processSteeredSystemWake(ctx, message)
	handed = err == nil
	return err
}
