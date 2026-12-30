// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors
package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// errSteerUpwardDelivererNotWired is returned by every SteerUpwardDeliverer
// method until SetSteerAudienceDeps (steer_boundary.go) back-wires its
// *AgentLoop dependency. Callers reach this only if steering was never
// wired at all (a bare test AgentLoop, or a boot ordering bug).
var errSteerUpwardDelivererNotWired = errors.New("agent: steer: UpwardDeliverer not wired (SetSteerAudienceDeps was never called)")

// SteerAudienceResolver implements steer.AudienceResolver with I-5's real
// rule: ordinary_root -> the human user, steered -> the steering session,
// everything else -> none. D3 says answer none on any doubt, so a
// classifier error and every unrecognised class both fall to none rather
// than publishing.
type SteerAudienceResolver struct {
	// Classifier supplies the Class half of the answer (I-8 — see
	// steer_classify.go).
	Classifier steer.RecordClassifier
}

var _ steer.AudienceResolver = (*SteerAudienceResolver)(nil)

// NewSteerAudienceResolver returns an AudienceResolver backed by classifier.
func NewSteerAudienceResolver(classifier steer.RecordClassifier) *SteerAudienceResolver {
	return &SteerAudienceResolver{Classifier: classifier}
}

// Audience implements steer.AudienceResolver (I-5, real body): a steered
// session's audience is always its steering session; an ordinary root's is
// the user; every other class, an unreadable record, or a classifier error
// answers none — "any doubt" never falls back to the user (D3).
func (r *SteerAudienceResolver) Audience(ctx context.Context, sessionID string) (steer.Audience, steer.Class, error) {
	if r.Classifier == nil {
		return steer.AudienceNone, steer.ClassUnreadable, errors.New("steer: audience: no classifier configured")
	}
	class, err := r.Classifier.Classify(ctx, sessionID)
	if err != nil {
		return steer.AudienceNone, class, err
	}
	switch class {
	case steer.ClassOrdinaryRoot:
		return steer.AudienceUser, class, nil
	case steer.ClassSteered:
		return steer.AudienceSteeringSession, class, nil
	default:
		// damaged_child, legacy_delegate, unreadable, invalid_edge: no
		// audience at all (D3's "answers none on any doubt").
		return steer.AudienceNone, class, nil
	}
}

// SteerUpwardDeliverer implements steer.UpwardDeliverer (I-5, real body):
// the durable-inbox-then-wake path pkg/tools/message_parent.go already
// runs (Append -> WakeParent), made the ONLY upward path (landing order
// I-5's "Reuse" paragraph). Every turn Outcome maps onto an existing
// SessionMessage kind (I-5's table) — there is no second vocabulary.
type SteerUpwardDeliverer struct {
	// agentLoop supplies the lifecycle/inbox stores, the live-turn check,
	// the steering-queue enqueue and the wake transport. Back-wired by
	// SetSteerAudienceDeps (steer_boundary.go) — pkg/steer.Deps carries no
	// *AgentLoop reference, since pkg/steer imports nothing from pkg/agent
	// (landing order §2). Nil until wired; Deliver then refuses with
	// errSteerUpwardDelivererNotWired.
	agentLoop *AgentLoop
}

var _ steer.UpwardDeliverer = (*SteerUpwardDeliverer)(nil)

// NewSteerUpwardDeliverer returns an UpwardDeliverer with no *AgentLoop yet
// — SetSteerAudienceDeps back-wires it (landing order §7's "CP-0
// publication": this constructor's shape does not change across
// checkpoints, only what it is wired to).
func NewSteerUpwardDeliverer() *SteerUpwardDeliverer { return &SteerUpwardDeliverer{} }

// isTerminalOutcome reports whether o is one of the five turn outcomes I-5's
// table gives a deterministic `<child>:<gen>:final` id (a completion,
// success or not) — the pair the write-order/crash-repair guarantee (I-3,
// §7) covers.
func isTerminalOutcome(o steer.Outcome) bool {
	switch o {
	case steer.OutcomeFinalAnswer, steer.OutcomeEmptyAnswer,
		steer.OutcomeInterrupted, steer.OutcomeTimedOut, steer.OutcomeFailed:
		return true
	default:
		return false
	}
}

