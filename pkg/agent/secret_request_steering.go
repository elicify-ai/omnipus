// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// secretWakeInput validates an internal wake without claiming delivery. The
// request/session/account binding is rechecked at actual consumption too.
func (al *AgentLoop) secretWakeInput(msg bus.InboundMessage) (secretrequest.Record, error) {
	reg := al.SecretRequests()
	if reg == nil {
		return secretrequest.Record{}, errors.New("secret continuation service is unavailable")
	}
	rec, err := reg.Get(inboundMetadata(msg, secretResumeMetadataKey), msg.GatewayUserID)
	if err != nil {
		return secretrequest.Record{}, err
	}
	if rec.Card.State != "submitted" || rec.ResumeStopped || rec.Card.SessionId != msg.AsyncTranscriptSessionID || rec.Card.ActingAgentId != msg.AsyncOriginAgentID {
		return secretrequest.Record{}, errors.New("secret continuation binding is unavailable")
	}
	return rec, nil
}

// enqueueLiveSecretWake uses the existing checked steering queue of an
// already-admitted helper. It never takes the human-helper revival shortcut.
func (al *AgentLoop) prepareSecretSteeredWake(ctx context.Context, msg *bus.InboundMessage, rec *session.LifecycleRecord, generation int) (*session.LifecycleRecord, int, bool, error) {
	if inboundMetadata(*msg, secretResumeMetadataKey) == "" {
		return rec, generation, false, nil
	}
	secretRecord, err := al.secretWakeInput(*msg)
	if err != nil {
		if al.noteVetoedSecretIntoFinishedRun(*msg, rec) {
			return rec, generation, true, nil
		}
		return rec, generation, false, err
	}
	msg.Content = secretrequest.ResumeMessage(secretRecord)
	if secretRestartStopped(rec) {
		if al.getActiveTurnState(rec.SessionID) != nil {
			return rec, generation, false, errors.New("restart interruption has not retired its execution yet")
		}
		rec, err = al.reviveSecretRestart(ctx, rec)
		if err != nil {
			return rec, generation, false, err
		}
		generation = rec.Generation
	}
	if rec.Stopped() {
		if al.secretRunRootFinished(rec.SessionID) {
			// #2181 B4 (F5-3): a cancelled or stopped task run never resumes,
			// so the retry line would mislead; the person gets the same
			// finished-task line instead, once per request.
			al.noteSecretIntoFinishedTaskChats(secretRecord.Card, rec.AgentID)
			return rec, generation, true, nil
		}
		return rec, generation, false, errors.New("secret continuation cannot resume a stopped session")
	}
	if generation != rec.Generation {
		return rec, generation, false, errors.New("secret continuation generation changed")
	}
	if rec.SteeredBy != nil && al.getActiveTurnState(rec.SessionID) != nil {
		return rec, generation, true, al.enqueueLiveSecretWake(secretRecord)
	}
	return rec, generation, false, nil
}

// noteVetoedSecretIntoFinishedRun picks the line the person sees when a
// person Stop or task cancel has vetoed an answered secret's continuation
// (Registry.Stop sets ResumeStopped, so secretWakeInput refuses the binding)
// and the run is no longer live under a finished task or plan root: the
// finished-task line once per request, as the F5-3 branch below gives an
// unvetoed continuation, never the retryable refusal (#2181 B4, founder
// Q1 A 2026-12-19, CA 13:56Z). It only chooses that line: the veto stays,
// nothing is claimed and no turn runs. Any other refusal keeps its error.
func (al *AgentLoop) noteVetoedSecretIntoFinishedRun(msg bus.InboundMessage, rec *session.LifecycleRecord) bool {
	reg := al.SecretRequests()
	if reg == nil || rec == nil || !rec.Stopped() && !rec.Terminal() {
		return false
	}
	secretRecord, err := reg.Get(inboundMetadata(msg, secretResumeMetadataKey), msg.GatewayUserID)
	if err != nil || !secretRecord.ResumeStopped || secretRecord.Card.State != "submitted" ||
		secretRecord.Card.SessionId != rec.SessionID || secretRecord.Card.SessionId != msg.AsyncTranscriptSessionID ||
		secretRecord.Card.ActingAgentId != msg.AsyncOriginAgentID {
		return false
	}
	if !al.secretRunRootFinished(rec.SessionID) {
		return false
	}
	al.noteSecretIntoFinishedTaskChats(secretRecord.Card, rec.AgentID)
	return true
}

