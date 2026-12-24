// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// boot_sweep.go implements the ADR-053 §5 boot sweep / crash-recovery layer
// (FR-117/FR-118/FR-119/FR-147/FR-193, acceptance G-13, conformance "§5 boot
// sweep", invariants INV-7/INV-9). It runs ONCE at gateway boot, folded into
// the same single pass as the plan engine's bootReconcile (N-15 — one sweep,
// not two).
//
// The sweep reconciles persisted non-terminal sessions that have no live
// runtime turn (which, at the moment a fresh process boots, is all of them —
// no goroutine from a prior process can still be running a turn) to
// failed(interrupted) within a configurable budget, carrying its last
// checkpoint + undelivered messages and emitting a session.failed hook so
// plan recovery and idle settlement re-arm. Three INV-9 exemptions keep a
// legitimately-idle session from being swept:
//
//  1. a parked needs_input session that is still reconstructable
//     (isNeedsInputReconstructable re-evaluated AT BOOT, R§8.6 — the stored
//     needs_input.reconstructable hint is never the authority); and
//  2. a paused plan-owner session whose plan is durably
//     plan_phase=awaiting_supervision (C1/FR-147), resolved via the named
//     plan<->owner-session linkage (session.LifecycleRecord.OwnsPlanID ->
//     plan.Plan.PlanPhase), NOT via owner_scope (which is `human` for a
//     top-level owner and cannot itself identify the plan); and
//  3. a standing root (standingRootExemptFromSweep, ADR-093 D3): a
//     top-level conversation that stays usable on its CURRENT generation —
//     a restart must not mark an open chat unusable (the restart bug this
//     branch fixes). Revival of a stopped or terminal root happens only
//     through a later human message or a parent follow-up, never through
//     this sweep.
//
// The durable C1 fix (this wave's other half, in plan_engine.go) persists
// last_unmet_terminal_signature on the plan record; bootReconcile rehydrates
// the in-memory F2 gate from it BEFORE this sweep runs, so an unchanged
// awaiting-correction plan is NOT re-judged at boot (INV-7 preserved across
// INV-9). This file is the session side of that reconciliation.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// BootSweepResult records the outcome of one boot sweep pass for observability
// and test assertions.
type BootSweepResult struct {
	// Scanned is the count of non-terminal sessions the sweep considered.
	Scanned int
	// SweptToFailed lists the session IDs marked failed(interrupted).
	SweptToFailed []string
	// PreservedNeedsInput lists reconstructable parked needs_input sessions
	// left alone (exemption a / FR-119).
	PreservedNeedsInput []string
	// PreservedAwaitingCorrection lists paused plan-owner sessions whose plan
	// is durably awaiting_supervision, left alone (exemption b / FR-147).
	PreservedAwaitingCorrection []string
	// RebaselinedGoals lists in-flight goals quiesced/re-baselined for a
	// trigger-semantics change (N-15).
	RebaselinedGoals []string
}

// SteerBootRecovery is ADR-091's boot operation. Its collaborators are the
// published pkg/steer package boundaries, so production and the
// reboot fixture execute the same code against reopened durable stores.
type SteerBootRecovery struct {
	Lifecycle      *session.LifecycleStore
	Sessions       *session.UnifiedStore
	Inbox          *session.MessageInboxStore
	Classifier     steer.RecordClassifier
	Deliverer      steer.UpwardDeliverer
	OperatorNotice func(message string)
	// BootEpoch carries this process's already-minted boot epoch store: the
	// same instance the gateway minted at startup (steer.Deps.BootEpoch).
	// Recovery must read the writing boot from it, never mint, reopen or
	// substitute another counter. The gateway's boot hook wires it; the
	// restart-note writer reads its current epoch once before taking the record lock.
	BootEpoch *session.BootEpochStore
}