// outcomeAllowedKinds lists, per deliverable Outcome, every SessionMessage
// kind that may carry it. Most outcomes have exactly one kind. Two carry a
// second, because pkg/tools/message_parent.go::outcomeForKind deliberately
// maps them there (issue #1011 D1 — each pairing used to be refused):
//   - OutcomeCheckpoint also carries artifact (no dedicated Outcome: neither
//     terminal nor wake-eligible, exactly like checkpoint);
//   - OutcomeBlocker also carries a NON-final handback (mode=pause: wake-
//     eligible, not terminal). A final handback stays OutcomeFinalAnswer's
//     alone — it needs the terminal deterministic id Deliver stamps only for
//     terminal outcomes — and OutcomeFinalAnswer takes only a final one, so
//     a pause is never stamped final (boot_sweep.go::bootOutcome maps it to
//     OutcomeBlocker too); validateOutcomeMessage enforces the mode.
var outcomeAllowedKinds = map[steer.Outcome][]string{ //nolint:gochecknoglobals
	steer.OutcomeFinalAnswer:     {"handback"},
	steer.OutcomeEmptyAnswer:     {"error"},
	steer.OutcomeInterrupted:     {"error"},
	steer.OutcomeTimedOut:        {"error"},
	steer.OutcomeFailed:          {"error", "handback"},
	steer.OutcomeParkedQuestion:  {"question"},
	steer.OutcomeBlocker:         {"blocker", "handback"},
	steer.OutcomeGoalVerdict:     {"goal_status"},
	steer.OutcomeProgress:        {"progress"},
	steer.OutcomeCheckpoint:      {"checkpoint", "artifact"},
	steer.OutcomeLifecycleNotice: {"error"},
}

// validateOutcomeMessage rejects an UpwardEvent whose Outcome and message
// kind disagree (outcomeAllowedKinds). Error-kind outcomes additionally pin
// Fatal: true for the four terminal failures, false for a lifecycle notice.
// A handback must be final under OutcomeFinalAnswer and OutcomeFailed, and
// non-final under OutcomeBlocker. A final handback under OutcomeFailed is a
// task run a person stopped: the stop handback, not an error message (#2181
// F2, CA ruling 21 Dec 2026 16:51Z).
func validateOutcomeMessage(outcome steer.Outcome, class session.SessionMessageDeliveryClass, msg generated.SessionMessage) error {
	allowed, ok := outcomeAllowedKinds[outcome]
	if !ok {
		return fmt.Errorf("outcome %q has no deliverable message variant", outcome)
	}
	mismatch := fmt.Errorf("outcome %q does not match message kind %q (fatal=%v)", outcome, class.Kind, class.Fatal)
	if !slices.Contains(allowed, class.Kind) {
		return mismatch
	}
	switch class.Kind {
	case "error":
		if class.Fatal != (outcome != steer.OutcomeLifecycleNotice) {
			return mismatch
		}
	case "handback":
		hb, err := msg.AsSessionMessageHandback()
		if err != nil {
			return fmt.Errorf("outcome %q: decode handback: %w", outcome, err)
		}
		wantFinal := outcome == steer.OutcomeFinalAnswer || outcome == steer.OutcomeFailed
		if isFinal := hb.Mode == generated.SessionMessageHandbackModeFinal; isFinal != wantFinal {
			return fmt.Errorf("outcome %q does not match a handback with mode %q", outcome, hb.Mode)
		}
	}
	return nil
}

// subagentMessageKindForOutcome maps an I-5 turn Outcome onto the
// generated.SubagentMessageFrame.Kind value for ADR-091 D7/I-4's persisted
// side-panel status line — narration/report content only (progress,
// checkpoint, blocker, a goal verdict). Lifecycle TRANSITIONS (parked,
// completed, failed, ...) are subagent_state's job
// (subagentStateForOutcome), matching the WP-B spec's own AS-2 sequence
// ("subagent_message(progress)" for a progress report vs.
// "subagent_state(needs_input)" for a park — never
// "subagent_message(question)"). Empty return means "no subagent_message
// for this outcome."
//
// ADR-091 fix lane RX-HANG: steer.OutcomeLifecycleNotice used to return ""
// here too — paired with subagentStateForOutcome ALSO returning "" for the
// same outcome, the side panel showed literally nothing when a steered
// child exhausted its tool-iteration budget, on top of the parent never
// even being woken (message_inbox.go's classifyEnvelope, fixed
// separately). "error" is the correct kind, not a new invented one: it is
// the underlying SessionMessage's OWN discriminator
// (completionMessage/steer_completion.go builds this outcome as a kind
// "error", fatal:false SessionMessage) and is already a valid member of
// SubagentMessageFrame.Kind's enum (contracts/components/schemas/
// SubagentMessageFrame.yaml) — no contract change needed. The frame's Text
// carries deliverySummary's existing generic "error" formatting, which
// renders the message's own failureReason text (the
// "max_tool_iterations: ..." notice), so the panel shows plainly that the
// tool-step budget was exhausted, not a bare unexplained ping.
func subagentMessageKindForOutcome(o steer.Outcome) string {
	switch o {
	case steer.OutcomeProgress:
		return "progress"
	case steer.OutcomeCheckpoint:
		return "checkpoint"
	case steer.OutcomeBlocker:
		return "blocker"
	case steer.OutcomeGoalVerdict:
		return "goal_status"
	case steer.OutcomeLifecycleNotice:
		return "error"
	default:
		return ""
	}
}