func (al *AgentLoop) claimAdmittedSecretWake(id, sessionID string, ts *turnState) (bool, error) {
	if id == "" {
		return true, nil
	}
	rec, claimed, err := al.SecretRequests().ClaimResume(id, sessionID)
	if err != nil || !claimed {
		return claimed, err
	}
	ts.opts.UserMessage = secretrequest.ResumeMessage(rec)
	ts.userMessage = ts.opts.UserMessage
	return true, nil
}

func (al *AgentLoop) enqueueLiveSecretWake(rec secretrequest.Record) error {
	_, err := al.enqueueSteeringItemWithStatus(rec.Card.SessionId, rec.Card.ActingAgentId, steeringQueueItem{
		message:         providers.Message{Role: "user", Content: secretrequest.ResumeMessage(rec)},
		secretRequestID: rec.Card.RequestId,
	}, func() EnqueueStatus { return EnqueueStatusPostFinish })
	return err
}

func (al *AgentLoop) claimSecretSteeringInput(scope, id string) (providers.Message, bool, error) {
	reg := al.SecretRequests()
	if reg == nil {
		return providers.Message{}, false, errors.New("secret continuation service is unavailable")
	}
	rec, claimed, err := reg.ClaimResume(id, normalizeSteeringScope(scope))
	if err != nil || !claimed {
		return providers.Message{}, claimed, err
	}
	return providers.Message{Role: "user", Content: secretrequest.ResumeMessage(rec)}, true, nil
}

// queuedSecretWakeItems reads the items owned by THIS admitted execution. It
// neither borrows another generation's queue nor consumes before promotion.
func (al *AgentLoop) queuedSecretWakeItems(claim executionClaim) []steeringQueueItem {
	gate := al.steerAdmission()
	gate.mu.Lock()
	defer gate.mu.Unlock()
	entry, ok := gate.active[claim.SessionID]
	if !ok || entry.executionClaim() != claim {
		return nil
	}
	out := make([]steeringQueueItem, 0, len(entry.wakeInputs))
	for _, item := range entry.wakeInputs {
		if item.secretRequestID != "" {
			out = append(out, item)
		}
	}
	return out
}

// consumePromotedSecretWakes runs only after the usual live reservation and
// Stop checks. Reconstructed launch text is not re-injected for a secret-only
// wake; only the claimed reference messages enter the existing turn body.
func (al *AgentLoop) consumePromotedSecretWakes(ts *turnState, claim executionClaim, items []steeringQueueItem, hasOrdinaryInput bool) error {
	if len(items) == 0 {
		return nil
	}
	msgs, ids, _, err := al.consumeDequeuedSteeringResult(claim.SessionID, items)
	if err != nil {
		return err
	}
	if len(msgs) == 0 {
		return errors.New("secret continuation was already consumed")
	}
	if !hasOrdinaryInput {
		ts.opts.UserMessage, ts.userMessage, ts.opts.InputAlreadyArchived = "", "", false
	}
	ts.opts.UserInitiated = false
	ts.opts.InitialSteeringMessages = append(ts.opts.InitialSteeringMessages, msgs...)
	ts.opts.InitialSteeringCorrelationIDs = append(ts.opts.InitialSteeringCorrelationIDs, ids...)
	return nil
}

// secretRestartStopped is deliberately narrower than the general interrupted
// display predicate: only a durable Restart cause authorizes this exception.
func secretRestartStopped(rec *session.LifecycleRecord) bool {
	return rec != nil && rec.StopNote != nil && rec.StopNote.Cause == session.StopCauseRestart && (rec.Stopped() || rec.Terminal())
}

