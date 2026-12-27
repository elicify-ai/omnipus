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
func (al *AgentLoop) replayPostFinishWake(sessionID, messageID string) error {
	message, hold, err := al.preparePostFinishWake(sessionID, messageID)
	if err != nil || message == nil {
		return err
	}
	// The callers of replayPostFinishWake tell the helper's parent about a
	// failure, so the wake itself does not.
	ctx := context.WithValue(context.Background(), steeredWakeCallerReportsKey{}, true)
	if _, err = al.processSteeredSystemWake(ctx, *message); err != nil {
		hold.cancel()
	}
	return err
}

// preparePostFinishWake readies one durable result for a turn: it revives a
// terminal recipient and hands the result to a live turn when one accepts
// input. It returns the wake to process, with the external-conversation hold
// the caller must cancel if that wake fails, or no wake when the result was
// already acknowledged or handed to the live turn, or when the recipient's
// isolated copy is gone (the result then stays saved). On an error the hold is
// already cancelled and the result stays unacknowledged.
func (al *AgentLoop) preparePostFinishWake(sessionID, messageID string) (*bus.InboundMessage, *externalConversationReservation, error) {
	inbox := al.GetMessageInboxStore()
	lifecycle := al.GetSessionLifecycleStore()
	if inbox == nil || lifecycle == nil {
		return nil, nil, errors.New("steer: post-finish wake: messaging stores are not wired")
	}
	entries, err := inbox.Entries(sessionID)
	if err != nil {
		return nil, nil, fmt.Errorf("steer: post-finish wake: inspect inbox %q: %w", sessionID, err)
	}
	var durable *generated.SessionMessage
	for _, entry := range entries {
		if entry.Kind == session.InboxEntryMessage && entry.Message != nil && messageIDOf(*entry.Message) == messageID {
			durable = entry.Message
			break
		}
	}
	if durable == nil {
		return nil, nil, fmt.Errorf("steer: post-finish wake %q: durable inbox entry missing under %q", messageID, sessionID)
	}
	acked, err := deliverEntryIsAcked(inbox, sessionID, "", messageID)
	if err != nil {
		return nil, nil, fmt.Errorf("steer: post-finish wake %q: inspect acknowledgement: %w", messageID, err)
	}
	if acked {
		return nil, nil, nil
	}
	rec, err := lifecycle.Load(sessionID)
	if err != nil {
		return nil, nil, fmt.Errorf("steer: post-finish wake: load recipient %q: %w", sessionID, err)
	}
	if rec.Stopped() {
		return nil, nil, fmt.Errorf("steer: post-finish wake %q: recipient %q was stopped; entry remains unacknowledged", messageID, sessionID)
	}
	// Hold the retained external-CLI conversation (when the recipient has one)
	// before reviving, exactly as reviveStoppedSession does: this path revives a
	// terminal recipient too, and without the hold an already-started external
	// recipient would change generation before its conversation was known to
	// exist, and an unwinding completion could release the driver underneath the
	// woken turn. A recipient with no retained conversation refuses here, with the
	// entry left unacknowledged. The hold is the turn's to retire (beginExternalRun
	// or the end of that generation's turn); it is cancelled only on failure, or
	// when the copy turns out to be gone after the hold was taken: the deferred
	// cancel below runs on every return that does not hand the wake on.
	var externalHold *externalConversationReservation
	handed := false
	defer func() {
		if !handed {
			externalHold.cancel()
		}
	}()
	if rec.Terminal() {
		// #1979 FR-038: a helper whose isolated copy was removed, or of which
		// only part is left, is final: it is not revived, its record stays
		// finished and the result stays saved, unacknowledged. The rule is
		// the shared revival point's (finalEndRevivalRefusal and the removal
		// mark), decided now, not when the wake started: the copy can be
		// removed while the wake waits. Counted like any revival, so the run
		// end step keeps the copy while this one proceeds; the record is read
		// again under its write lock, in the revival's own mutation.
		if al.steering != nil {
			release, refused := al.steering.registerRevival(sessionID)
			defer release()
			if refused != nil {
				logPostFinishWakeCopyGone(sessionID, messageID)
				return nil, nil, nil
			}
		}
		hold, holdErr := al.reserveExternalConversation(sessionID, rec)
		if holdErr != nil {
			return nil, nil, fmt.Errorf("steer: post-finish wake %q: recipient %q: %w", messageID, sessionID, holdErr)
		}
		externalHold = hold
		copyStillThere := func(cur *session.LifecycleRecord) error { return finalEndRevivalRefusal(cur) }
		if _, reviveErr := al.steerCanceller().reviveWithExecution(context.Background(), sessionID,
			steer.Principal{Kind: steer.PrincipalKindAgent, ID: rec.AgentID}, nil, nil, copyStillThere); reviveErr != nil {
			if errors.Is(reviveErr, errHelperFinalEnd) {
				logPostFinishWakeCopyGone(sessionID, messageID)
				return nil, nil, nil
			}
			return nil, nil, fmt.Errorf("steer: post-finish wake: revive recipient %q: %w", sessionID, reviveErr)
		}
		al.clearRevivalFailure(sessionID)
		al.resetUnifiedMetaStatusActive(sessionID)
		rec, err = lifecycle.Load(sessionID)
		if err != nil {
			return nil, nil, fmt.Errorf("steer: post-finish wake: reload recipient %q: %w", sessionID, err)
		}
		externalHold.bind(rec.Generation, "")
	}
	content := deliverySummary(*durable)
	if ts := al.getActiveTurnState(sessionID); ts != nil && ts.IsAlive() {
		if enqueueErr := al.EnqueueSteeringWake(sessionID, rec.AgentID, sessionID, messageID,
			providers.Message{Role: "user", Content: content}); enqueueErr == nil {
			handed = true
			return nil, nil, nil
		} else if !errors.Is(enqueueErr, errSteeringScopeClosed) {
			return nil, nil, fmt.Errorf("steer: post-finish wake: enqueue live turn: %w", enqueueErr)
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
	handed = true
	return &message, externalHold, nil
}

// logPostFinishWakeCopyGone records why a saved result was not used: the
// helper's isolated copy is not usable (removed, being removed or only partly
// left), so the helper is not revived and the result stays saved. The parent
// is not told here.
func logPostFinishWakeCopyGone(sessionID, messageID string) {
	logger.InfoCF("agent", "steer: post-finish wake: copy not usable (removed, being removed or partly left), result kept, not used",
		map[string]any{"session_id": sessionID, "message_id": messageID})
}