// subagentStateForOutcome maps an I-5 turn Outcome onto the
// generated.SubagentStateFrame.State value for ADR-091 D7/I-4's persisted
// side-panel status — every outcome that represents a LIFECYCLE transition
// this lane can observe from Deliver alone (a park, or a terminal
// disposition). Mid-flight transitions this lane cannot observe
// (queued -> running, a Stop) are not covered here — see this lane's final
// report. Empty return means "no subagent_state for this outcome."
//
// ADR-091 fix lane RX-HANG: deliberately still "" for
// steer.OutcomeLifecycleNotice, unlike subagentMessageKindForOutcome above.
// The state value would be session.LifecycleRunning — the record's own
// nextState for this outcome — but steer_frames.go::deliverSubagentState
// keys its persisted frame id purely on (originCallID, childRec.Generation,
// state): "<call_id>:<generation>:state:running". That is the EXACT SAME
// id steer_launcher.go's dispatch path already wrote once, at the moment
// this same child first went queued->running, for this same generation —
// so a second `running` ping here would silently collide and be dropped by
// AppendTranscriptStrict's id-dedupe (Deliver's own doc comment above),
// not actually reach the panel. subagentMessageKindForOutcome's "error"
// message (a fresh, nanosecond-id'd frame every time) is what makes the
// panel show something for this outcome; adding a guaranteed-dropped state
// ping here would only be dead code. A real per-notice "running-idle"
// state distinct from ordinary "running" would need a new
// SubagentStateFrame.state enum value and a non-colliding id scheme —
// out of this lane's owned files (steer_frames.go).
func subagentStateForOutcome(o steer.Outcome) string {
	switch o {
	case steer.OutcomeParkedQuestion:
		return string(session.LifecycleNeedsInput)
	case steer.OutcomeFinalAnswer:
		return string(session.LifecycleCompleted)
	case steer.OutcomeEmptyAnswer, steer.OutcomeFailed:
		return string(session.LifecycleFailed)
	case steer.OutcomeInterrupted, steer.OutcomeTimedOut:
		return string(session.LifecycleStopped)
	default:
		return ""
	}
}

// subagentStateForDelivery is subagentStateForOutcome for one delivered
// message: a final handback under OutcomeFailed is a task run a person
// stopped (validateOutcomeMessage, #2181 F2), and its side-panel state is
// the child's own landed lifecycle state, stopped — the state the panel
// already uses for a cancelled helper (span-frames' cancelled end) — not
// failed (#2181 S-6, CA ruling 21 Dec 2026 21:05Z). The outcome itself stays
// OutcomeFailed. Every other delivery keeps subagentStateForOutcome.
func subagentStateForDelivery(o steer.Outcome, kind string) string {
	if o == steer.OutcomeFailed && kind == "handback" {
		return string(session.LifecycleStopped)
	}
	return subagentStateForOutcome(o)
}

// deliverOwnerKey resolves the durable inbox owner key (D16) exclusively
// from the authoritative I-1 SteeredBy edge.
func deliverOwnerKey(rec *session.LifecycleRecord) string {
	if rec == nil {
		return ""
	}
	return strings.TrimSpace(rec.SteeringSessionID())
}

// deliverEntryIsAcked reports whether messageID is a genuinely ACKNOWLEDGED
// entry under ownerKey (Finding C, above) — the durable signal that
// distinguishes "a previous delivery ran this one to completion" from "this
// exact content happens to already be in the inbox", which a mere Append
// dedup cannot tell apart. Built entirely on MessageInboxStore.Drain's own
// documented contract ("Drain returns up to maxMessages UNACKED messages"),
// no new pkg/session surface: a message still present in Drain's output is
// still unacked; one Drain no longer returns is acked (or never existed,
// which Deliver's caller cannot reach here since res.MessageID was the id
// Append itself just resolved).
func deliverEntryIsAcked(inbox *session.MessageInboxStore, ownerKey, childSessionID, messageID string) (bool, error) {
	_, unacked, err := unackedDeliverEntry(inbox, ownerKey, childSessionID, messageID)
	return !unacked, err
}

// unackedDeliverEntry returns the stored, still-unacknowledged entry for
// messageID. A deduplicated Append keeps the FIRST stored content, so a
// re-delivery wakes with that stored entry, never with the newer caller's
// bytes the inbox did not keep.
func unackedDeliverEntry(inbox *session.MessageInboxStore, ownerKey, childSessionID, messageID string) (generated.SessionMessage, bool, error) {
	cursor := ""
	for {
		msgs, next, more, err := inbox.Drain(ownerKey, childSessionID, cursor, session.DefaultInboxUnackedMax)
		if err != nil {
			return generated.SessionMessage{}, false, err
		}
		for _, m := range msgs {
			if messageIDOf(m) == messageID {
				return m, true, nil
			}
		}
		if !more || next == cursor {
			return generated.SessionMessage{}, false, nil
		}
		cursor = next
	}
}