// reviveSecretRestart uses the established revival mutation with a live,
// atomic cause precondition. A later explicit Stop is never cleared.
func (al *AgentLoop) reviveSecretRestart(ctx context.Context, rec *session.LifecycleRecord) (*session.LifecycleRecord, error) {
	if !secretRestartStopped(rec) {
		return rec, nil
	}
	_, err := al.steerCanceller().reviveWithExecution(ctx, rec.SessionID, ownerWakeRevivalPrincipal, nil, nil, func(current *session.LifecycleRecord) error {
		if current == nil || current.Generation != rec.Generation || !secretRestartStopped(current) {
			return errors.New("secret continuation cannot override an explicit Stop or changed execution")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return al.GetSessionLifecycleStore().Load(rec.SessionID)
}

func secretResumeIDFromMessage(messageID string) string {
	const prefix = session.SecretResumeEntryPrefix
	if strings.HasPrefix(messageID, prefix) {
		return strings.TrimPrefix(messageID, prefix)
	}
	return ""
}

// secretFinishedTaskNotice is the chat line a person sees after supplying a
// secret into a run whose task has already finished (#2181 B4, CA 00:06Z
// condition (a)): never silence. It carries no secret value.
const secretFinishedTaskNotice = "Your secret is saved. This task has finished, so I can't ask you to approve " +
	"steps in it. To use the secret, start a new task."

// noteSecretIntoFinishedTask saves secretFinishedTaskNotice once in the run's
// chat and shows it to anyone watching. Reached only for a secret
// continuation whose turn applyTurnAttendance refused as a system wake into a
// finished task or plan root. A failed save is logged with ids only.
func (al *AgentLoop) noteSecretIntoFinishedTask(sessionID, requestID, agentID string) {
	al.noteSecretFinishedLine(sessionID, requestID, agentID, secretFinishedTaskNotice)
}

// noteSecretFinishedLine saves content once in sessionID's chat under the
// request's finished-task entry id and shows it to anyone watching.
func (al *AgentLoop) noteSecretFinishedLine(sessionID, requestID, agentID, content string) {
	entry := session.TranscriptEntry{
		ID: "secret-finished-task-" + requestID, Type: session.EntryTypeSystem, Role: "system",
		Content: content, AgentID: agentID, Timestamp: time.Now().UTC(),
	}
	var frame *generated.ReplayMessageFrame
	if store := al.ResolveSessionStore(sessionID); store == nil {
		logger.WarnCF("agent", "secret continuation into a finished task: the chat notice could not be saved",
			map[string]any{"session_id": sessionID, "request_id": requestID, "reason": "transcript store unavailable"})
	} else if written, err := store.AppendTranscriptOnce(sessionID, entry); err != nil {
		logger.WarnCF("agent", "secret continuation into a finished task: the chat notice could not be saved",
			map[string]any{"session_id": sessionID, "request_id": requestID, "error": err.Error()})
	} else if written {
		stamp := entry.Timestamp.Format(time.RFC3339Nano)
		frame = &generated.ReplayMessageFrame{
			Type: string(generated.WsFrameTypeReplayMessage), SessionId: sessionID,
			Id: &entry.ID, Role: entry.Role, Content: entry.Content, AgentId: &entry.AgentID, Timestamp: &stamp,
		}
	} else {
		return // already saved and shown in this chat by an earlier delivery of this continuation
	}
	al.emitEvent(EventKindError, EventMeta{SessionKey: sessionID, TracePath: "secret.resume"}, ErrorPayload{
		Stage: "secret_resume", Code: "secret_resume_task_finished", SessionID: sessionID,
		Message: content, ChatNotice: frame,
	})
}

// noteSecretIntoFinishedTaskChats shows secretFinishedTaskNotice in every
// chat the person can see the card in: the run's own session and, for a card
// raised in a child run, its root session, where the web app renders the card
// and the person pressed Save (#2181 B4, CA 03:33Z). Each chat keeps its own
// once-per-request entry, so a repeat delivery adds nothing to either chat.
// The root chat shows cards from many runs, so its copy names the task and
// the agent (#2181 B4, CA 05:58Z); the run chat keeps the bare line.
//
// When the run's task ended by a person's Stop (cancel reason
// stopped_by_user), no line is sent at all: the person is told only the
// task's status, nothing about the secret (#2181 F3, CA ruling 21 Dec 2026
// 16:51Z; founder 21 Dec 2026 16:16Z). Only the line is left out: each
// caller goes on exactly as it does after sending it, and no error is
// returned for the save.
//
// The line is sent only when the chain is read again and still names a
// finished task or plan root that no person stopped. Every caller has just
// seen that root finished, so a chain that no longer reads that way is a
// read failure (task, run, plan, session meta or lifecycle record), and no
// line is sent then either: fail closed (CA ruling 21 Dec 2026 21:05Z). The
// failure stays visible: classifySessionChain logs an unreadable ancestry
// at error level, and the skipped line is logged here with ids only.
func (al *AgentLoop) noteSecretIntoFinishedTaskChats(card generated.SessionStateSecretRequest, agentID string) {
	att := al.classifySessionChain(card.SessionId, "")
	if att.RootStoppedByPerson {
		logger.InfoCF("agent", "secret continuation into a task a person stopped: no finished-task line is sent",
			map[string]any{"session_id": card.SessionId, "request_id": card.RequestId})
		return
	}
	if att.ApprovalSessionID == "" || !att.RootFinished {
		logger.WarnCF("agent", "secret continuation into a finished task: its run could not be read again, so no finished-task line is sent",
			map[string]any{"session_id": card.SessionId, "request_id": card.RequestId, "cause": att.Cause})
		return
	}
	al.noteSecretIntoFinishedTask(card.SessionId, card.RequestId, agentID)
	if card.RootSessionId != nil && *card.RootSessionId != "" && *card.RootSessionId != card.SessionId {
		al.noteSecretFinishedLine(*card.RootSessionId, card.RequestId, agentID, al.secretRootChatNotice(card))
	}
}

// secretRootChatNotice is the root chat's copy of the finished-task line:
// `Task "<task title>" (<agent display name>): ` before the line. The display
// name is the one the card shows; the title is read from the run's task. If
// either cannot be read, the root chat gets the bare line (never no line) and
// the gap is logged with ids only.
func (al *AgentLoop) secretRootChatNotice(card generated.SessionStateSecretRequest) string {
	name := strings.TrimSpace(card.ActingAgentName)
	title, reason := "", "run session unreadable"
	if sessions := al.GetSessionStore(); sessions != nil {
		if meta, err := sessions.GetMeta(card.SessionId); err == nil && meta != nil && meta.TaskID != "" {
			reason = "task unreadable"
			if store := GetTaskStore(al); store != nil {
				if t, terr := store.Get(meta.TaskID); terr == nil && t != nil {
					title = flattenTaskTitle(strings.TrimSpace(t.Title))
					reason = "task has no title"
				}
			}
		} else if err == nil {
			reason = "run session names no task"
		}
	}
	if name == "" {
		reason = "card has no agent display name"
	}
	if name == "" || title == "" {
		logger.WarnCF("agent", "secret continuation into a finished task: the root chat gets the line without the task and agent names",
			map[string]any{"session_id": card.SessionId, "request_id": card.RequestId, "reason": reason})
		return secretFinishedTaskNotice
	}
	return "Task \"" + title + "\" (" + name + "): " + secretFinishedTaskNotice
}

// secretFinishedTaskCard reads the submitted card for the finished-task line.
// If the card cannot be read, the line still goes to the run's own chat and
// the failure is logged: the root chat is the only thing lost.
func (al *AgentLoop) secretFinishedTaskCard(sessionID, requestID, owner string) generated.SessionStateSecretRequest {
	fallback := generated.SessionStateSecretRequest{RequestId: requestID, SessionId: sessionID}
	reg := al.SecretRequests()
	if reg == nil {
		logger.WarnCF("agent", "secret continuation into a finished task: the card could not be read; the line goes to the run chat only",
			map[string]any{"session_id": sessionID, "request_id": requestID, "reason": "secret request service unavailable"})
		return fallback
	}
	rec, err := reg.Get(requestID, owner)
	if err != nil {
		logger.WarnCF("agent", "secret continuation into a finished task: the card could not be read; the line goes to the run chat only",
			map[string]any{"session_id": sessionID, "request_id": requestID, "error": err.Error()})
		return fallback
	}
	if rec.Card.SessionId != sessionID {
		logger.WarnCF("agent", "secret continuation into a finished task: the card belongs to another session; the line goes to the run chat only",
			map[string]any{"session_id": sessionID, "request_id": requestID})
		return fallback
	}
	return rec.Card
}

// flattenTaskTitle turns every line break and other control character in an
// agent-settable task title into one space, so a title cannot fake a second
// system line in the root chat (CA 06:16Z). Quotes and other text are kept.
func flattenTaskTitle(title string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, title)
}

// secretRunRootFinished reports whether sessionID belongs to a person-started
// task or plan run whose root has finished: the run a secret continuation can
// no longer serve (applyTurnAttendance would refuse its wake as well).
func (al *AgentLoop) secretRunRootFinished(sessionID string) bool {
	att := al.classifySessionChain(sessionID, "")
	return att.ApprovalSessionID != "" && att.RootFinished
}