type bootSessionMessageEnvelope struct {
	MessageID string `json:"message_id"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	Fatal     bool   `json:"fatal"`
	Mode      string `json:"mode"`
}

// Run classifies every lifecycle/session record before applying boot
// consequences. Per-record damage is surfaced and skipped so one corrupt
// session never prevents the gateway from starting or the remaining sessions
// from recovering.
func (r *SteerBootRecovery) Run(ctx context.Context) error {
	if r == nil || r.Lifecycle == nil || r.Sessions == nil || r.Inbox == nil || r.Classifier == nil {
		return errors.New("agent: steer boot recovery: stores and classifier must be configured")
	}
	noticed := make(map[string]bool)
	notice := func(key, message string) {
		if noticed[key] {
			return
		}
		noticed[key] = true
		if r.OperatorNotice != nil {
			r.OperatorNotice(message)
		}
	}

	// The indexed List path is the published I-9 warm-up trigger. The key is
	// deliberately impossible as a real session id; the result is irrelevant,
	// while IndexReport below is the durable diagnostic this operation consumes.
	if _, err := r.Lifecycle.List(session.LifecycleFilter{SteeringSessionID: "__adr091_boot_warm__"}); err != nil {
		return fmt.Errorf("agent: steer boot recovery: warm lifecycle index: %w", err)
	}
	for _, unreadable := range r.Lifecycle.IndexReport().Unreadable {
		notice("unreadable:"+unreadable.ID, fmt.Sprintf(
			"session %s refused at boot: lifecycle record unreadable: %v", unreadable.ID, unreadable.Err))
	}

	ids, err := r.sessionIDs()
	if err != nil {
		return err
	}
	var refusals []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		// I-9 currently distinguishes a load error from a missing record, but
		// LifecycleStore.Load reports an all-malformed existing JSONL file as
		// ErrLifecycleNotFound. The file's existence disambiguates that case at
		// this consumer boundary so it is still refused and operator-visible.
		if r.Lifecycle.Exists(id) {
			if _, loadErr := r.Lifecycle.Load(id); loadErr != nil {
				notice("unreadable:"+id, fmt.Sprintf("session %s refused at boot: lifecycle record unreadable: %v", id, loadErr))
				continue
			}
		}
		class, classifyErr := r.Classifier.Classify(ctx, id)
		if classifyErr != nil {
			notice("unreadable:"+id, fmt.Sprintf("session %s refused at boot: lifecycle record unreadable: %v", id, classifyErr))
			continue
		}
		switch class {
		case steer.ClassOrdinaryRoot:
			// A no-edge create_task root retains event rows for its captured
			// recipients; repair them here too (delivery-only, no wake/resume).
			r.repairRetainedRows(id, false, notice)
			if err := r.recoverOrdinaryRoot(id, notice); err != nil {
				refusals = append(refusals, err)
			}
		case steer.ClassSteered:
			r.recoverIsolationEnd(ctx, id, notice) // #1979: a run end the restart cut short
			if err := r.recoverSteered(ctx, id, notice); err != nil {
				refusals = append(refusals, err)
			}
		case steer.ClassLegacyDelegate, steer.ClassDamagedChild, steer.ClassInvalidEdge, steer.ClassUnreadable:
			r.noticeRefusedOnce(id, fmt.Sprintf("session %s refused at boot: classification %s", id, class), notice)
		default:
			notice("refused:"+id, fmt.Sprintf("session %s refused at boot: unknown classification %q", id, class))
		}
	}

	// D8.1 pass two: retry publication of every pending committed final,
	// across ALL generations, even when the session's current tail is a newer
	// working G+1 (D2/D8.5/D8.9). Delivery-only — the pass never stops a
	// session, starts a turn, or writes a LifecycleRecord; the automatic boot
	// stop of an uncommitted current run (D8.3 stopped(restart)) is the
	// separate pass one this follows. A scan-level consistency error (an
	// orphan envelope fails the whole store's scan, D2) is surfaced through
	// the operator notice and never blocks the gateway from starting — the
	// same posture the sweep itself follows for per-record damage; per-item
	// failures are noticed inside the pass and stay retryable.
	if err := r.runFinalDeliveryPass(ctx); err != nil {
		notice("final-delivery-scan", fmt.Sprintf("committed-final delivery pass failed: %v", err))
	}
	return errors.Join(refusals...)
}

// bootRefusalNoticeDir is the folder, inside the lifecycle store's own
// directory, that keeps one marker per session whose boot refusal the operator
// has already been told about (#2181 A6). Both lifecycle scans (this file's
// sessionIDs and LifecycleStore.scanSessionIDs) skip directories, so the
// folder is never read as a session record.
const bootRefusalNoticeDir = "boot-refusal-notices"

// noticeRefusedOnce sends a session's boot-refusal notice once across boots
// (#2181 A6, CA ruling 17:50Z: one notice, then stop). The marker holds the
// notice text; a later boot that would send the SAME text for the session
// sends nothing, and a different text (the classification changed) is sent
// and replaces the marker. The marker is written after the notice. Faults
// never hide a notice: an unreadable marker sends the notice again, and a
// marker that cannot be written means the next boot repeats it; both are
// logged at Warn.
func (r *SteerBootRecovery) noticeRefusedOnce(id, message string, notice func(key, message string)) {
	dir := filepath.Join(r.Lifecycle.Dir(), bootRefusalNoticeDir)
	marker := filepath.Join(dir, id)
	prev, err := os.ReadFile(marker)
	switch {
	case err == nil && string(prev) == message:
		return
	case err != nil && !errors.Is(err, os.ErrNotExist):
		logger.WarnCF("agent", "steer boot recovery: refusal-notice marker unreadable; noticing again",
			map[string]any{"session_id": id, "error": err.Error()})
	}
	notice("refused:"+id, message)
	if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
		logger.WarnCF("agent", "steer boot recovery: refusal-notice marker folder not created; the next boot repeats the notice",
			map[string]any{"session_id": id, "error": mkErr.Error()})
		return
	}
	if wErr := fileutil.WriteFileAtomic(marker, []byte(message), 0o600); wErr != nil {
		logger.WarnCF("agent", "steer boot recovery: refusal-notice marker not saved; the next boot repeats the notice",
			map[string]any{"session_id": id, "error": wErr.Error()})
	}
}

func (r *SteerBootRecovery) sessionIDs() ([]string, error) {
	ids := make(map[string]struct{})
	entries, err := os.ReadDir(r.Lifecycle.Dir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("agent: steer boot recovery: list lifecycle records: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".jsonl") || strings.HasPrefix(name, ".tmp-") {
			continue
		}
		ids[strings.TrimSuffix(name, ".jsonl")] = struct{}{}
	}
	metas, err := r.Sessions.ListSessions()
	if err != nil {
		return nil, fmt.Errorf("agent: steer boot recovery: list session metadata: %w", err)
	}
	for _, meta := range metas {
		if meta != nil && meta.ID != "" {
			ids[meta.ID] = struct{}{}
		}
	}
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func (r *SteerBootRecovery) recoverSteered(ctx context.Context, id string, notice func(string, string)) (err error) {
	var toolErr error
	defer func() { err = errors.Join(toolErr, err) }()
	rec, err := r.Lifecycle.Load(id)
	if err != nil || rec == nil {
		notice("load:"+id, fmt.Sprintf("steered session %s refused at boot: %v", id, err))
		return nil
	}
	// C5 (ADR-20260928 Correction, 2026-10-04) pass one — the CURRENT RUN's
	// recovery, before any parent wake: a steered record mid-flight at boot
	// (queued or running, no accepted stop fence) is stopped NOW, whatever
	// the historical replay below finds. An older notice's replay outcome —
	// delivered, failed, or not yet attempted — never gates this stop, and
	// the stop never starts a run (D8.5 kept). The landing is D8.3's
	// automatic stop: cause restart, its transition ledgered beside the note
	// (Correction C3), its direct-parent notice discovered from that ledger
	// history by the replay below. A record carrying a CURRENT-GENERATION
	// fence is NOT stopped here: the accepted stop's own landing is W3b's
	// boot reconciliation, reported pending below — never fabricated twice.
	//
	// An accepted Stop of the current generation whose fence never reached
	// the record is likewise not replaced by a restart stop: the boot
	// finisher (FinishUnfinishedStopIntents, run after this recovery) lands
	// that ORIGINAL control — its cause, actor and sequence (D6 QA1).
	pendingStop, pendingErr := r.acceptedStopPending(rec)
	if pendingErr != nil {
		notice("stop-intents:"+id, fmt.Sprintf("session %s accepted Stop controls unreadable at boot: %v", id, pendingErr))
		return pendingErr
	}
	if rec.ExecutionID != nil && r.BootEpoch != nil && rec.ExecutionID.BootSeq == r.BootEpoch.Current() &&
		(rec.State == session.LifecycleRunning || rec.State == session.LifecycleQueued) {
		// A repeated repair pass in this process must not interrupt the native
		// continuation this same boot already admitted.
		r.recoverStoppedChildNotice(ctx, rec, notice)
		return nil
	}
	// A prior-boot execution died with the process, so its running tool-call
	// records are settled to interrupted whatever the stop arms below decide.
	if rec.ExecutionID != nil && !rec.Terminal() && (r.BootEpoch == nil || r.BootEpoch.Current() == 0 || rec.ExecutionID.BootSeq < r.BootEpoch.Current()) &&
		(rec.State == session.LifecycleRunning || rec.State == session.LifecycleQueued || rec.State == session.LifecycleNeedsInput) {
		toolErr = r.interruptRunningToolCalls(id, notice)
	}
	stopLandedByBoot := false
	var interruptedErr error
	if !pendingStop && !rec.Terminal() && rec.State != session.LifecycleNeedsInput &&
		(rec.State == session.LifecycleRunning || rec.State == session.LifecycleQueued) &&
		(rec.Stop == nil || rec.Stop.Generation != rec.Generation) {
		if err := r.failInterrupted(rec); err != nil {
			interruptedErr = err
			notice("interrupted-write:"+id, fmt.Sprintf("session %s restart stop refused at boot: %v", id, err))
		} else if fresh, loadErr := r.Lifecycle.Load(id); loadErr != nil || fresh == nil {
			// The stop write itself succeeded, but its landing cannot be
			// confirmed on the record. Say so visibly and keep
			// stopLandedByBoot false: a stale pre-stop record is never proof
			// the boot stop landed. Processing continues on the stale copy —
			// the fields the replay and the interrupted arm read (session
			// id, generation, parent edge, agent) are untouched by the stop
			// landing, and the arm's own failInterrupted re-reads under the
			// record lock.
			notice("interrupted-reload:"+id, fmt.Sprintf("session %s interrupted transition landed but the record could not be re-read (%v); continuing on the stale pre-stop record — the boot stop's landing is unconfirmed", id, loadErr))
		} else {
			rec = fresh
			stopLandedByBoot = true
		}
	}
	// Stopped-child notices retry from the control ledger's LANDED history
	// (stopped_notice.go::recoverStoppedChildNotice) — including after a
	// same-generation RESUME cleared the active note (founder Q2=A). C5:
	// this replay is pass two, independent of pass one — its outcome never
	// suppresses the current-run stop above, and a replay failure stays
	// visibly pending and retried. A stop accepted but not yet landed
	// publishes nothing and is reported pending — finishing the fence at
	// boot is W3b's reconciliation. For a record THIS boot just stopped, the
	// call still runs the replay (the fresh restart stop's notice and every
	// older untaken one ring here); its true must not short-circuit the
	// interrupted arm below, which finishes D8.3's parent notification for
	// the run this restart interrupted.
	if !pendingStop && interruptedErr == nil {
		// Resume admission (or its visible refusal) precedes the one restart
		// wake. The immutable restart row is still sourced from the ledger.
		if r.resumeRestartHelper(ctx, rec, notice) {
			ctx = context.WithValue(ctx, restartContinuationKey{}, restartContinuation{
				sessionID: rec.SessionID, generation: rec.Generation, stopSeq: rec.StopNote.Seq,
			})
		}
	}
	r.repairRetainedRows(id, true, notice)
	stopNoticeRecovered := r.recoverStoppedChildNotice(ctx, rec, notice)
	if interruptedErr != nil {
		// Historical replay is independent, but cannot erase a refused current
		// stop or authorize the legacy fatal final and a second write attempt.
		return interruptedErr
	}
	if stopNoticeRecovered && !stopLandedByBoot {
		return nil
	}
	if pendingStop || (rec.Stop != nil && rec.Stop.Generation == rec.Generation) {
		// A current-generation Stop is durable (fenced, or accepted and left
		// to the finisher). Do not deliver or re-wake any pending entry; it
		// waits for Revive to mint a newer generation.
		r.ackConsumed(ctx, rec, notice)
		return nil
	}

	messages := r.unacknowledged(rec, notice)
	finalID := fmt.Sprintf("%s:%d:final", rec.SessionID, rec.Generation)
	final, hasFinal := findBootMessage(messages, finalID)
	finalHandled := false
	// D2: the record's own tail commit is the only publication authority for
	// the tail generation. A committed final always sits on a terminal record
	// line, so a non-terminal tail never carries one — an inbox final on a
	// non-terminal record is the phantom case D8.5 refuses.
	committedForTail := rec.FinalDelivery != nil && rec.FinalDelivery.Generation == rec.Generation
	if !rec.Terminal() && hasFinal {
		// D2/D8.5: an inbox final alone is never a lifecycle winner.
		// finishFromFinal refuses the promotion (commit-based reconciliation);
		// the inconsistent record is reported visibly and the id is not
		// consumed — neither re-delivered from inbox presence nor promoted.
		// The record's own boot consequence below (today the legacy
		// interrupted landing; D8.3's stopped(restart) is W3b's) proceeds.
		if err := r.finishFromFinal(rec, final); err != nil {
			notice("repair-record:"+id, fmt.Sprintf("session %s terminal-record repair failed: %v", id, err))
			return nil
		}
		notice("phantom-final:"+id, fmt.Sprintf("session %s has inbox final %s without a matching committed lifecycle/outbox outcome — not promoted, not re-woken (D8.5)", id, finalID))
		finalHandled = true
	} else if rec.Terminal() && !hasFinal {
		if committedForTail {
			// The committed payload is the only publishable bytes for this
			// generation (D2: the published bytes are the committed exact
			// upward message) — the delivery pass below publishes it; a
			// transcript rebuild here could only diverge from the commit.
			finalHandled = true
		} else {
			message, outcome, buildErr := r.terminalMessage(rec)
			if buildErr != nil {
				notice("repair-message:"+id, fmt.Sprintf("session %s terminal-inbox repair failed: %v", id, buildErr))
				return nil
			}
			r.deliver(ctx, rec, outcome, message, notice)
			finalHandled = true
			messages = append(messages, message)
		}
	}

	if !rec.Terminal() && rec.State != session.LifecycleNeedsInput {
		if rec.State == session.LifecycleStopped && !stopLandedByBoot {
			// ADR-20260928 D8 (founder decision, 2026-10-04): a helper that is
			// already stopped stays stopped across a restart. The restart
			// marks nothing failed, rewrites no stop note, and sends no old
			// "interrupted:"/"timeout:" fatal to the parent — and nothing here
			// re-wakes a stopped helper; it waits for Revive. A stopped
			// record that still reaches this arm leaves exactly as it stands.
			// A record THIS boot just stopped (C5's pre-stop above) never
			// reaches this arm: stopLandedByBoot excludes it here, and the
			// stopLandedByBoot return below skips the interrupted fatal —
			// its parent notice already went out through
			// recoverStoppedChildNotice above.
			return nil
		}
		for _, message := range messages {
			if envelope, envErr := decodeBootMessage(message); finalHandled && envErr == nil && envelope.MessageID == finalID {
				// The refused phantom id (or the commit-owned id) is not
				// re-woken from inbox presence (D2: do not consume the id).
				continue
			}
			r.deliverIfUnconsumed(ctx, rec, message, notice)
		}
		if stopLandedByBoot {
			// C5 (ADR-20260928 Correction, 2026-10-04): pass one above already
			// stopped THIS run — landed the ledgered restart stop and, through
			// recoverStoppedChildNotice, delivered its stop notice to the
			// direct parent. The "interrupted: gateway restarted while
			// session was running" fatal would be a second, contradictory
			// verdict on a run the restart already accounted for, and the
			// failInterrupted call below could only write nothing (the record
			// already sits in the stopped state that same function landed).
			// Leave the record stopped and return; the parent has been told.
			return nil
		}
		message, buildErr := interruptedBootMessage(rec)
		outcome := steer.OutcomeInterrupted
		if buildErr == nil && rec.State == session.LifecycleStopped && currentGenerationTimeoutStop(rec) {
			// Retained for the timeout-stopped shape: the D8 guard above now
			// returns a stopped record before this point, so this reroute
			// only fires if that guard's shape ever changes. It keeps the
			// retained stop cause picking the notice — the restart
			// interrupted nothing, the lifetime budget ended the run — and
			// delivering it with the "timeout:" text keeps bootOutcome's
			// OutcomeTimedOut classification live for this message.
			message, outcome, buildErr = terminalErrorBootMessage(rec)
		}
		if buildErr != nil {
			notice("interrupted-message:"+id, fmt.Sprintf("session %s interrupted message failed: %v", id, buildErr))
		} else {
			r.deliver(ctx, rec, outcome, message, notice)
		}
		if err := r.failInterrupted(rec); err != nil {
			notice("interrupted-write:"+id, fmt.Sprintf("session %s restart stop refused at boot: %v", id, err))
			return err
		}
		return nil
	}

	for _, message := range messages {
		if envelope, envErr := decodeBootMessage(message); finalHandled && envErr == nil && envelope.MessageID == finalID {
			continue
		}
		if committedForTail && rec.FinalDelivery != nil {
			if envelope, envErr := decodeBootMessage(message); envErr == nil && envelope.MessageID == rec.FinalDelivery.MessageID {
				// The tail commit's final is the delivery pass's replay: its
				// re-wake must record commit-joined delivery facts, so this
				// legacy re-nudge never double-wakes it (D8.1 pass two).
				continue
			}
		}
		r.deliverIfUnconsumed(ctx, rec, message, notice)
	}
	return nil
}

func (r *SteerBootRecovery) unacknowledged(rec *session.LifecycleRecord, notice func(string, string)) []generated.SessionMessage {
	if rec.SteeredBy == nil {
		return nil
	}
	var all []generated.SessionMessage
	cursor := ""
	for {
		messages, next, more, err := r.Inbox.Drain(rec.SteeredBy.SteeringSessionID, rec.SessionID, cursor, session.DefaultInboxUnackedMax)
		if err != nil {
			notice("inbox:"+rec.SessionID, fmt.Sprintf("session %s inbox recovery failed: %v", rec.SessionID, err))
			return all
		}
		all = append(all, messages...)
		if !more || next == cursor {
			return all
		}
		cursor = next
	}
}

func (r *SteerBootRecovery) consumedIDs(parentID string) (map[string]bool, error) {
	entries, err := r.Sessions.ReadTranscript(parentID)
	if err != nil {
		return nil, err
	}
	consumed := make(map[string]bool)
	for _, entry := range entries {
		if id, ok := strings.CutPrefix(strings.TrimSpace(entry.Content), "consumed "); ok && id != "" {
			consumed[id] = true
		}
	}
	return consumed, nil
}

// instructionArchived reports whether the child session's durable context
// archive already holds the instruction this inbox message carried. The
// consumed marker on the steering (parent) transcript is written AT DEQUEUE
// (steering.go::consumeDequeuedSteeringResult), while the instruction only
// reaches the child's context archive inside the turn iteration
// (window_runtime.go::appendWindowMessage, keyed by steer_reconstruct.go's
// SessionKey = rec.SessionID). A crash in between leaves the marker without
// the archived line, so the marker alone is NOT proof of delivery: recovery
// acknowledges a consumed entry only when the archive holds a user-role line
// whose content equals steer_audience.go::deliverySummary of the SAME inbox
// message — the exact text the live wake injects. An empty summary never
// counts as archived.
func (r *SteerBootRecovery) instructionArchived(ctx context.Context, rec *session.LifecycleRecord, message generated.SessionMessage) (bool, error) {
	summary := deliverySummary(message)
	if strings.TrimSpace(summary) == "" {
		return false, nil
	}
	archive, err := r.Sessions.ReadArchive(ctx, rec.SessionID)
	if err != nil {
		return false, err
	}
	for _, line := range archive {
		if line.Role == "user" && line.Content == summary {
			return true, nil
		}
	}
	return false, nil
}

// ackConsumed acknowledges unacknowledged inbox entries whose consumed marker
// is on the steering transcript AND whose instruction is verifiably in the
// child's context archive. A marker whose instruction never reached the
// archive (the crash gap) is left unacknowledged — the next deliverIfUnconsumed
// pass re-delivers it. An archive read failure is surfaced through the notice
// path and acknowledges nothing.
func (r *SteerBootRecovery) ackConsumed(ctx context.Context, rec *session.LifecycleRecord, notice func(string, string)) {
	if rec.SteeredBy == nil {
		return
	}
	consumed, err := r.consumedIDs(rec.SteeredBy.SteeringSessionID)
	if err != nil {
		notice("transcript:"+rec.SessionID, fmt.Sprintf("session %s consumed-marker read failed: %v", rec.SessionID, err))
		return
	}
	for _, message := range r.unacknowledged(rec, notice) {
		envelope, envErr := decodeBootMessage(message)
		if envErr != nil || !consumed[envelope.MessageID] {
			continue
		}
		archived, archErr := r.instructionArchived(ctx, rec, message)
		if archErr != nil {
			notice("archive:"+rec.SessionID, fmt.Sprintf("session %s instruction archive read failed: %v", rec.SessionID, archErr))
			continue
		}
		if !archived {
			continue
		}
		if err := r.Inbox.Ack(rec.SteeredBy.SteeringSessionID, []string{envelope.MessageID}); err != nil {
			notice("ack:"+envelope.MessageID, fmt.Sprintf("session %s consumed inbox entry %s could not be acknowledged: %v", rec.SessionID, envelope.MessageID, err))
		}
	}
}

func (r *SteerBootRecovery) deliverIfUnconsumed(ctx context.Context, rec *session.LifecycleRecord, message generated.SessionMessage, notice func(string, string)) {
	envelope, err := decodeBootMessage(message)
	if err != nil {
		notice("message:"+rec.SessionID, fmt.Sprintf("session %s has unreadable inbox message: %v", rec.SessionID, err))
		return
	}
	if envelope.Kind == "error" && !envelope.Fatal && rec.State != session.LifecycleNeedsInput {
		owned, noticeErr := r.landedStopNoticeOwnsReplay(rec, message)
		if noticeErr != nil {
			notice("message:"+rec.SessionID, fmt.Sprintf("session %s stopped-notice replay refused: %v", rec.SessionID, noticeErr))
			return
		}
		if owned {
			// recoverStoppedChildNotice already attempted the ledger-backed
			// replay. Its publisher owns routing, rings and the taken check;
			// a generic error replay would ring twice or invent a terminal
			// verdict. Its failures were surfaced and remain retryable.
			return
		}
	}
	consumed, err := r.consumedIDs(rec.SteeredBy.SteeringSessionID)
	if err != nil {
		notice("transcript:"+rec.SessionID, fmt.Sprintf("session %s consumed-marker read failed: %v", rec.SessionID, err))
		return
	}
	if consumed[envelope.MessageID] {
		// The marker alone is not delivery: it is written at dequeue, before
		// the instruction reaches the child's durable context archive. Require
		// the archived instruction (a user-role line carrying deliverySummary
		// of THIS message) before acknowledging; a read failure surfaces and
		// acknowledges nothing. Marker without the archived line is the crash
		// gap — fall through and deliver once.
		archived, archErr := r.instructionArchived(ctx, rec, message)
		if archErr != nil {
			notice("archive:"+rec.SessionID, fmt.Sprintf("session %s instruction archive read failed: %v", rec.SessionID, archErr))
			return
		}
		if archived {
			if err := r.Inbox.Ack(rec.SteeredBy.SteeringSessionID, []string{envelope.MessageID}); err != nil {
				notice("ack:"+envelope.MessageID, fmt.Sprintf("session %s consumed inbox entry %s could not be acknowledged: %v", rec.SessionID, envelope.MessageID, err))
			}
			return
		}
	}
	class, classErr := session.ClassifySessionMessage(message)
	if classErr != nil {
		notice("message:"+rec.SessionID, fmt.Sprintf("session %s has unreadable inbox message: %v", rec.SessionID, classErr))
		return
	}
	if !class.WakeEligible {
		return
	}
	r.deliver(ctx, rec, bootOutcome(envelope), message, notice)
}

func (r *SteerBootRecovery) deliver(ctx context.Context, rec *session.LifecycleRecord, outcome steer.Outcome, message generated.SessionMessage, notice func(string, string)) {
	envelope, _ := decodeBootMessage(message)
	handled, _, receiptErr := r.bootWakeHandled(steerParentSessionID(rec), envelope.MessageID)
	if receiptErr != nil {
		notice("deliver:"+envelope.MessageID, fmt.Sprintf("session %s wake %s receipt could not be checked: %v", rec.SessionID, envelope.MessageID, receiptErr))
		return
	}
	if handled {
		return
	}
	if r.Deliverer == nil {
		notice("deliver:"+envelope.MessageID, fmt.Sprintf("session %s wake %s not delivered: upward deliverer is not configured", rec.SessionID, envelope.MessageID))
		return
	}
	event := steer.UpwardEvent{ChildSessionID: rec.SessionID, Outcome: outcome, Message: message}
	delivery, err := r.Deliverer.Deliver(ctx, event)
	if err != nil {
		notice("deliver:"+envelope.MessageID, fmt.Sprintf("session %s wake %s not delivered: %v", rec.SessionID, envelope.MessageID, err))
		return
	}
	// A genuine boot retry failure still gets both an error and an operator
	// notice. A consumed result or intentional hold is not such a failure:
	// storage, model consumption and wake publication are distinct facts.
	reportUndeliveredWake("steer: boot recovery", event, steerParentSessionID(rec), rec.Generation, delivery)
	if delivery.Outcome == steer.DeliveryStoredNotWoken && !delivery.ExpectedNoWake() {
		if class, cerr := session.ClassifySessionMessage(message); cerr != nil || class.WakeEligible {
			notice("deliver:"+envelope.MessageID, fmt.Sprintf(
				"session %s wake %s was stored but its steering session was NOT woken — it will not learn of this outcome until it is nudged by hand",
				rec.SessionID, envelope.MessageID))
		}
	}
}

// finishFromFinal is ADR-20260928 D2/D8.5's refusal seam: an inbox final
// alone is NEVER a lifecycle winner. Promotion requires the matching
// lifecycle/outbox commit, and a committed final always sits on a terminal
// record line (the commit boundary writes terminal state AND the tuple in
// one mutation) — so a non-terminal tail can never present a matching
// commit, and the only legal repair of a committed-but-unpublished final is
// PUBLICATION through the delivery pass (boot_final_delivery.go), never a
// record rewrite from inbox presence. The inconsistent record is reported
// visibly by the caller and the id is not consumed; the record's own boot
// consequence proceeds. Pinned by TestBoot984_FinishFromFinal_
// InboxFinalAloneCannotPromoteOrEndGoal (goal_followup_984_test.go).
func (r *SteerBootRecovery) finishFromFinal(rec *session.LifecycleRecord, message generated.SessionMessage) error {
	if _, err := decodeBootMessage(message); err != nil {
		return err
	}
	// Refusal is unconditional. Promotion would require the matching
	// committed outbox tuple on the record itself, and a committed final
	// always sits on a terminal record line (the commit boundary writes
	// terminal state AND the tuple in one mutation) — so a non-terminal
	// tail can never present a matching commit, and a terminal one needs no
	// rewrite. The only legal repair of a committed-but-unpublished final
	// is PUBLICATION through the delivery pass
	// (boot_final_delivery.go::runFinalDeliveryPass), never a record
	// rewrite from inbox presence. The caller reports the inconsistent
	// record visibly and the id is not consumed.
	return nil
}

// failInterrupted lands D8.3's automatic restart stop on a record the
// restart interrupted mid-flight (queued/running, or a standing root whose
// needs_input prompt was lost with the process). Correction C3 applies
// to this landing like to any other: the fence-less transition is appended
// to the control ledger IN THE SAME lock hold that writes the stop note —
// allocated the next monotonic stop sequence, identifying the interrupted
// run's execution — so the restart stop's direct-parent notice is discovered
// from ledger history (Correction C5's pass two) and survives a later RESUME
// clearing the note. A ledger failure refuses the whole landing (the
// mutation errors, nothing persists): a stop whose history cannot be
// recorded must not land note-only, because the note-derived notice fallback
// is retired. The next boot retries the stop.
func (r *SteerBootRecovery) failInterrupted(rec *session.LifecycleRecord) error {
	var writingBootSeq uint64
	if r.BootEpoch != nil {
		writingBootSeq = r.BootEpoch.Current()
	}
	err := r.Lifecycle.Mutate(rec.SessionID, func(current *session.LifecycleRecord) error {
		if current == nil {
			bootRestartStopDebug(rec, "missing_record")
			return session.ErrLifecycleNotFound
		}
		if current.Terminal() || (current.Stop != nil && current.Stop.Generation == current.Generation) {
			bootRestartStopDebug(current, "terminal_or_current_stop_fence")
			return errRestartStopUnchanged
		}
		if current.State == session.LifecycleStopped {
			bootRestartStopDebug(current, "already_stopped")
			// Already-stopped arm (ADR-20260928 D8, founder decision
			// 2026-10-04): the record's run ended BEFORE the restart, so the
			// restart interrupted nothing. The record stays stopped exactly
			// as it stands — never failed(interrupted) or failed(timeout),
			// its retained stop note untouched (a timeout cause stays
			// timeout, a stop cause stays stop). This arm writes nothing and
			// exists so a stopped record can never fall through to the
			// mid-flight arm below and have a restart stop fabricated over
			// its real one (D8.5). recoverSteered's D8 guard already keeps
			// stopped records away from this call; the arm is the same rule
			// restated at the writer, for any future caller.
			return errRestartStopUnchanged
		}
		if rec.SteeredBy == nil {
			allowed, guardErr := r.ordinaryRestartStopAllowedLocked(rec, current)
			if guardErr != nil {
				return guardErr
			}
			if !allowed {
				return errRestartStopUnchanged
			}
		}
		if writingBootSeq == 0 {
			bootRestartStopDebug(current, "missing_writing_epoch")
			return fmt.Errorf("steer: boot: restart stop for %q refused: missing current writing boot epoch", current.SessionID)
		}
		// Mid-flight arm (D8.3/F0929-3): the restart interrupted a LIVE
		// run, so the child lands an ordinary, non-terminal stop — never
		// failed(interrupted) — carrying the restart stop note; no
		// goal-ending step exists in this path, so the session-owned goal
		// (and every ancestor's) stays active. The transition is ledgered
		// first, fence-less (Correction C3): no accepted Stop control is
		// fabricated, the interrupted run's own execution identity rides the
		// landed projection, and the note's Seq is the allocated ledger
		// sequence. The restart actor identifies this physical boot writer;
		// the note carries its writing boot, while the landed projection keeps
		// the interrupted run's admitting boot.
		at := time.Now().UTC()
		landed := session.LandedStop{
			ParentSessionID: current.SteeringSessionID(),
			Generation:      current.Generation,
			Cause:           session.StopCauseRestart,
			Actor:           session.StopActorRestart,
			At:              at,
		}
		if current.ExecutionID != nil {
			landed.RunID = current.ExecutionID.RunID
			landed.BootSeq = current.ExecutionID.BootSeq
		}
		seq, ledgerErr := r.Lifecycle.RecordFencelessLandedStopLocked(current.SessionID, landed)
		if ledgerErr != nil {
			bootRestartStopDebug(current, "restart_ledger_refused")
			return fmt.Errorf("steer: boot: restart stop for %q not landed: its transition could not be ledgered: %w",
				current.SessionID, ledgerErr)
		}
		current.State = session.LifecycleStopped
		current.StopNote = &session.StopNote{
			At:      at,
			By:      session.StopActorRestart,
			Seq:     uint64(seq),
			Cause:   session.StopCauseRestart,
			BootSeq: writingBootSeq,
		}
		current.FailedReason = ""
		current.NeedsInput = nil
		return nil
	})
	if errors.Is(err, errRestartStopUnchanged) {
		return nil
	}
	if err != nil {
		bootRestartStopDebug(rec, "restart_record_write_refused")
	}
	return err
}

func (r *SteerBootRecovery) terminalMessage(rec *session.LifecycleRecord) (generated.SessionMessage, steer.Outcome, error) {
	if rec.State == session.LifecycleCompleted {
		result := ""
		if entries, err := r.Sessions.ReadTranscript(rec.SessionID); err == nil {
			for i := len(entries) - 1; i >= 0; i-- {
				if entries[i].Role == "assistant" && strings.TrimSpace(entries[i].Content) != "" {
					result = entries[i].Content
					break
				}
			}
		}
		return completedBootMessage(rec, result)
	}
	return terminalErrorBootMessage(rec)
}

func completedBootMessage(rec *session.LifecycleRecord, result string) (generated.SessionMessage, steer.Outcome, error) {
	parent := rec.SteeredBy.SteeringSessionID
	generation := rec.Generation
	created := rec.UpdatedAt
	if created.IsZero() {
		created = time.Now()
	}
	var message generated.SessionMessage
	err := message.FromSessionMessageHandback(generated.SessionMessageHandback{
		MessageId: fmt.Sprintf("%s:%d:final", rec.SessionID, rec.Generation), SessionId: rec.SessionID,
		ParentSessionId: &parent, CreatedAt: created, Depth: 1, Direction: "child_to_parent",
		Generation: &generation, Kind: "handback", Mode: "final", ResultSoFar: result,
		SenderIdentity: rec.AgentID, Artifacts: []string{}, OpenQuestions: []string{}, UntrustedOrigin: true,
	})
	return message, steer.OutcomeFinalAnswer, err
}

// currentGenerationTimeoutStop reports whether rec's CURRENT generation was
// stopped by its own lifetime budget. The U1 consolidation merged
// cancelled/timed_out into the single "stopped" state (timed out = stopped,
// founder ruling), so the state alone can no longer tell the two apart — the
// RETAINED StopNote cause does, the same distinction
// goal_child_completion.go keeps live via the outcome. The Seq == Generation
// shape is the synthesized-note convention this heuristic grew up with;
// since Correction C3 a fence-less note's Seq is its LEDGER sequence, so a
// fresh timeout stop no longer matches here — the authoritative record of
// that stop (its generation and cause) is its ledgered transition instead.
// The callers left are the retained-note shapes (an older note a Revive
// deliberately kept must never rename THIS generation's stop); a stopped
// record never reaches them through the live boot path.
func currentGenerationTimeoutStop(rec *session.LifecycleRecord) bool {
	return rec.StopNote != nil &&
		rec.StopNote.Cause == session.StopCauseTimeout &&
		rec.StopNote.Seq == uint64(rec.Generation)
}

func terminalErrorBootMessage(rec *session.LifecycleRecord) (generated.SessionMessage, steer.Outcome, error) {
	prefix, outcome := "failed:", steer.OutcomeFailed
	switch rec.State {
	case session.LifecycleStopped:
		// Unreachable through this function's own caller path (it guards on
		// rec.Terminal(), which excludes Stopped) — recoverSteered's
		// no-final arm now routes stopped records here directly instead.
		// Read the durable StopNote cause rather than hardcoding
		// "interrupted", so the mapping lives in one place for both arms and
		// a timeout can never silently read as a plain stop. "timeout:" is
		// this file's own prefix vocabulary (bootOutcome classifies it back
		// to OutcomeTimedOut).
		if currentGenerationTimeoutStop(rec) {
			prefix, outcome = "timeout:", steer.OutcomeTimedOut
		} else {
			prefix, outcome = "interrupted:", steer.OutcomeInterrupted
		}
	case session.LifecycleFailed:
		if currentGenerationTimeoutStop(rec) {
			// A boot pass swept the timeout-stopped record to
			// failed(interrupted) before this delivery, or a stored timeout
			// notice finished it (failedReasonFromBootText derives the same
			// "timeout"). The sweep's interrupted reason names the restart,
			// not what ended the run; the retained note is the truth.
			prefix, outcome = "timeout:", steer.OutcomeTimedOut
		} else if rec.FailedReason == failedReasonInterrupted {
			prefix, outcome = "interrupted:", steer.OutcomeInterrupted
		}
	}
	text := prefix + " recovered terminal outcome after restart"
	return errorBootMessage(rec, text, outcome)
}

func interruptedBootMessage(rec *session.LifecycleRecord) (generated.SessionMessage, error) {
	message, _, err := errorBootMessage(rec, "interrupted: gateway restarted while session was running", steer.OutcomeInterrupted)
	return message, err
}

func errorBootMessage(rec *session.LifecycleRecord, text string, outcome steer.Outcome) (generated.SessionMessage, steer.Outcome, error) {
	parent := rec.SteeredBy.SteeringSessionID
	generation := rec.Generation
	created := rec.UpdatedAt
	if created.IsZero() {
		created = time.Now()
	}
	var message generated.SessionMessage
	err := message.FromSessionMessageError(generated.SessionMessageError{
		MessageId: fmt.Sprintf("%s:%d:final", rec.SessionID, rec.Generation), SessionId: rec.SessionID,
		ParentSessionId: &parent, CreatedAt: created, Depth: 1, Direction: "child_to_parent",
		Generation: &generation, Kind: "error", Fatal: true, Text: text,
		SenderIdentity: rec.AgentID, UntrustedOrigin: true,
	})
	return message, outcome, err
}

func decodeBootMessage(message generated.SessionMessage) (bootSessionMessageEnvelope, error) {
	raw, err := message.MarshalJSON()
	if err != nil {
		return bootSessionMessageEnvelope{}, err
	}
	var envelope bootSessionMessageEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return bootSessionMessageEnvelope{}, err
	}
	if envelope.MessageID == "" || envelope.Kind == "" {
		return bootSessionMessageEnvelope{}, errors.New("message_id and kind are required")
	}
	return envelope, nil
}

func findBootMessage(messages []generated.SessionMessage, id string) (generated.SessionMessage, bool) {
	for _, message := range messages {
		if envelope, err := decodeBootMessage(message); err == nil && envelope.MessageID == id {
			return message, true
		}
	}
	return generated.SessionMessage{}, false
}

func bootOutcome(envelope bootSessionMessageEnvelope) steer.Outcome {
	switch envelope.Kind {
	case "handback":
		// A pause handback is not a completion (#1011): re-delivering it as
		// OutcomeFinalAnswer stamped it <child>:<gen>:final, and the
		// interrupted notice sharing that id was then lost as a duplicate.
		// Mirrors message_parent.go::outcomeForKind.
		if envelope.Mode != string(generated.SessionMessageHandbackModeFinal) {
			return steer.OutcomeBlocker
		}
		return steer.OutcomeFinalAnswer
	case "question":
		return steer.OutcomeParkedQuestion
	case "blocker":
		return steer.OutcomeBlocker
	case "goal_status":
		return steer.OutcomeGoalVerdict
	case "error":
		if strings.HasPrefix(envelope.Text, "interrupted:") {
			return steer.OutcomeInterrupted
		}
		if strings.HasPrefix(envelope.Text, "timeout:") {
			return steer.OutcomeTimedOut
		}
		return steer.OutcomeFailed
	default:
		return steer.OutcomeLifecycleNotice
	}
}

// failedReasonFromBootText is retired with the inbox-first repair it served
// (ADR-20260928 D2/D8.5): finishFromFinal no longer derives a failed reason
// from stored boot text, so no reader of that mapping remains.

// runBootSweep is the boot-time crash-recovery pass (FR-118/G-13/INV-9). It is
// the sole caller of the sweep logic at boot, invoked from Start right after
// bootReconcile. It no-ops cleanly (returning an empty result) when no
// lifecycle store is wired, so a bare struct-literal test engine or an
// unwired deployment is unaffected. The budget bounds the sweep's wall clock
// (boot_sweep_budget_seconds); the sweep is a bounded local scan so it
// completes well inside the budget in practice.
func (pe *PlanEngine) runBootSweep(ctx context.Context) BootSweepResult {
	pe.mu.Lock()
	ls := pe.lifecycleStore
	budget := pe.bootSweepBudget
	snapMax := pe.snapshotMaxBytes
	pe.mu.Unlock()

	if ls == nil {
		// No durable session store wired — nothing to sweep. The engine still
		// reconciles plans via bootReconcile; only the session side is absent.
		logger.InfoCF("plan_engine", "boot sweep skipped: no lifecycle store wired", nil)
		return BootSweepResult{}
	}
	if budget <= 0 {
		budget = time.Duration(DefaultBootSweepBudgetSeconds) * time.Second
	}
	if snapMax <= 0 {
		snapMax = DefaultSnapshotMaxBytes
	}

	sweepCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	result, err := pe.bootSweep(sweepCtx, ls, snapMax)
	if err != nil {
		// A boot-sweep failure is logged but NEVER aborts startup — the system
		// must still boot and serve. Stranded sessions remain non-terminal on
		// disk and are caught by the next boot sweep or operator intervention
		// (CRIT-1: no wedge from a sweep-time I/O failure).
		logger.ErrorCF("plan_engine", "boot sweep completed with error",
			map[string]any{"error": err.Error(), "scanned": result.Scanned, "swept": len(result.SweptToFailed)})
		return result
	}
	logger.InfoCF("plan_engine", "boot sweep complete",
		map[string]any{"scanned": result.Scanned, "swept": len(result.SweptToFailed),
			"preserved_needs_input": len(result.PreservedNeedsInput),
			"preserved_awaiting":    len(result.PreservedAwaitingCorrection),
			"rebaselined_goals":     len(result.RebaselinedGoals)})

	// Explicit retention (ADR-053 "nothing grows unbounded by omission",
	// applied to the S2 lifecycle store — the same posture DoD-10 requires of
	// the message inbox): the store is append-only, one .jsonl per session_id,
	// with no prior prune path at all. Wiring a task-dispatch producer this
	// wave (mintTaskLifecycleRecord, task_executor.go) meaningfully raises the
	// mint rate over delegate-only sessions (a redispatched goal-loop attempt
	// mints a fresh session per attempt, mirroring delegate's own
	// per-call mint), so this prune runs in the SAME boot pass rather than
	// being deferred. Deliberately independent of the sweep's own err/budget
	// above: pruning old TERMINAL records is unrelated to reconciling
	// non-terminal ones, and a prune failure must not be conflated with a
	// sweep failure in the log line above.
	if pruned, perr := ls.PruneTerminal(DefaultLifecycleRetentionDays, time.Now()); perr != nil {
		logger.WarnCF("plan_engine", "boot sweep: lifecycle retention prune failed",
			map[string]any{"error": perr.Error()})
	} else if pruned > 0 {
		logger.InfoCF("plan_engine", "boot sweep: pruned terminal lifecycle records past retention",
			map[string]any{"pruned": pruned, "retention_days": DefaultLifecycleRetentionDays})
	}

	return result
}

// DefaultLifecycleRetentionDays bounds how long a TERMINAL S2 lifecycle
// record (pkg/session/lifecycle.go) is retained on disk before runBootSweep
// prunes it (LifecycleStore.PruneTerminal). Mirrors the 90-day default this
// codebase already uses for day-partitioned session retention (CLAUDE.md
// "Storage" section) — a non-terminal record is NEVER pruned regardless of
// age (see PruneTerminal's own doc comment). Every terminal record is in
// scope: task and delegate records, and also ordinary root chat records,
// which settleOrdinaryRoot stores completed/failed after each turn. An
// ordinary chat idle for longer than this therefore loses its lifecycle
// record; its session row (metadata, including stats.message_count)
// survives, and the session list then omits lifecycle_state for it exactly
// as for a chat that never ran a turn (Session.yaml: "absent for a session
// with no lifecycle record").
const DefaultLifecycleRetentionDays = 90

// standingRootExemptFromSweep keeps standing conversations out of the plan
// engine's failed(interrupted) sweep (ADR-093 D3). A root has no SteeredBy edge;
// its origin is absent or chat/channel/main/heartbeat/scheduled. SteerBootRecovery,
// not this sweep, produces ledger-backed stopped(restart) for an admitted
// prior-boot ordinary execution; idle roots have no run to interrupt. A later
// normal trigger may resume that restart stop on the same generation, while
// an operator Stop stays binding until explicit human resumption. Task roots
// never match and plan-owned roots remain the plan engine's responsibility.
func standingRootExemptFromSweep(rec session.LifecycleRecord) bool {
	if rec.SteeredBy != nil {
		return false
	}
	if rec.Origin == nil {
		return true
	}
	switch rec.Origin.Kind {
	case session.OriginKindChat, session.OriginKindChannel, session.OriginKindMain, session.OriginKindHeartbeat, session.OriginKindScheduled:
		return true
	default:
		return false
	}
}

// bootSweep is the testable core of the boot sweep. It is a method on
// PlanEngine (not a free function) because exemption (b) requires resolving a
// paused owner session's plan through the engine's own planStore, and recovery
// (re-judge/re-dispatch of plans whose state changed) is driven through
// processPlan — both already held by the engine. It does not acquire
// planDecisionMu itself (each per-plan recovery touch does, inside
// processPlan); the session Persist calls are serialized by the lifecycle
// store's own per-session striped lock.
func (pe *PlanEngine) bootSweep(ctx context.Context, ls *session.LifecycleStore, snapshotMaxBytes int64) (BootSweepResult, error) {
	result := BootSweepResult{}

	records, err := ls.List(session.LifecycleFilter{NonTerminalOnly: true})
	if err != nil {
		return result, err
	}
	result.Scanned = len(records)

	for i := range records {
		if ctx.Err() != nil {
			// Budget exhausted — stop scanning and return what we have. The
			// remaining non-terminal sessions are caught by the next boot
			// sweep; we never block boot indefinitely (CRIT-1).
			break
		}
		rec := records[i]

		// Exemption (a): a parked needs_input session that is still
		// reconstructable at boot is preserved as resumable (FR-119/R§8.6).
		// The stored needs_input.reconstructable hint is NEVER the authority
		// here — isNeedsInputReconstructable is re-evaluated against the
		// CURRENT state (agents/correlations/checkpoints may have changed
		// since park).
		if rec.State == session.LifecycleNeedsInput {
			if pe.isNeedsInputReconstructable(&rec, snapshotMaxBytes) {
				result.PreservedNeedsInput = append(result.PreservedNeedsInput, rec.SessionID)
				continue
			}
			// Not reconstructable — fall through to the sweep, identical to a
			// stranded running session (R§8.6: "ANY false -> swept
			// identically -> failed(interrupted)").
		}

		// Exemption (b): a stopped plan-owner session whose plan is durably
		// plan_phase=awaiting_supervision is legitimately idle awaiting
		// the owner (C1/FR-147/INV-9). Resolved via the NAMED linkage
		// (OwnsPlanID -> plan.PlanPhase), NOT via owner_scope — a top-level
		// owner session's owner_scope is `human`, which cannot identify the
		// plan. OwnsPlanID is the reciprocal of plan.Plan.OwnerSessionID.
		if rec.State == session.LifecycleStopped && rec.OwnsPlanID != "" {
			if pe.planIsAwaitingSupervision(rec.OwnsPlanID) {
				result.PreservedAwaitingCorrection = append(result.PreservedAwaitingCorrection, rec.SessionID)
				continue
			}
		}

		// N-15 live-upgrade re-baseline: an in-flight goal predating a
		// trigger-semantics change is quiesced/re-baselined rather than swept
		// to failed. resolveGoalSemanticsAction returns "rebaseline" when the
		// session's recorded semantics version predates the current build.
		if action := pe.resolveGoalSemanticsAction(&rec); action == goalActionRebaseline {
			result.RebaselinedGoals = append(result.RebaselinedGoals, rec.SessionID)
			continue
		}

		// ADR-093 D3: a standing root (no SteeredBy edge, origin absent or
		// one of the standing kinds) is never swept to failed(interrupted) —
		// checked HERE, after exemptions (a)/(b) and the N-15 rebaseline,
		// not at the top of the loop. Those three are independent
		// reconciliation actions (each with its own BootSweepResult counter
		// downstream code/observability relies on — the N-15 rebaseline in
		// particular is an active repair, not a no-op) that must still run
		// for a standing root exactly as for any other record; D3 only
		// narrows the FINAL catch-all outcome below. Placing this check at
		// the top swallowed every standing root before those exemptions
		// could fire, silently zeroing PreservedNeedsInput,
		// PreservedAwaitingCorrection and RebaselinedGoals for any record
		// this clause also matched — reproduced 2026-09-26 (release run
		// 36245049018): TestN15_GoalSemanticsRebaseline,
		// TestBootSweep_NeedsInputReconstructable_Preserved,
		// TestBoot_ParkedRecoverableWithoutCheckpoint and
		// TestBootSweep_AwaitingCorrectionOwnerExempt all failed this way.
		if standingRootExemptFromSweep(rec) {
			continue
		}

		// ADR-20260928 D8.3: steered records (a durable SteeredBy edge) belong
		// to SteerBootRecovery, which stops an interrupted steered run with a
		// restart note and tells its parent. This sweep never writes them, so
		// no second writer races the same record and no steered helper is
		// marked failed(interrupted).
		if rec.SteeredBy != nil {
			continue
		}

		// ADR-20260928 D8 (founder decision, 2026-10-04): a stopped helper is
		// paused, not failed. After the exemptions above, a record whose state
		// is already LifecycleStopped stays exactly as it stands — its run
		// ended BEFORE the restart, so the restart interrupted nothing, and
		// failed(interrupted) would be a false verdict on a legitimately
		// paused helper (recoverSteered's own D8 guard keeps the boot
		// recovery pass off the same record; this is the same rule in the
		// plan-engine sweep). A stopped helper waits for Revive — a newer
		// instruction — never for this sweep. A running or queued session
		// with no live turn is still swept below.
		if rec.State == session.LifecycleStopped {
			continue
		}

		// Sweep: mark failed(interrupted), carrying last checkpoint +
		// undelivered messages (FR-118). The session is non-terminal (the
		// List filter guaranteed it), so this transition is legal on the same
		// generation (the immutable-terminal invariant L-3 only freezes a
		// TERMINAL tail — a non-terminal tail may always transition).
		if err := pe.sweepToFailedInterrupted(ls, &rec); err != nil {
			logger.WarnCF("plan_engine", "boot sweep: could not sweep session to failed(interrupted)",
				map[string]any{"session_id": rec.SessionID, "error": err.Error()})
			continue
		}
		result.SweptToFailed = append(result.SweptToFailed, rec.SessionID)
	}
	// Sweep errors above are deliberately logged + continued, not propagated:
	// one bad record must not abort the entire boot sweep (CRIT-1). The outer
	// err from ls.List is the only error the boot-sweep contract surfaces.
	return result, nil //nolint:nilerr
}

// sweepToFailedInterrupted persists rec's transition to failed(interrupted),
// preserving its checkpoint + undelivered messages and firing the
// session.failed hook so plan recovery / idle settlement re-arm (FR-118
// deliverable 3). It writes on the SAME generation (no follow_up mint): a
// non-terminal session may always transition to a terminal state on its own
// generation, and minting a new generation would orphan the audit trail of the
// interrupted run.
func (pe *PlanEngine) sweepToFailedInterrupted(ls *session.LifecycleStore, rec *session.LifecycleRecord) error {
	failed := *rec // preserve every field (checkpoint, undelivered messages, scope, ...)
	failed.State = session.LifecycleFailed
	failed.FailedReason = failedReasonInterrupted
	// NeedsInput is cleared on any non-needs_input state by Persist's own
	// invariant; explicitly nil it for clarity (the swept session is no longer
	// awaiting input — it was interrupted).
	failed.NeedsInput = nil
	// A current-generation Stop is an instruction ("do not run this
	// generation"). Landing failed(interrupted) carries that instruction
	// out, so the marker is spent — the same clear that
	// steer_cancel.go's terminal write and
	// steer_completion.go::completeSteeredTurn perform before a terminal
	// persist. persistLocked rejects a terminal record that still carries
	// one, and copying Stop wholesale made every boot warn and skip this
	// session forever (issue #947). An older marker
	// (Stop.Generation < Generation) is inert history and stays.
	// failed is a shallow copy: nil its Stop field only.
	if failed.Stop != nil && failed.Stop.Generation == failed.Generation {
		failed.Stop = nil
	}
	if err := ls.Persist(&failed); err != nil {
		return err
	}
	pe.reconcileUnifiedMetaStatus(&failed)
	// Fire the session.failed hook best-effort (FR-118 deliverable 3): a hook
	// panic is recovered and LOGGED (the doc above promises "recovered and
	// logged"), never blocking the sweep. The earlier `recover()` silently
	// swallowed the panic despite that promise — an operator watching logs saw
	// nothing, defeating the contract.
	pe.mu.Lock()
	hook := pe.sessionFailedHook
	pe.mu.Unlock()
	if hook != nil {
		func() {
			defer func() {
				if r := recover(); r != nil {
					logger.ErrorCF("plan_engine", "sessionFailedHook panicked (recovered, never blocking the sweep)",
						map[string]any{"session_id": rec.SessionID, "failed_reason": failedReasonInterrupted, "panic": fmt.Sprint(r)})
				}
			}()
			hook(rec.SessionID, failedReasonInterrupted)
		}()
	}
	return nil
}

// reconcileUnifiedMetaStatus reconciles the OTHER session-status store — the
// one GET /api/v1/sessions and the SPA actually read, session.UnifiedMeta.
// Status (daypartition.go: active/archived/interrupted) — with the
// LifecycleRecord this sweep just wrote failed(interrupted). These are two
// deliberately DISTINCT vocabularies for two distinct purposes (see
// lifecycle.go's own package doc: "distinct from SessionStatus ... do not
// conflate"), but as this codebase actually wires them, a lifecycle record
// minted by delegate.go's `run` or by task_executor.go's
// mintTaskLifecycleRecord uses the EXACT SAME session_id that
// UnifiedStore.NewSession minted for that session's chat-transcript meta —
// so leaving UnifiedMeta untouched here would leave the user-visible
// session listing reporting "active" forever after a crash, even though the
// durable S2 record now correctly says failed(interrupted). That divergence
// between the two stores was itself the user-visible half of the FR-118/
// G-13 gap this wave closes: a boot sweep with no user-visible effect is not
// a fix.
//
// Best-effort and expected to legitimately fail for a delegate/subturn
// session: pre-ADR-091, pkg/tools/delegate.go's spawnSubTurn path never
// called UnifiedStore.NewSession for a child turn at all, so rec.SessionID
// resolved to no UnifiedMeta record for those. ADR-091 fix lane RX-SUBTURN
// note (comment-only; code unchanged): today's launcher
// (steer_launcher.go::SteerLauncher.Launch) DOES mint a UnifiedMeta record
// for every delegate child — launchOrdinaryRoot via sessions.NewSession,
// launchSteered via sessions.CreateSessionWithID — so this specific
// "legitimately fail" case may no longer occur in practice; the defensive
// handling below is harmless regardless. That ONE case — SetMeta's read
// hitting os.ReadFile's file-not-found error — is the only one logged at
// Debug, never escalated, and never blocking the sweep. A nil agentLoop (a
// bare struct-literal test engine) or an unresolvable AgentID is handled
// the same silent way (there is no meta.json to reconcile either way).
//
// EVERY OTHER SetMeta failure (a corrupted meta.json, a permission error, a
// disk-full atomic-write failure) is a REAL, actionable inconsistency on a
// session that DOES have a UnifiedMeta record — most plausibly a real
// chat/task session, exactly the kind this whole sweep exists to make
// visible in GET /api/v1/sessions. Code review found the ORIGINAL version of
// this function logged every case identically at Debug with reassuring
// "expected" wording, and pkg/logger initializes to INFO by default
// (logger.go's init()) — so a genuine failure (disk pressure during a boot
// sweep, highly plausible right after a crash) produced NO output at all:
// the durable LifecycleRecord correctly flips to failed(interrupted), but
// UnifiedMeta.Status — what GET /api/v1/sessions actually reads — silently
// never followed, and the session reports "active" forever. The fix
// distinguishes the two with errors.Is(setErr, os.ErrNotExist): readUnifiedMeta
// (pkg/session/unified.go) wraps os.ReadFile's error with %w, and
// os.ReadFile's underlying *fs.PathError unwraps to a sentinel that
// satisfies errors.Is(_, os.ErrNotExist) — the standard, idiomatic Go
// file-not-found check, verified against this exact call chain rather than
// assumed. Every non-not-exist error now logs at Warn with wording distinct
// from the benign message, making clear the session was left inconsistent.
func (pe *PlanEngine) reconcileUnifiedMetaStatus(rec *session.LifecycleRecord) {
	if pe.agentLoop == nil || rec == nil || rec.AgentID == "" {
		return
	}
	sessStore := pe.agentLoop.GetSessionStore()
	if sessStore == nil {
		return
	}
	// Founder rule (2026-10-06): a session does not fail because of a
	// restart. This function is only ever called on a record just swept by
	// sweepToFailedInterrupted (above), whose cause is the restart itself, so
	// the coarse chat-transcript status is StatusInterrupted — never
	// StatusFailed, which is reserved for a genuinely landed lifecycle
	// `failed` (session.lifecycleToUnifiedStatus).
	interrupted := session.StatusInterrupted
	setErr := sessStore.SetMeta(rec.SessionID, session.MetaPatch{Status: &interrupted})
	if setErr == nil {
		return
	}
	if errors.Is(setErr, os.ErrNotExist) {
		logger.DebugCF("plan_engine",
			"boot sweep: could not reconcile UnifiedMeta status (expected for a delegate/subturn session, "+
				"which has no chat-transcript meta.json at all)",
			map[string]any{"session_id": rec.SessionID, "agent_id": rec.AgentID, "error": setErr.Error()})
		return
	}
	logger.WarnCF("plan_engine",
		"boot sweep: could not reconcile UnifiedMeta status — this session HAS a chat-transcript "+
			"meta.json, so this is NOT the benign delegate/subturn case; the durable lifecycle record "+
			"correctly transitioned to failed(interrupted), but GET /api/v1/sessions may keep reporting "+
			"this session's PRIOR status (e.g. active) until the next successful boot sweep or manual fix "+
			"(corrupted meta.json, a permission error, or a disk-full write are the likely causes)",
		map[string]any{"session_id": rec.SessionID, "agent_id": rec.AgentID, "error": setErr.Error()})
}

// planIsAwaitingSupervision reports whether planID's durable plan record
// is parked at plan_phase=awaiting_supervision (C1/FR-147). This is the
// exemption-(b) resolution: a paused owner session whose plan is in this phase
// is legitimately idle awaiting the owner's correction and MUST NOT be swept
// (INV-7 preserved across INV-9). Best-effort: a missing/corrupt plan record
// returns false (the session is then swept — the safe default, since the named
// linkage cannot be confirmed).
func (pe *PlanEngine) planIsAwaitingSupervision(planID string) bool {
	if planID == "" || pe.planStore == nil {
		return false
	}
	p, err := pe.planStore.Get(planID)
	if err != nil {
		return false
	}
	return p.EffectivePlanPhase() == plan.PhaseAwaitingSupervision
}

// isNeedsInputReconstructable is the R§8.6 warm-resume reconstructability
// predicate — the AUTHORITATIVE determination of whether a parked needs_input
// session may be preserved as resumable at boot (re-evaluated AT BOOT, never
// the stored needs_input.reconstructable hint, which is park-time only/m5).
//
//	AND of three clauses:
//	(1) durable record state=needs_input with its NeedsInput payload;
//	(2) child identity still resolves at boot (agent not deleted) — via the
//	    engine's agentResolver hook, nil = treat as resolving;
//	(3) the open correlation_id + its owner scope still exist
//	    (needs_input.correlation_id non-empty and an owner scope is present).
//
// ALL true -> preserved resumable. ANY false -> swept identically to a
// stranded running session (failed(interrupted)).
//
// ADR-091 FR-D-006 removes the former checkpoint clause: parkNeedsInput does
// not create one, and the NeedsInput record itself is the durable authority.
// snapshotMaxBytes remains in the signature for the existing PlanEngine
// configuration surface but is no longer a recovery precondition.
func (pe *PlanEngine) isNeedsInputReconstructable(rec *session.LifecycleRecord, snapshotMaxBytes int64) bool {
	if rec == nil || rec.State != session.LifecycleNeedsInput {
		return false
	}
	// (2) child identity still resolves at boot.
	pe.mu.Lock()
	resolver := pe.agentResolver
	pe.mu.Unlock()
	if resolver != nil && !resolver(rec.AgentID) {
		return false
	}
	// (3) open correlation_id + owner scope still exist.
	if rec.NeedsInput == nil || rec.NeedsInput.CorrelationID == "" {
		return false
	}
	if rec.OwnerScopeKind == "" {
		return false
	}
	_ = snapshotMaxBytes
	return true
}

// --- N-15 live-upgrade re-baseline ---------------------------------------

// goalSemanticsAction classifies what the boot sweep should do with an
// in-flight goal-bearing session whose trigger semantics may predate the
// current build (N-15).
type goalSemanticsAction int

const (
	// goalActionNone means the session is not goal-bearing or its semantics
	// version matches the current build — handled by the normal sweep path.
	goalActionNone goalSemanticsAction = iota
	// goalActionRebaseline means the session predates a trigger-semantics
	// change and must be quiesced/re-baselined (idle timers re-armed, trigger
	// config re-read) so no goal straddles two semantics.
	goalActionRebaseline
)

// currentTriggerSemanticsVersion is the build-level trigger-semantics version.
// Bumped when a release changes goal/loop trigger interpretation; a session
// whose recorded version is strictly less than this is re-baselined at boot
// (N-15). Phase-2-C (the /goal + /loop wiring) records this version onto each
// session at set-time; until then resolveGoalSemanticsAction returns None for
// every session (no version field is populated yet), so the mechanism is in
// place and harmless — ready for Phase-2-C to populate without re-opening this
// file's logic.
const currentTriggerSemanticsVersion = 1

// resolveGoalSemanticsAction decides whether a session is an in-flight goal
// predating a trigger-semantics upgrade (N-15). The session-side semantics
// version is sourced from goalSemanticsVersionFor (a hook the gateway/Phase-2-C
// supplies; 0 means "unversioned" -> no re-baseline yet). The current build's
// version is currentTriggerSemanticsVersion (overridable for tests via
// pe.currentSemanticsVersionOverride).
func (pe *PlanEngine) resolveGoalSemanticsAction(rec *session.LifecycleRecord) goalSemanticsAction {
	if rec == nil || rec.GoalRef == "" {
		return goalActionNone
	}
	recorded := pe.goalSemanticsVersionFor(rec.SessionID)
	if recorded <= 0 {
		// Unversioned (pre-versioning install or Phase-2-C not yet populating
		// it) — do not re-baseline. The mechanism is armed for the first
		// bump that matters.
		return goalActionNone
	}
	current := pe.currentSemanticsVersion()
	if recorded < current {
		return goalActionRebaseline
	}
	return goalActionNone
}

// currentSemanticsVersion returns the build's trigger-semantics version,
// honoring a test override (pe.currentSemanticsVersionOverride) when set.
func (pe *PlanEngine) currentSemanticsVersion() int {
	pe.mu.Lock()
	v := pe.currentSemanticsVersionOverride
	pe.mu.Unlock()
	if v > 0 {
		return v
	}
	return currentTriggerSemanticsVersion
}

// goalSemanticsVersionFor is the per-session trigger-semantics-version
// resolver. It is a nil-safe accessor over the goalSemanticsVersioner field
// (wired by Phase-2-C / the gateway). Returns 0 when no versioner is
// installed, which resolveGoalSemanticsAction treats as "unversioned".
func (pe *PlanEngine) goalSemanticsVersionFor(sessionID string) int {
	pe.mu.Lock()
	v := pe.goalSemanticsVersioner
	pe.mu.Unlock()
	if v == nil {
		return 0
	}
	return v(sessionID)
}

// --- Intent-log boot replay (FR-148/M4/INV-6) ---------------------------

// replayIntentLogs replays the write-ahead intent-log at Start, applying any
// committed-but-not-done tail-append to the plan/task stores before the engine
// reconciles plans. Uncommitted intents are discarded (exact pre-append DAG);
// committed-not-done intents are applied idempotently via applyIntentRecord
// and marked done; done intents need no action. A replay error is logged but
// never aborts startup (CRIT-1: no wedge).
func (pe *PlanEngine) replayIntentLogs() {
	pe.mu.Lock()
	il := pe.intentLog
	pe.mu.Unlock()
	if il == nil {
		return
	}
	results, err := il.ReplayAllPlans(pe.applyIntentRecord)
	replayed, discarded := 0, 0
	for _, r := range results {
		replayed += r.Replayed
		discarded += r.Discarded
	}
	if err != nil {
		logger.ErrorCF("plan_engine", "intent-log boot replay completed with error",
			map[string]any{"error": err.Error(), "replayed": replayed, "discarded": discarded})
		return
	}
	if replayed > 0 || discarded > 0 {
		logger.InfoCF("plan_engine", "intent-log boot replay complete",
			map[string]any{"replayed": replayed, "discarded": discarded})
	}
}

// applyIntentRecord applies ONE self-contained intent record's per-file writes
// idempotently. It is the BOOT half of a correction's apply, and it must reach
// the same durable end state as the LIVE half (PlanEngine.
// buildCorrectionApplyFunc + the supervision bookkeeping AppendCorrection runs
// in the same locked body), because ReplayAtBoot marks the intent DONE the
// moment this returns nil — a record that says "applied" over a plan this
// function only half-corrected is permanent. The four steps, in the live
// path's order:
//
//  1. create each member task (skipping any that already exist — the
//     idempotency guard for a partial re-apply after a crash);
//  2. wire rec.Edges via AddDependency (idempotent: an existing edge returns
//     added=false, nil);
//  3. targeted_retry: reset the named member;
//  4. abandon: terminate the plan (see completeAbandonAtBoot); every other
//     verb: apply the plan-record patch — clear the durable unmet signature so
//     a fresh correction gets a fresh round, set plan_phase, and disarm the
//     supervision wake the plan is leaving behind.
//
// Step 2 exists because the edge list is NOT carried on the member bodies. An
// earlier version of this function skipped it on the claim that "member bodies
// carry their own blocked_by edges, folded in at write time" — pkg/tools/
// plan_correct.go's parseTailMembers builds every tail member with an EMPTY
// BlockedBy and returns the edges separately, so that claim was false and the
// consequence was a replayed correction whose sequenced tail members all came
// back `next`, running concurrently, while the intent log recorded the
// correction as fully applied.
//
// The verb and the retried member id are read off rec.Revision (the intent
// record is self-contained by FR-148 — it carries the whole revision entry),
// which is what makes boot equivalence possible without the live
// CorrectionRequest.
//
// Satisfies the ApplyFunc contract IntentLog.ReplayAtBoot expects (FR-148
// idempotent replay-forward). Boot-only: replayIntentLogs is the sole caller
// and holds no lock, which step 4's abandon branch relies on (it takes
// planDecisionMu itself).
func (pe *PlanEngine) applyIntentRecord(rec plan.IntentRecord) error {
	// (1) Create each member task idempotently. A member that already exists
	// (Create returns its own error path) is treated as already-applied — the
	// replay is a no-op for it, exactly the idempotency INV-6 requires.
	for i := range rec.Members {
		m := rec.Members[i]
		if m.ID == "" {
			continue
		}
		if existing, gerr := pe.taskStore.Get(m.ID); gerr == nil && existing != nil {
			// Already applied - but the goal pairing may be the write a crash
			// cut off, so it is made good here too (a no-op when present).
			if err := pe.pairTailMemberGoal(m.ID); err != nil {
				return err
			}
			continue
		}
		clone := m
		if clone.PlanID == "" {
			clone.PlanID = rec.PlanID
		}
		if err := pe.taskStore.Create(&clone); err != nil {
			// A collision that isn't "exists" is a real error — surface it so
			// ReplayAtBoot marks the intent not-done and retries next boot.
			return err
		}
		if err := pe.pairTailMemberGoal(m.ID); err != nil {
			return err
		}
	}

	// (2) Wire the tail edges. A failure here is RETURNED, never logged and
	// swallowed: an unwired edge means the tail runs unordered, and the whole
	// point of returning is that ReplayAtBoot then leaves the intent
	// `committed` (not `done`) so the next boot finishes it, instead of
	// stamping "applied" over an unordered plan.
	for _, e := range rec.Edges {
		if e.FromTaskID == "" || e.ToTaskID == "" {
			return fmt.Errorf("intent %q: tail edge with an empty endpoint (%q -> %q)",
				rec.IntentID, e.FromTaskID, e.ToTaskID)
		}
		if _, _, err := pe.taskStore.AddDependency(e.ToTaskID, e.FromTaskID); err != nil {
			return fmt.Errorf("intent %q: wire tail edge %s->%s: %w",
				rec.IntentID, e.FromTaskID, e.ToTaskID, err)
		}
	}

	// (3) targeted_retry resets the specific failed member. Idempotent by way
	// of the reset's own contract: it errors on a non-failed task, which on
	// a re-apply is the correct no-op (the member is already reset), so this
	// is logged rather than returned — mirroring the live apply exactly. The
	// replay is automatic (nobody asked at boot), so it shares the live
	// path's autoResetFailedMember: a future trigger occurrence keeps the
	// member waiting in `inbox` (r17 TK-30).
	if rec.Revision.Verb == plan.RevisionTargetedRetry && rec.Revision.RetriedMemberID != "" {
		if err := pe.autoResetFailedMember(rec.Revision.RetriedMemberID); err != nil {
			logAutoResetError("intent replay: targeted-retry reset",
				map[string]any{"plan_id": rec.PlanID, "task_id": rec.Revision.RetriedMemberID}, err)
		}
	}

	// (4a) abandon adds no work and does not return the plan to dispatching —
	// it terminates it. Its record carries no phase patch at all, so falling
	// through to the patch below would make the replay a total no-op and leave
	// a plan the durable record says was abandoned parked forever.
	if rec.Revision.Verb == plan.RevisionAbandon {
		return pe.completeAbandonAtBoot(rec)
	}

	// (4b) Apply the plan-record patch, plus the supervision disarm the live
	// path performs immediately after the same commit (countCorrectionAndClear
	// Wake). The plan is leaving the supervision-eligible phase set, so the
	// wake receipt, the wake error and the attempt counter reset (FR-050);
	// without this the replayed plan resumes dispatching with a spent deadline
	// still armed, an attempt ladder already partly burned, and — because
	// ensureSupervisionSessionLocked keys the park boundary off wake_at — a
	// next park that reuses the PREVIOUS park's adjudication session.
	//
	// correction_rounds is deliberately NOT incremented here even though the
	// live path increments it: an increment is not idempotent and this
	// function has no per-revision applied-marker on the plan record to make
	// it so, so a replay that succeeded and then failed to mark the intent
	// done would double-count on the next boot. Nothing gates on the counter
	// (it is attribution only, read to explain a terminal record), so
	// under-counting by the corrections lost in a crash window is strictly
	// safer than fabricating rounds that never happened.
	patch := clearSupervisionWakePatch(plan.Patch{})
	if rec.Patch.ClearLastUnmetTerminalSignature {
		empty := ""
		patch.LastUnmetTerminalSignature = &empty
	}
	if rec.Patch.PlanPhase != "" {
		ph := rec.Patch.PlanPhase
		patch.PlanPhase = &ph
	}
	if _, err := pe.planStore.Update(rec.PlanID, patch); err != nil {
		// A missing plan (deleted between commit and replay) is not a
		// replay-blocking error — the correction's target vanished, so the
		// intent is effectively done. Anything else surfaces.
		if !errors.Is(err, plan.ErrNotFound) {
			return err
		}
	}
	return nil
}

// completeAbandonAtBoot finishes a committed-but-not-done `abandon` correction
// (ADR-055/FR-046b): the adjudicator judged the Definition of Done unreachable
// and the revision is durably on the record, so the plan must end
// failed(dod_unreachable) with the falsified assumption in its handover —
// exactly what AppendCorrection does in the live path immediately after the
// same commit. A crash in that window is the only way this record is reached,
// and leaving it a no-op strands the plan parked forever with an abandonment
// on its own record.
//
// Idempotent by state, not by marker: an already-terminal plan is left
// UNTOUCHED. That guard is what stops a re-run from rewriting a plan that
// reached `failed` some other way (a Stop, an idle expiry) into
// dod_unreachable — failed->failed is a legal no-op transition in the plan
// matrix, so the store would happily overwrite the reason and handover.
//
// It takes planDecisionMu because failPlanLocked requires it. That is safe
// only because the sole caller chain (Start -> replayIntentLogs ->
// applyIntentRecord) runs before the tick loop and the event loop are
// launched and holds no plan lock of its own.
func (pe *PlanEngine) completeAbandonAtBoot(rec plan.IntentRecord) error {
	pe.planDecisionMu.Lock()
	defer pe.planDecisionMu.Unlock()

	p, err := pe.planStore.Get(rec.PlanID)
	if err != nil {
		if errors.Is(err, plan.ErrNotFound) {
			// The plan vanished between commit and replay — nothing left to
			// abandon, so the intent is effectively done (same rule the
			// plan-patch path applies).
			return nil
		}
		return fmt.Errorf("intent %q: get plan %q for abandon replay: %w", rec.IntentID, rec.PlanID, err)
	}
	if p.State == plan.StateFailed || p.State == plan.StateDone {
		// Already terminal: the live path completed before the crash (or the
		// plan ended some other way). Never rewrite a terminal record.
		logger.InfoCF("plan_engine", "intent replay: abandon target is already terminal; leaving the record untouched",
			map[string]any{"plan_id": rec.PlanID, "intent_id": rec.IntentID, "state": string(p.State),
				"failed_reason": string(p.FailedReason)})
		return nil
	}

	// The correction is durable, so the F2 round-burn gate must not outlive
	// it. bootReconcile rehydrates the in-memory gate from this same persisted
	// field AFTER replay runs, so clearing the durable field below via
	// failPlanLocked's own write is not enough on its own — clear the
	// in-memory entry too, exactly as the live path does.
	pe.clearUnmetTerminalSignature(rec.PlanID)
	// The handover text comes from buildAbandonHandover — the SAME builder the
	// live path uses — reconstructed from the revision entry rather than
	// re-worded here, so a boot-completed abandon reads identically to a live
	// one. CorrectionRequest is named unqualified deliberately: it is an alias
	// for plan.CorrectionRequest today, and this compiles either way.
	pe.failPlanLocked(rec.PlanID, plan.FailedReasonDoDUnreachable, buildAbandonHandover(p, CorrectionRequest{
		Verb:                rec.Revision.Verb,
		FalsifiedAssumption: rec.Revision.FalsifiedAssumption,
		Reason:              rec.Revision.Reason,
		// A boot repair rebuilds the handover text only; no turn writes.
		Provenance: bus.UnresolvedProvenance(),
	}))

	// failPlanLocked logs its own store failure and returns nothing, so the
	// transition is VERIFIED rather than assumed: returning nil here is what
	// marks the intent permanently done, and doing that over a plan still
	// sitting at awaiting_supervision is the precise defect this function
	// exists to close.
	after, gerr := pe.planStore.Get(rec.PlanID)
	if gerr != nil {
		return fmt.Errorf("intent %q: verify abandon replay for plan %q: %w", rec.IntentID, rec.PlanID, gerr)
	}
	if after.State != plan.StateFailed {
		return fmt.Errorf("intent %q: abandon replay did not terminate plan %q (state %q, phase %q)",
			rec.IntentID, rec.PlanID, after.State, after.EffectivePlanPhase())
	}
	return nil
}

// acceptedStopPending reports whether rec's session has an accepted,
// unlanded Stop control selecting its CURRENT execution: the same
// generation and the same selected run (A4). An intent for an earlier run
// of the same generation does not exempt the run that replaced it from the
// restart Stop; the finisher supersedes that old intent.
func (r *SteerBootRecovery) acceptedStopPending(rec *session.LifecycleRecord) (bool, error) {
	intents, err := r.Lifecycle.UnfinishedStopIntents(rec.SessionID)
	if err != nil {
		return false, err
	}
	return acceptedStopSelectsExecution(rec, intents), nil
}

// repairRetainedRows re-applies the durable row-repair payloads a session
// retained for its destinations (helper events, including a failed goal-ending
// copy). It is delivery-only: no turn, no resume, no wake. A failure stays
// retained and is reported to the operator; the next boot or delivery retries.
// Only a steered helper also rebuilds its goal-ending rows from the goal
// record; an ordinary root's own retained payloads are its complete source.
func (r *SteerBootRecovery) repairRetainedRows(id string, steered bool, notice func(string, string)) {
	al, err := r.noticeLoop()
	if err != nil {
		return
	}
	repairErr := al.repairHelperEvents(id)
	if steered {
		repairErr = errors.Join(repairErr, al.repairGoalOutcome(id))
	}
	if repairErr != nil {
		notice("helper-event-repair:"+id, fmt.Sprintf("session %s event rows are pending repair: %v", id, repairErr))
	}
}