// messageIDOf extracts the message_id field common to every SessionMessage
// variant via the same JSON round-trip pkg/session/message_inbox.go's own
// envelope peek uses internally, without importing that unexported helper.
func messageIDOf(msg generated.SessionMessage) string {
	raw, err := msg.MarshalJSON()
	if err != nil {
		return ""
	}
	var envelope struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return ""
	}
	return envelope.MessageID
}

// withDeterministicMessageID returns msg with its MessageId field
// overwritten to id. Only the two SessionMessage kinds a terminal Outcome
// ever maps to (handback, error) need this — every other kind's id is
// caller-supplied and left untouched.
func withDeterministicMessageID(msg generated.SessionMessage, id string) (generated.SessionMessage, error) {
	kind, err := msg.Discriminator()
	if err != nil {
		return msg, fmt.Errorf("steer: deliver: discriminator: %w", err)
	}
	switch kind {
	case "handback":
		v, aerr := msg.AsSessionMessageHandback()
		if aerr != nil {
			return msg, aerr
		}
		v.MessageId = id
		var out generated.SessionMessage
		if ferr := out.FromSessionMessageHandback(v); ferr != nil {
			return msg, ferr
		}
		return out, nil
	case "error":
		v, aerr := msg.AsSessionMessageError()
		if aerr != nil {
			return msg, aerr
		}
		v.MessageId = id
		var out generated.SessionMessage
		if ferr := out.FromSessionMessageError(v); ferr != nil {
			return msg, ferr
		}
		return out, nil
	default:
		return msg, nil
	}
}

// deliverySummary renders a short human-readable summary for the wake's
// content field, extending pkg/tools/message_parent.go's
// summarizeForWake with the two kinds only a turn-outcome event (never the
// message_parent tool) ever produces: error and goal_status. artifact is
// rendered too, so its paths and note reach the side-panel line (#1011).
func deliverySummary(msg generated.SessionMessage) string {
	kind, _ := msg.Discriminator()
	switch kind {
	case "handback":
		if v, err := msg.AsSessionMessageHandback(); err == nil {
			return fmt.Sprintf("A delegated session handed back (%s): %s", v.Mode, v.ResultSoFar)
		}
	case "question":
		if v, err := msg.AsSessionMessageQuestion(); err == nil {
			return fmt.Sprintf("A delegated session is asking: %s", v.Text)
		}
	case "blocker":
		if v, err := msg.AsSessionMessageBlocker(); err == nil {
			return fmt.Sprintf("A delegated session reported a %s-severity blocker: %s", v.Severity, v.Text)
		}
	case "error":
		if v, err := msg.AsSessionMessageError(); err == nil {
			// Non-fatal first: the helper is still running, so the message
			// is a notice, whatever its text says.
			if !v.Fatal {
				return fmt.Sprintf("A delegated session sent a notice: %s", v.Text)
			}
			// Task completion notices have no child-to-parent direction.
			// A helper's error must keep its introduction even if its text imitates this notice.
			if v.Direction == "" && !v.UntrustedOrigin && strings.HasPrefix(v.Text, scheduledFailureNoticePrefix) {
				return v.Text
			}
			// #2181 A4: a worker's "Blocked: ..." claim travels as a fatal
			// message but is not an error; it is introduced as a stop, with
			// the worker's own reason. Every other error keeps its wording.
			if strings.HasPrefix(v.Text, "Blocked: ") {
				return fmt.Sprintf("A delegated session stopped: %s", v.Text)
			}
			return fmt.Sprintf("A delegated session reported an error: %s", v.Text)
		}
	case "goal_status":
		if v, err := msg.AsSessionMessageGoalStatus(); err == nil {
			text := fmt.Sprintf("A delegated session's goal verdict: %s", v.Condition)
			if v.Evidence != nil {
				for _, evidence := range *v.Evidence {
					if evidence.Note != nil && strings.TrimSpace(*evidence.Note) != "" {
						text += "\n" + *evidence.Note
					}
				}
			}
			return text
		}
	case "artifact":
		if v, err := msg.AsSessionMessageArtifact(); err == nil {
			out := "A delegated session shared artifacts: " + strings.Join(v.Paths, ", ")
			if v.Note != nil && strings.TrimSpace(*v.Note) != "" {
				out += " (" + *v.Note + ")"
			}
			return out
		}
	}
	return "A delegated session sent a message."
}

// Deliver implements steer.UpwardDeliverer (I-5, real body). See the type
// doc comment above for the reuse statement; the write order below (Append
// first, terminal lifecycle write elsewhere — I-3/WP-A) is I-5's own
// "Write order for a terminal outcome" paragraph.
func (d *SteerUpwardDeliverer) Deliver(ctx context.Context, event steer.UpwardEvent) (steer.Delivery, error) {
	al := d.agentLoop
	if al == nil {
		return steer.Delivery{}, errSteerUpwardDelivererNotWired
	}
	if event.Outcome == steer.OutcomeWaitingChildren {
		// I-5's table: "nothing yet" — the parent's handback is written
		// later, by the LAST child's own completion once the subtree is
		// quiet. A caller reaching Deliver with this outcome is a misuse.
		return steer.Delivery{}, fmt.Errorf("steer: deliver: outcome %q produces no upward event", event.Outcome)
	}

	lifecycle := al.GetSessionLifecycleStore()
	inbox := al.GetMessageInboxStore()
	if lifecycle == nil || inbox == nil {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: session-messaging stores not configured")
	}

	childRec, err := lifecycle.Load(event.ChildSessionID)
	if err != nil {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: load child %q: %w", event.ChildSessionID, err)
	}
	ownerKey := strings.TrimSpace(event.RecipientSessionID)
	if ownerKey == "" {
		ownerKey = deliverOwnerKey(childRec)
	}
	if ownerKey == "" {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: child %q has no steering session (no edge)", event.ChildSessionID)
	}

	msg := event.Message
	class, classErr := session.ClassifySessionMessage(msg)
	if classErr != nil {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: classify message: %w", classErr)
	}
	if matchErr := validateOutcomeMessage(event.Outcome, class, msg); matchErr != nil {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: %w", matchErr)
	}
	if isTerminalOutcome(event.Outcome) {
		generation := childRec.Generation
		if event.Generation != 0 {
			if event.Generation != childRec.Generation {
				return steer.Delivery{}, fmt.Errorf("steer: deliver: child %q generation changed from %d to %d",
					event.ChildSessionID, event.Generation, childRec.Generation)
			}
			generation = event.Generation
		}
		id := fmt.Sprintf("%s:%d:final", event.ChildSessionID, generation)
		msg, err = withDeterministicMessageID(msg, id)
		if err != nil {
			return steer.Delivery{}, fmt.Errorf("steer: deliver: stamp deterministic id: %w", err)
		}
	}

	return d.publishUpward(ctx, al, lifecycle, inbox, ownerKey, childRec, event, msg, class)
}

// publishUpward is the shared append→dedupe→frames→wake tail of every
// upward delivery: Deliver (after its guards and terminal id stamp) and the
// restricted committed-outbox path (deliverCommittedOutboxFinal) both end
// here, so a committed final's retry cannot drift from a first delivery.
func (d *SteerUpwardDeliverer) publishUpward(
	ctx context.Context,
	al *AgentLoop,
	lifecycle *session.LifecycleStore,
	inbox *session.MessageInboxStore,
	ownerKey string,
	childRec *session.LifecycleRecord,
	event steer.UpwardEvent,
	msg generated.SessionMessage,
	class session.SessionMessageDeliveryClass,
) (delivery steer.Delivery, retErr error) {
	var pendingRowError error
	defer func() { retErr = errors.Join(retErr, pendingRowError) }()
	// Q1=A (#984 follow-up): the producer's explicit suppression overrides the
	// class's wake-eligibility. A suppressed event keeps EVERY other property
	// of a wake-eligible delivery — frames, dedupe fall-through semantics,
	// ack tracking — except the wake itself; see UpwardEvent.SuppressWake.
	wakeEligible := class.WakeEligible && !event.SuppressWake && !isMetGoalMessage(msg)

	// SFH-04: the row's repair payload is retained BEFORE the inbox entry can
	// be polled, so a crash after a poll consumes the result still leaves the
	// lasting event row recoverable by boot (no second turn for the repair).
	if wakeEligible {
		if err := al.preRetainUpwardHelperEvent(childRec, ownerKey, msg); err != nil {
			return steer.Delivery{}, fmt.Errorf("steer: deliver: retain event row source: %w", err)
		}
	}
	var res *session.AppendResult
	var appendErr error
	if isSystemFinal(ctx) && isTerminalOutcome(event.Outcome) {
		// The completion tail's committed final (publishCommittedFinal or
		// the boot committed-outbox pass): bounded by the hand-back
		// contract, not the child-send cap.
		res, appendErr = inbox.AppendSystemFinal(ownerKey, msg)
	} else {
		res, appendErr = inbox.Append(ownerKey, msg)
	}
	if appendErr != nil {
		return steer.Delivery{}, al.recordNotDelivered(lifecycle, ownerKey, childRec, class.Kind, appendErr)
	}
	if steerUpwardAfterInboxAppendTestHook != nil {
		// Crash-injection seam: the inbox entry is durable and pollable here.
		if hookErr := steerUpwardAfterInboxAppendTestHook(ownerKey, res.MessageID); hookErr != nil {
			return steer.Delivery{}, hookErr
		}
	}

	// Finding C (ADR-091 fix lane 1, CRITICAL): a deterministic duplicate at
	// Append ONLY means this exact content already exists in the inbox — it
	// does NOT mean a previous delivery's downstream effects (the frames,
	// the wake) ever actually ran. boot_sweep.go::unacknowledged reads a
	// still-pending entry straight OUT of the inbox and hands it back to
	// this same Deliver unchanged, so Deduped is true BY CONSTRUCTION for
	// every entry boot recovery can find — the short-circuit below used to
	// make that re-delivery a total no-op: the wake never fired, and
	// because Deliver returns err == nil, no operator notice either. A
	// worker that finished right before a restart left its parent stalled
	// on every subsequent boot too, contradicting this file's own retired
	// claim that "a wake failure is never fatal — the boot re-nudge covers
	// it" (the boot re-nudge did not cover it).
	//
	// The short-circuit is legitimate ONLY when the stored entry is
	// genuinely ACKED (a real previous delivery ran to completion and the
	// recipient consumed it) or the message was never wake-eligible to
	// begin with. A still-unacked, wake-eligible duplicate falls through to
	// the SAME frames + wake path a first delivery takes — safe to repeat:
	// deliverSubagentMessage/State/End's frame ids are deterministic and
	// AppendTranscriptStrict rejects (id-dedupes) a repeat write.
	// Earlier rows this child still owes (possibly to OTHER recipients) are
	// retried, but their failure never blocks this recipient's own delivery:
	// one chat's failed row write must not cost another chat its outcome. The
	// payloads stay retained for boot and the next delivery, and the failure
	// is reported where it happens (ARCH-5 / PW-D18).
	if err := al.repairHelperEvents(childRec.SessionID); err != nil {
		logger.ErrorCF("agent", "steer: deliver: retained event rows still pending repair; delivering this outcome anyway",
			map[string]any{"session_id": childRec.SessionID, "recipient": ownerKey, "error": err.Error()})
	}
	if err := al.repairGoalOutcome(childRec.SessionID); err != nil {
		var pending *helperEventRowPendingError
		if !errors.As(err, &pending) {
			return steer.Delivery{}, fmt.Errorf("steer: deliver: repair goal rows: %w", err)
		}
		pendingRowError = err
	}
	if res.Deduped {
		shortCircuit := !wakeEligible
		if !shortCircuit {
			stored, unacked, ackedErr := unackedDeliverEntry(inbox, ownerKey, event.ChildSessionID, res.MessageID)
			if ackedErr != nil {
				return steer.Delivery{}, fmt.Errorf("steer: deliver: check acknowledgement: %w", ackedErr)
			}
			shortCircuit = !unacked
			if unacked {
				// The saved wake input must match the one entry the inbox kept.
				msg = stored
			}
		}
		if shortCircuit {
			disposition := "not_eligible"
			if wakeEligible {
				disposition = "already_consumed"
			}
			return steer.Delivery{MessageID: res.MessageID, Outcome: steer.DeliveryStoredNotWoken, Disposition: disposition}, nil
		}
	}

	// ADR-091 D7/I-4: the parent's side-panel status line, persisted as an
	// event in the parent's OWN transcript so it survives a reload
	// (steer_frames.go). Best-effort — see deliverSubagentMessage/State's
	// own doc comments for why a failure here never fails Deliver itself.
	// A monitoring recipient (U6, FR-020) that is not the child's real parent
	// gets the inbox entry and the wake only: no fake child row in its panel and
	// no Stop over a tree it does not own.
	realParent := ownerKey == deliverOwnerKey(childRec)
	if kind := subagentMessageKindForOutcome(event.Outcome); realParent && kind != "" {
		if event.Outcome == steer.OutcomeCheckpoint || event.Outcome == steer.OutcomeBlocker {
			// Each allowed kind (outcomeAllowedKinds: checkpoint/artifact,
			// blocker/handback) is a SubagentMessageFrame kind, so an
			// artifact or a pause handback shows as itself (#1011).
			kind = class.Kind
		}
		al.deliverSubagentMessage(ownerKey, childRec, kind, deliverySummary(msg), nil)
	}
	if state := subagentStateForDelivery(event.Outcome, class.Kind); realParent && state != "" {
		al.deliverSubagentState(ownerKey, childRec, state, nil)
	}
	if realParent && isTerminalOutcome(event.Outcome) {
		al.deliverSubagentEnd(ownerKey, childRec, event.Outcome)
	}

	if !wakeEligible {
		return steer.Delivery{MessageID: res.MessageID, Outcome: steer.DeliveryStoredNotWoken, Disposition: "not_eligible"}, nil
	}
	return d.wakeOwnerOrStore(ctx, al, lifecycle, ownerKey, childRec, event, msg, res)
}

// steerCommittedFinalRef names ONE committed final the boot delivery pass is
// authorized to publish. deliverCommittedOutboxFinal re-reads the protected
// tuple from the lifecycle journal under the session's lock and refuses
// unless this identity matches it exactly — a public Deliver call with a
// guessed Generation or an arbitrary inbox id can never reach publication
// through this path.
type steerCommittedFinalRef struct {
	SessionID       string
	Generation      int
	CommitID        string
	MessageID       string
	ParentSessionID string
	Outcome         string
	PayloadHash     string
}

// committedOutboxPublisher is the RESTRICTED internal delivery path for an
// already-committed final (D2/D8.1) — the only way a terminal event whose
// generation is older than the session's current tail may be published, and
// only after the lifecycle store itself verifies the commit's provenance
// under its per-session lock. The public Deliver keeps its generation guard
// for every ordinary (uncommitted) event; that guard is deliberately NOT
// relaxed. Implemented by *SteerUpwardDeliverer; the boot delivery pass
// type-asserts it and falls back to plain Deliver for a deliverer that does
// not provide the restricted path.
type committedOutboxPublisher interface {
	deliverCommittedOutboxFinal(ctx context.Context, ref steerCommittedFinalRef) (steer.Delivery, error)
}

var _ committedOutboxPublisher = (*SteerUpwardDeliverer)(nil)

// deliverCommittedOutboxFinal publishes ONE store-committed final —
// including a historical generation behind a newer-generation RESUME — and
// is the authorized historical-G publication path (D2 "Discovery after a
// newer-generation RESUME", D8.1 pass two). Order of defense:
//
//  1. Provenance under the lifecycle store's per-session lock: the exact
//     committed tuple must exist and match every ref field. The lock is
//     released before any parent append or wake — none is held across them.
//  2. Payload integrity on the store's own bytes: SHA-256 must equal the
//     protected payload_hash before anything decodes, appends or wakes.
//  3. Message identity: the committed bytes already carry the deterministic
//     replay id; this path stamps nothing and publishes the store's bytes.
//  4. Edge consistency: the CURRENT steering edge must still name the
//     committed parent.
//
// Every refusal is a visible error the caller surfaces; the commit stays
// pending. G's own metadata moves only through the delivery-only writer
// (LifecycleStore.UpdateFinalDelivery) in the caller — the current G+1
// record's state, generation and identity are never touched here, and no
// LifecycleRecord is written behind the newer generation.
func (d *SteerUpwardDeliverer) deliverCommittedOutboxFinal(ctx context.Context, ref steerCommittedFinalRef) (steer.Delivery, error) {
	al := d.agentLoop
	if al == nil {
		return steer.Delivery{}, errSteerUpwardDelivererNotWired
	}
	lifecycle := al.GetSessionLifecycleStore()
	inbox := al.GetMessageInboxStore()
	if lifecycle == nil || inbox == nil {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: session-messaging stores not configured")
	}

	// progress/revision/retired are the publisher's CAS inputs; this
	// deliverer reads only the protected tuple — the blanks are deliberate.
	//nolint:dogsled // see above
	commit, _, _, _, err := lifecycle.CommittedFinalDelivery(ref.SessionID, ref.Generation, ref.CommitID)
	if err != nil {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: committed outbox provenance for %q generation %d commit %q: %w",
			ref.SessionID, ref.Generation, ref.CommitID, err)
	}
	if commit.MessageID != ref.MessageID || commit.ParentSessionID != ref.ParentSessionID ||
		commit.Outcome != ref.Outcome || commit.PayloadHash != ref.PayloadHash {
		return steer.Delivery{}, fmt.Errorf(
			"steer: deliver: committed outbox %q generation %d commit %q identity does not match the protected tuple (message_id %q parent %q outcome %q hash %q) — publication refused (D2)",
			ref.SessionID, ref.Generation, ref.CommitID,
			commit.MessageID, commit.ParentSessionID, commit.Outcome, commit.PayloadHash)
	}
	if len(commit.Payload) == 0 {
		return steer.Delivery{}, fmt.Errorf(
			"steer: deliver: committed outbox %q generation %d commit %q carries no payload bytes — publication refused (D2)",
			ref.SessionID, ref.Generation, ref.CommitID)
	}
	if computed := fmt.Sprintf("%x", sha256.Sum256(commit.Payload)); computed != commit.PayloadHash {
		return steer.Delivery{}, fmt.Errorf(
			"steer: deliver: committed outbox %q generation %d commit %q payload hash %s does not match the protected payload_hash %s — publication refused (D2)",
			ref.SessionID, ref.Generation, ref.CommitID, computed, commit.PayloadHash)
	}

	// The committed bytes are the ONLY bytes this path publishes.
	var msg generated.SessionMessage
	if decodeErr := msg.UnmarshalJSON(commit.Payload); decodeErr != nil {
		return steer.Delivery{}, fmt.Errorf(
			"steer: deliver: committed outbox %q generation %d commit %q payload does not decode: %w — publication refused (D2)",
			ref.SessionID, ref.Generation, ref.CommitID, decodeErr)
	}
	if stamped := messageIDOf(msg); stamped != commit.MessageID {
		return steer.Delivery{}, fmt.Errorf(
			"steer: deliver: committed outbox %q generation %d commit %q payload carries message_id %q, want the committed %q — publication refused (D2)",
			ref.SessionID, ref.Generation, ref.CommitID, stamped, commit.MessageID)
	}
	class, classErr := session.ClassifySessionMessage(msg)
	if classErr != nil {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: classify committed message: %w", classErr)
	}
	if outcomeErr := validateOutcomeMessage(steer.Outcome(commit.Outcome), class, msg); outcomeErr != nil {
		return steer.Delivery{}, fmt.Errorf(
			"steer: deliver: committed outbox %q generation %d commit %q: %w — publication refused (D2)",
			ref.SessionID, ref.Generation, ref.CommitID, outcomeErr)
	}

	childRec, err := lifecycle.Load(ref.SessionID)
	if err != nil {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: load child %q: %w", ref.SessionID, err)
	}
	ownerKey := deliverOwnerKey(childRec)
	if ownerKey == "" {
		return steer.Delivery{}, fmt.Errorf("steer: deliver: child %q has no steering session (no edge)", ref.SessionID)
	}
	if ownerKey != commit.ParentSessionID {
		return steer.Delivery{}, fmt.Errorf(
			"steer: deliver: child %q steering edge names parent %q but the committed final names %q — publication refused (D2)",
			ref.SessionID, ownerKey, commit.ParentSessionID)
	}

	// Frames and spans key on the generation this final belongs to — the
	// historical G, never the current tail: a G-keyed end frame must not be
	// mislabeled onto G+1 (where it would also collide with G+1's own future
	// end frame and silently swallow it via AppendTranscriptStrict's id
	// dedupe). Everything else about the record is shared.
	historical := *childRec
	historical.Generation = commit.Generation

	event := steer.UpwardEvent{
		ChildSessionID: ref.SessionID,
		Generation:     commit.Generation,
		Outcome:        steer.Outcome(commit.Outcome),
		Message:        msg,
	}
	// Boot re-delivery of a committed final: the same system author as the
	// completion tail (withSystemFinal), never a child send.
	return d.publishUpward(withSystemFinal(ctx), al, lifecycle, inbox, ownerKey, &historical, event, msg, class)
}

// wakeOwnerOrStore resolves the steering session's own record and either
// queues the wake into its live turn, notifies it asynchronously, or leaves
// the already-durably-stored entry unwoken — the second half of Deliver,
// reached only once the message is appended and confirmed wake-eligible.
func (d *SteerUpwardDeliverer) wakeOwnerOrStore(
	ctx context.Context,
	al *AgentLoop,
	lifecycle *session.LifecycleStore,
	ownerKey string,
	childRec *session.LifecycleRecord,
	event steer.UpwardEvent,
	msg generated.SessionMessage,
	res *session.AppendResult,
) (steer.Delivery, error) {
	reason, helperEvent := upwardWakeDetails(childRec, msg)
	if reason == "" {
		return steer.Delivery{MessageID: res.MessageID, Outcome: steer.DeliveryStoredNotWoken}, nil
	}
	body, err := al.upwardModelInput(childRec, msg, ownerKey, res.MessageID)
	if err != nil {
		return steer.Delivery{}, err
	}
	publishKind, _ := msg.Discriminator()
	delivery, err := al.WakeSession(withUpwardWakeSource(ctx, childRec.SessionID, publishKind, helperEvent), ownerKey, reason, res.MessageID, body)
	if errors.Is(err, errWakeRecipientUnavailable) {
		reportUndeliveredWake("steer: deliver: recipient unavailable", event, ownerKey, childRec.Generation, delivery.Delivery)
		return delivery.Delivery, nil
	}
	return delivery.Delivery, err
}

// steerUpwardAfterInboxAppendTestHook simulates a crash right after an upward
// message became durable in the recipient's inbox (SFH-04). Nil in production.
var steerUpwardAfterInboxAppendTestHook func(recipient, messageID string) error

// steerUpwardDelivererAfterLiveTurnCheckTestHook is a deterministic seam for
// the IsAlive-to-enqueue boundary. It is nil in production.
var steerUpwardDelivererAfterLiveTurnCheckTestHook func(sessionID string, generation int)
