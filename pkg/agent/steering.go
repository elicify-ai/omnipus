package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/routing"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/google/uuid"
)

const (
	// MaxQueueSize bounds ordinary steer messages against a runaway producer.
	// It matches the durable inbox's 200-entry retention tail so anything
	// admitted here remains recoverable there. Upward completion wakes are
	// control flow and deliberately bypass this cap.
	MaxQueueSize = 200
)

// steeringQueue is a thread-safe queue of user messages that can be injected
// into a running agent loop to interrupt it between tool calls.
type steeringQueue struct {
	mu                sync.Mutex
	queues            map[string][]steeringQueueItem
	closedGenerations map[string]int
	terminalizing     map[string]*steeringTerminalTransition
	// aggregateCap is session_messaging.steer_aggregate_body (FR-010): the most
	// UTF-8 body bytes the ordinary items waiting for ONE scope may add up to.
	// Guarded by mu; set at boot and on every reload by SetAggregateCap.
	aggregateCap int
	// copyRemoval holds, per helper session, the mark the run end step sets
	// while it removes that helper's isolated copy (#1979 FR-038). It has
	// its own leaf lock: it is set while mu is held, and read inside a
	// lifecycle record change, which must never wait for mu.
	copyRemovalMu sync.Mutex
	copyRemoval   map[string]*isolationCopyRemovingError
	// reviving counts, per helper session, the revivals between their
	// registration (directly before the instruction is saved) and their end;
	// while one is counted the mark is not set and the copy stays. Memory
	// only, under copyRemovalMu, like the mark.
	reviving map[string]int
}

type steeringTerminalTransition struct {
	done chan struct{}
	// finishingItems captures steers/wakes that arrive after
	// runTerminalTransition has taken its open-scope lock but before the
	// durable terminal commit has fully landed. The closing hand-off
	// (completeSteeredTurn, issue #1020 round-3) revives the child into a
	// new generation carrying these items, never refuses them and never
	// strands them on a now-terminal record. Round-4 correction: every
	// accepted item of one hand-off goes into ONE revival (or one
	// same-generation continuation on delivery failure); the buffer is
	// never GC'd silently.
	finishingItems []steeringQueueItem
	// holdCopyRemoval: the helper's isolated copy is gone (fully or partly)
	// while this window is still open, so its removal mark stays until
	// finishTerminalTransition closes the window (#1979 FR-038).
	holdCopyRemoval bool
}

type steeringQueueItem struct {
	message providers.Message
	wake    *steeringWake
	// resumeOnly carries one post-ceiling continuation of input already in
	// model history. It never re-injects the text or repeats its receipt.
	resumeOnly bool
	// correlationID is issue #870's steering_receipt carrier: set on every
	// item EnqueueSteeringMessage creates (caller-supplied, or server-
	// assigned when blank — see enqueueSteeringMessage), empty for a bare
	// wake with no steer/respond behind it. Travels item->dequeue->
	// pendingMessages->injection unchanged so the receipt stamped at
	// injection (loop_run_turn.go) can name the steer it belongs to.
	correlationID string
	// steerControlID names the delegate steer's durable control-ledger
	// receipt (D4). Empty for items with no ledger receipt (human chat
	// input, wakes, runtime notices).
	steerControlID string
	// transcriptEntryID is the archive entry id of the person's message this
	// item carries (bus.InboundMessage.TranscriptEntryID). Set only for human
	// web/channel input; Stop's FR-024 discard uses it to label the original
	// message "discarded". Empty for every other item.
	transcriptEntryID string
	// origin is who this input came from (§6.18). A channel person's message
	// consumed mid-turn makes the running turn channel-triggered.
	origin inputOrigin
	// leadInstruction marks a delegate steer/respond whose writer's current
	// job origin rides in origin.provenance: consuming it applies that origin
	// to the running steered turn, so its commands from here on run under the
	// instructing turn's origin. Never set for a person's or a notice input.
	leadInstruction bool
	// secretRequestID is server-minted correlation for a reference-only
	// continuation; claimed only when this admitted item is consumed.
	secretRequestID string
	// savePick saves the model picked with this person's message. The queue runs
	// it once, when nothing can refuse the item any more, and never stores it.
	savePick func() error
}

// storePick runs savePick, if any, and removes it from the item.
func (item *steeringQueueItem) storePick() error {
	save := item.savePick
	item.savePick = nil
	if save == nil {
		return nil
	}
	return save()
}

type steeringWake struct {
	messageID           string
	transcriptSessionID string
	agentID             string
}

// newSteeringQueue builds the ordinary steering FIFO. It has one dequeue
// shape (all-at-once, FR-009); the user-selectable mode and its constructor
// argument were deleted by DEL-04.
func newSteeringQueue() *steeringQueue {
	return &steeringQueue{
		queues:            make(map[string][]steeringQueueItem),
		closedGenerations: make(map[string]int),
		terminalizing:     make(map[string]*steeringTerminalTransition),
		aggregateCap:      config.DefaultSMSteerAggregateBodyBytes,
	}
}

// SetAggregateCap installs the waiting-bytes bound (FR-010). A value below 1
// restores the shipped default, matching EffectiveSteerAggregateBody.
func (sq *steeringQueue) SetAggregateCap(n int) {
	if n < 1 {
		n = config.DefaultSMSteerAggregateBodyBytes
	}
	sq.mu.Lock()
	sq.aggregateCap = n
	sq.mu.Unlock()
}

// exceedsAggregate reports whether admitting item would take the waiting
// ordinary bytes past the cap. Equal to the cap is accepted. Caller holds mu.
func (sq *steeringQueue) exceedsAggregate(waiting []steeringQueueItem, item steeringQueueItem) bool {
	return waitingBodyBytes(waiting)+len(item.message.Content) > sq.aggregateCap
}

// waitingBodyBytes sums the UTF-8 body bytes of the ordinary (non-wake) items.
func waitingBodyBytes(items []steeringQueueItem) int {
	total := 0
	for _, it := range items {
		if it.wake == nil {
			total += len(it.message.Content)
		}
	}
	return total
}

// errSteeringQueueFull is the refusal for a scope already holding MaxQueueSize
// items; its text is already a plain, publishable sentence.
var errSteeringQueueFull = errors.New("steering queue is full")

// errSteeringAggregateFull is the refusal for an ordinary item that would take
// the bytes already waiting for one scope past steer_aggregate_body (FR-010).
var errSteeringAggregateFull = errors.New("waiting messages for this chat exceed the allowed total size; wait for the agent to catch up")

var errSteeringScopeClosed = errors.New("steering session finished; use follow_up to continue it")

// normalizeSteeringScope trims a resolved session/routing scope. FR-009 /
// DEL-04 deleted the manual/unscoped fallback: every live caller passes a
// resolved session address, so a blank scope simply stays blank (it is never
// substituted with a shared fallback bucket).
func normalizeSteeringScope(scope string) string {
	return strings.TrimSpace(scope)
}

// pushScope enqueues a steering message for the provided scope.
func (sq *steeringQueue) pushScope(scope string, msg providers.Message) error {
	return sq.pushItemScope(scope, steeringQueueItem{message: msg})
}

func (sq *steeringQueue) pushItemScope(scope string, item steeringQueueItem) error {
	_, err := sq.pushItemScopeChecked(scope, item, nil)
	return err
}

// pushItemScopeChecked serializes enqueue with a lifecycle terminal
// transition (issue #1020 round-3). The protocol has two windows:
//
//  1. An open terminal transition is in flight (runTerminalTransition has
//     installed one for this scope and is running prepare() / transition()
//     underneath the closing hand-off). Items arrive into transition.
//     finishingItems — they are NOT refused, NOT appended to the main
//     queue (which would deadlock the closing hand-off's own recheck), and
//     are drained by the hand-off via drainFinishingItems before the
//     deferred finish() drops the transition. Round-3 turns this into the
//     revival / drop / continue-from-queue contract completeSteeredTurn
//     and reportSteeredSessionTerminalUpward implement.
//  2. No open transition. Items join the main queue under the usual scope
//     check (terminal record refusal via checkOpen, MaxQueueSize cap).
//
// The boolean return is the round-3 finishing-window flag the internal
// enqueueSteeringItemWithStatus uses to record EnqueueStatusPostFinish on
// the caller's return shape. False on every other path.
func (sq *steeringQueue) pushItemScopeChecked(scope string, item steeringQueueItem, checkOpen func() error) (finishing bool, err error) {
	scope = normalizeSteeringScope(scope)
	sq.mu.Lock()
	if removing := sq.copyRemovalRefusal(scope); removing != nil {
		sq.mu.Unlock()
		return false, removing
	}
	if transition := sq.terminalizing[scope]; transition != nil {
		// Round-3 finishing window: accept the item into the transition's
		// own buffer rather than the main queue. The closing hand-off
		// (runTerminalTransition / completeSteeredTurn) reads this buffer
		// on exit and either revives the child into a new generation
		// (post-finish steer) or drops it durably (post-finish wake on a
		// now-terminal record). The pre-round-3 "committing" refusal was
		// deleted: it stranded items pushed by hooks running inside
		// commitSteeredTerminal itself, the exact regression S1 covers.
		if item.wake != nil {
			if queuedSteeringWake(transition.finishingItems, item.wake.messageID) != nil {
				sq.mu.Unlock()
				return true, nil
			}
		} else if len(transition.finishingItems) >= MaxQueueSize {
			sq.mu.Unlock()
			return false, errSteeringQueueFull
		} else if sq.exceedsAggregate(transition.finishingItems, item) {
			sq.mu.Unlock()
			return false, errSteeringAggregateFull
		}
		if err := item.storePick(); err != nil {
			sq.mu.Unlock()
			return false, err
		}
		transition.finishingItems = append(transition.finishingItems, item)
		sq.mu.Unlock()
		return true, nil
	}
	if _, closed := sq.closedGenerations[scope]; closed {
		sq.mu.Unlock()
		return false, fmt.Errorf("%w: %s", errSteeringScopeClosed, scope)
	}
	if checkOpen != nil {
		if err := checkOpen(); err != nil {
			sq.mu.Unlock()
			return false, err
		}
	}
	queue := sq.queues[scope]
	if item.wake != nil {
		// Retries of one durable entry keep one pending wake; dequeueing
		// removes the identity so a later retry may enqueue it again.
		if queuedSteeringWake(queue, item.wake.messageID) != nil {
			sq.mu.Unlock()
			return false, nil
		}
	} else if len(queue) >= MaxQueueSize {
		sq.mu.Unlock()
		return false, errSteeringQueueFull
	} else if sq.exceedsAggregate(queue, item) {
		sq.mu.Unlock()
		return false, errSteeringAggregateFull
	}
	if err := item.storePick(); err != nil {
		sq.mu.Unlock()
		return false, err
	}
	sq.queues[scope] = append(queue, item)
	sq.mu.Unlock()
	return false, nil
}

// runTerminalTransitionWithFinishing is runTerminalTransition's
// round-3 sibling (issue #1020). onFinishing is invoked exactly once at
// the close of runTerminalTransition (after prepare, after the durable
// transition, after the deferred finish), with every item captured in
// the open transition's finishingItems buffer. completeSteeredTurn uses
// this to either revive a post-finish steer into a new generation or
// prepend a refused-commit steer to the main queue so the existing
// retry loop drains it as a same-generation continuation. Pass nil for
// the pre-round-3 behaviour (items in the buffer are GC'd at finish) —
// the round-4 correction is that production callers MUST pass a non-nil
// onFinishing, since silent GC was removed.
func (sq *steeringQueue) runTerminalTransitionWithFinishing(
	scope string,
	prepare func() error,
	transition func() (bool, error),
	onFinishing func(items []steeringQueueItem),
) (started bool, terminal bool, err error) {
	scope = normalizeSteeringScope(scope)
	for {
		sq.mu.Lock()
		if current := sq.terminalizing[scope]; current != nil {
			done := current.done
			sq.mu.Unlock()
			<-done
			continue
		}
		if len(sq.queues[scope]) > 0 {
			sq.mu.Unlock()
			return false, false, nil
		}
		current := &steeringTerminalTransition{done: make(chan struct{})}
		sq.terminalizing[scope] = current
		sq.mu.Unlock()
		finished := false
		finish := func() {
			if !finished {
				sq.finishTerminalTransition(scope, current)
				finished = true
			}
		}
		defer finish()

		// prepare runs while the open transition accepts new items into
		// finishingItems; round-3 wants every accepted item claimed by
		// the caller via the onFinishing closure, so we snapshot items
		// both on the prepare-error path and after the durable transition
		// returns.
		if prepareErr := prepare(); prepareErr != nil {
			sq.mu.Lock()
			items := current.finishingItems
			current.finishingItems = nil
			sq.mu.Unlock()
			if onFinishing != nil {
				onFinishing(items)
			}
			return true, false, prepareErr
		}

		sq.mu.Lock()
		if len(sq.queues[scope]) > 0 {
			sq.mu.Unlock()
			return false, false, nil
		}
		// The finishing mark remains installed, but the queue mutex must be
		// released before the durable transition: a steer arriving even inside
		// commitSteeredTerminal is accepted into finishingItems. Keeping the
		// mutex here deadlocks the committing goroutine when it enqueues.
		sq.mu.Unlock()

		terminal, err = transition()
		sq.mu.Lock()
		items := current.finishingItems
		current.finishingItems = nil
		sq.mu.Unlock()
		if onFinishing != nil {
			onFinishing(items)
		}
		return true, terminal, err
	}
}

// takeSteerReceiptItemsScope removes and returns scope's queued items that
// carry a delegate steer receipt (from the main queue and an open finishing
// buffer), leaving every other item in place and in order.
func (sq *steeringQueue) takeSteerReceiptItemsScope(scope string) []steeringQueueItem {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	scope = normalizeSteeringScope(scope)
	var taken []steeringQueueItem
	split := func(items []steeringQueueItem) []steeringQueueItem {
		kept := items[:0]
		for _, item := range items {
			if item.steerControlID != "" {
				taken = append(taken, item)
				continue
			}
			kept = append(kept, item)
		}
		return kept
	}
	if queue, ok := sq.queues[scope]; ok {
		sq.queues[scope] = split(queue)
	}
	if transition := sq.terminalizing[scope]; transition != nil {
		transition.finishingItems = split(transition.finishingItems)
	}
	return taken
}

// takeHumanItemsScope removes and returns scope's queued items that are
// undelivered human chat input - no delegate steer receipt and not an upward
// wake - from the main queue and an open finishing buffer, leaving everything
// else in place and in order (FR-024).
func (sq *steeringQueue) takeHumanItemsScope(scope string) []steeringQueueItem {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	scope = normalizeSteeringScope(scope)
	var taken []steeringQueueItem
	split := func(items []steeringQueueItem) []steeringQueueItem {
		kept := items[:0]
		for _, item := range items {
			if item.steerControlID == "" && item.wake == nil {
				taken = append(taken, item)
				continue
			}
			kept = append(kept, item)
		}
		return kept
	}
	if queue, ok := sq.queues[scope]; ok {
		sq.queues[scope] = split(queue)
	}
	if transition := sq.terminalizing[scope]; transition != nil {
		transition.finishingItems = split(transition.finishingItems)
	}
	return taken
}

// finishingPending reports whether input was accepted into scope's open
// terminal transition. The completion commit reads it under the record lock:
// accepted before the commit means the current generation continues.
func (sq *steeringQueue) finishingPending(scope string) bool {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	transition := sq.terminalizing[normalizeSteeringScope(scope)]
	return transition != nil && len(transition.finishingItems) > 0
}

// copyRemovalDecision is markCopyRemoval's answer.
type copyRemovalDecision int

const (
	// copyRemovalMarked: the mark is set; the removal may go ahead.
	copyRemovalMarked copyRemovalDecision = iota
	// copyRemovalAccepted: input waits in the finishing window; its round
	// starts in this copy, so nothing is removed or recorded yet.
	copyRemovalAccepted
	// copyRemovalReviving: a revival is under way; nothing is removed, and
	// the run end step takes its withheld path as for copyRemovalAccepted.
	copyRemovalReviving
)

// markCopyRemoval decides, under the queue's lock, whether the run end step
// may remove scope's isolated copy now (#1979 FR-038). Input accepted into
// the open finishing window, or a registered revival, keeps the copy.
// Otherwise it sets the helper's removal mark; from then on an item is
// refused (pushItemScopeChecked), and so is a revival
// (reviveStoppedSessionWith), until clearCopyRemoval.
func (sq *steeringQueue) markCopyRemoval(scope, outcome string) copyRemovalDecision {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	scope = normalizeSteeringScope(scope)
	if transition := sq.terminalizing[scope]; transition != nil && len(transition.finishingItems) > 0 {
		return copyRemovalAccepted
	}
	sq.copyRemovalMu.Lock()
	defer sq.copyRemovalMu.Unlock()
	if sq.reviving[scope] > 0 {
		return copyRemovalReviving
	}
	if sq.copyRemoval == nil {
		sq.copyRemoval = make(map[string]*isolationCopyRemovingError)
	}
	sq.copyRemoval[scope] = &isolationCopyRemovingError{
		refusal: &session.FinalEndRefusal{SessionID: scope, Outcome: outcome},
	}
	return copyRemovalMarked
}

// registerRevival counts a revival of scope that is about to save its
// instruction, unless the removal mark is already set: then it returns the
// mark's refusal and counts nothing. The returned release ends the count
// once; the caller defers it on every exit.
func (sq *steeringQueue) registerRevival(scope string) (release func(), refused error) {
	scope = normalizeSteeringScope(scope)
	sq.copyRemovalMu.Lock()
	defer sq.copyRemovalMu.Unlock()
	if removing := sq.copyRemoval[scope]; removing != nil {
		return func() {}, removing
	}
	if sq.reviving == nil {
		sq.reviving = make(map[string]int)
	}
	sq.reviving[scope]++
	var once sync.Once
	return func() {
		once.Do(func() {
			sq.copyRemovalMu.Lock()
			defer sq.copyRemovalMu.Unlock()
			if sq.reviving[scope]--; sq.reviving[scope] <= 0 {
				delete(sq.reviving, scope)
			}
		})
	}, nil
}

// clearCopyRemoval drops scope's removal mark once the removal result is
// recorded, or once the copy is kept after all.
func (sq *steeringQueue) clearCopyRemoval(scope string) {
	sq.copyRemovalMu.Lock()
	defer sq.copyRemovalMu.Unlock()
	delete(sq.copyRemoval, normalizeSteeringScope(scope))
}

// releaseCopyRemoval drops scope's removal mark once the removal result is
// recorded. held is the refusal the record now gives, nil when the copy was
// kept. When the copy is gone (fully or partly) and the finishing window is
// still open, the mark stays, now saying exactly what the record says (S-1
// for a partly removed copy), until finishTerminalTransition closes that
// window: input arriving before the hand-back is delivered is refused, never
// accepted into a round that could not start (#1979 FR-038). A kept copy, or
// no open window, clears the mark at once.
func (sq *steeringQueue) releaseCopyRemoval(scope string, held *session.FinalEndRefusal) {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	scope = normalizeSteeringScope(scope)
	if transition := sq.terminalizing[scope]; held != nil && transition != nil {
		transition.holdCopyRemoval = true
		sq.copyRemovalMu.Lock()
		if sq.copyRemoval == nil {
			sq.copyRemoval = make(map[string]*isolationCopyRemovingError)
		}
		sq.copyRemoval[scope] = &isolationCopyRemovingError{refusal: held}
		sq.copyRemovalMu.Unlock()
		return
	}
	sq.clearCopyRemoval(scope)
}

// copyRemovalRefusal is scope's removal mark as the refusal, nil without
// one. It takes only the leaf lock, so it is safe inside a record change.
func (sq *steeringQueue) copyRemovalRefusal(scope string) error {
	sq.copyRemovalMu.Lock()
	defer sq.copyRemovalMu.Unlock()
	if removing := sq.copyRemoval[normalizeSteeringScope(scope)]; removing != nil {
		return removing
	}
	return nil
}

// isolationCopyRemovingError is the typed refusal of an item that arrives
// while the run end step removes the helper's clean copy. It carries the
// same session.FinalEndRefusal the record gives once the removal is
// recorded, so every entry point says what it says after the removal:
// Error() is the steer/respond text (C-2, the queue's callers), PersonLine
// the chat line (C-3), RefusalTextFor each delegate action's text. A
// revival is refused with revivalRefusal (C-1 for resume and redirect). It
// is also a closed scope, so wake paths treat it like any finished helper.
type isolationCopyRemovingError struct {
	refusal *session.FinalEndRefusal
}

func (e *isolationCopyRemovingError) Error() string { return e.refusal.ToolText("steer") }

func (e *isolationCopyRemovingError) Unwrap() error { return errSteeringScopeClosed }

// Is makes the refusal match errHelperFinalEnd, so no report adds retry
// advice to it (steer_redirect.go::undeliveredRedirectText).
func (e *isolationCopyRemovingError) Is(target error) bool { return target == errHelperFinalEnd }

// RefusalText is the sentence as written, publishable without the generic
// retry advice (pkg/tools.refusalTexter): a retry can never succeed here.
func (e *isolationCopyRemovingError) RefusalText() string { return e.Error() }

// RefusalTextFor is the text for one delegate action, without its
// "delegate: <action>: " prefix (pkg/tools.reviveFailure).
func (e *isolationCopyRemovingError) RefusalTextFor(action string) string {
	return e.refusal.ToolText(action)
}

// PersonLine is the chat line for a person's direct message (C-3).
func (e *isolationCopyRemovingError) PersonLine() string { return e.refusal.PersonLine() }

// revivalRefusal is the refusal the shared revival point returns, the same
// one it returns once the removal is recorded (revive_final_end.go).
func (e *isolationCopyRemovingError) revivalRefusal() error {
	return &finalEndRefusalError{refusal: e.refusal}
}

// isolationOutcomeWord is a final end as the refusal texts name it, by the
// rule session.FinalEndRefusalFor applies to a recorded removal: done for a
// completed round, failed otherwise.
func isolationOutcomeWord(state session.LifecycleState) string {
	if state == session.LifecycleCompleted {
		return "done"
	}
	return "failed"
}

func (sq *steeringQueue) finishTerminalTransition(scope string, transition *steeringTerminalTransition) {
	sq.mu.Lock()
	if transition.holdCopyRemoval {
		// The window that held the mark closes: from here the recorded
		// removal refuses (releaseCopyRemoval).
		sq.clearCopyRemoval(scope)
	}
	delete(sq.terminalizing, scope)
	delete(sq.closedGenerations, scope)
	close(transition.done)
	sq.mu.Unlock()
}

func (sq *steeringQueue) scopeEmpty(scope string) bool {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	return len(sq.queues[normalizeSteeringScope(scope)]) == 0
}

// drainAllScope removes every queued item regardless of steering mode. It is
// a bounded failure cleanup, not a lifecycle transition, so it never closes
// the non-terminal scope.
func (sq *steeringQueue) drainAllScope(scope string) (string, []steeringQueueItem) {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	scope = normalizeSteeringScope(scope)
	items := append([]steeringQueueItem(nil), sq.queues[scope]...)
	delete(sq.queues, scope)
	return scope, items
}

// reopenScopeForGeneration re-enables enqueue for a non-terminal entry path.
// A same-generation wake may legitimately re-enter after completion was
// deferred; a terminal generation is still rejected by the lifecycle check.
func (sq *steeringQueue) reopenScopeForGeneration(scope string, generation int) {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	scope = normalizeSteeringScope(scope)
	if closedGeneration, closed := sq.closedGenerations[scope]; closed && generation >= closedGeneration {
		delete(sq.closedGenerations, scope)
	}
}

// dequeueScope removes and returns pending steering messages for the provided
// scope. The whole queue is returned (FR-009 / DEL-04: always all-at-once).
func (sq *steeringQueue) dequeueScope(scope string) []providers.Message {
	sq.mu.Lock()
	defer sq.mu.Unlock()

	return steeringMessages(sq.dequeueItemsLocked(normalizeSteeringScope(scope)))
}

// dequeueScopeWithFallback was deleted 2026-09-24 as an unreachable
// ADR-091 leftover (golangci unused): grep found no caller anywhere in
// the repo — dequeueScope (above) is the one actually wired in.

func (sq *steeringQueue) dequeueItemsLocked(scope string) []steeringQueueItem {
	queue := sq.queues[scope]
	if len(queue) == 0 {
		return nil
	}
	// FR-009 / DEL-04: the one FIFO always drains the whole scope at a safe
	// boundary, so the deleted one-at-a-time branch is gone.
	items := append([]steeringQueueItem(nil), queue...)
	delete(sq.queues, scope)
	return items
}

func (sq *steeringQueue) dequeueItemsScope(scope string) (string, []steeringQueueItem) {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	scope = normalizeSteeringScope(scope)
	return scope, sq.dequeueItemsLocked(scope)
}

func (sq *steeringQueue) dequeueItemsScopeWithFallback(scope string) (string, []steeringQueueItem) {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	// FR-009 / DEL-04: the manual fallback scope is deleted, so this now
	// dequeues only the caller's own resolved scope (never a shared bucket).
	scope = normalizeSteeringScope(scope)
	return scope, sq.dequeueItemsLocked(scope)
}

func (sq *steeringQueue) prependItemsScope(scope string, items []steeringQueueItem) {
	if len(items) == 0 {
		return
	}
	sq.mu.Lock()
	defer sq.mu.Unlock()
	scope = normalizeSteeringScope(scope)
	queue := sq.queues[scope]
	pendingWakeIDs := make(map[string]struct{}, len(queue)+len(items))
	for _, queued := range queue {
		if queued.wake != nil {
			pendingWakeIDs[queued.wake.messageID] = struct{}{}
		}
	}
	restored := make([]steeringQueueItem, 0, len(items)+len(queue))
	for _, item := range items {
		if item.wake != nil {
			if _, queued := pendingWakeIDs[item.wake.messageID]; queued {
				// A concurrent retry claimed this message id while the original
				// was dequeued. Keep that queue-resident copy: it owns the
				// canonical position among arrivals under pushItemScope. Moving
				// the restored copy ahead of those arrivals would break their
				// FIFO order. Distinct restored wakes retain their original order.
				continue
			}
			pendingWakeIDs[item.wake.messageID] = struct{}{}
		}
		restored = append(restored, item)
	}
	restored = append(restored, queue...)
	sq.queues[scope] = restored
}

func steeringMessages(items []steeringQueueItem) []providers.Message {
	if len(items) == 0 {
		return nil
	}
	msgs := make([]providers.Message, 0, len(items))
	for _, item := range items {
		msgs = append(msgs, item.message)
	}
	return msgs
}

// len returns the number of queued messages across all scopes.
func (sq *steeringQueue) len() int {
	sq.mu.Lock()
	defer sq.mu.Unlock()

	total := 0
	for _, queue := range sq.queues {
		total += len(queue)
	}
	return total
}

// lenScope returns the number of queued messages for a specific scope.
func (sq *steeringQueue) lenScope(scope string) int {
	sq.mu.Lock()
	defer sq.mu.Unlock()
	return len(sq.queues[normalizeSteeringScope(scope)])
}

// enqueueSteeringFromMessage redirects an inbound bus message into the
// steering queue for the scope that owns the currently running turn for
// this message's chat. Used by sessionWorker.enqueue when a same-scope
// message arrives while the worker is mid-turn, so the agent auto-continues
// with the late-append text rather than starting a fresh turn after.
//
// Returns an error if the routing target cannot be resolved, no turn is
// active for the scope, or the steering queue is full (caller falls back
// to inbox dispatch in that case).
func (al *AgentLoop) enqueueSteeringFromMessage(msg bus.InboundMessage) error {
	route, ag, err := al.resolveMessageRoute(msg)
	if err != nil || ag == nil {
		return fmt.Errorf("enqueueSteeringFromMessage: route resolution failed: %w", err)
	}
	// [Finding 1, ADR-091 fix lane 2 — Q17/D8] The human writing into an
	// open child (D5/Q9): sessionWorker.enqueue only reaches this path while
	// w.inTurn is still true, but a Stop's durable marker lands before its
	// cooperative grace window elapses — a message arriving in that window
	// would otherwise be enqueued into a steering queue whose consumer is
	// about to disappear for good, the false-success Finding 1 closes for the
	// delegate tool's own steer/respond. Only a newer instruction revives it.
	handled, herr := al.reviveInactiveInbound(route, msg)
	if herr != nil {
		return herr
	}
	if handled {
		return nil
	}
	// The steering queue uses route.SessionKey ("agent:<id>:<sid>") — the same
	// key that runTurn registered the active turn under in activeTurnStates.
	pmsg := providers.Message{
		Role:    "user",
		Content: msg.Content,
		Media:   append([]string(nil), msg.Media...),
	}
	// Both trusted origin consumers travel with the input: channel-triggered
	// secret policy and the ranked room-aware approval label.
	origin := inboundInputOrigin(msg)
	origin.approval = al.turnApprovalOrigin(msg, msg.SessionID)
	correlationID := ""
	if isRoomRequestWake(msg) {
		// Preserve the room input's cost-settlement correlation (spec §6.14).
		correlationID = roomSteerCorrelation(msg.TranscriptEntryID)
	}
	// The running turn keeps its model; the pick of a message that joins it
	// counts from the next turn. A failed save rejects the message here, so it
	// runs as its own turn, which reports the failure.
	_, _, err = al.enqueueSteeringMessageWithPick(route.SessionKey, ag.ID, pmsg, correlationID, msg.TranscriptEntryID, origin,
		al.joiningModelPickSaver(msg, route.SessionKey))
	return personSteeringRefusal(err)
}

// personSteeringRefusal is the error a person's message gets when it is
// refused because the helper's isolated copy is being removed: the chat
// line, as written (#1979 C-3, or S-1 for a partly removed copy); nothing
// was queued. Any other error is returned as it is. Every entry point that
// queues a person's message for a helper passes its error through here.
func personSteeringRefusal(err error) error {
	var removing *isolationCopyRemovingError
	if errors.As(err, &removing) {
		return &curatedTurnError{text: removing.PersonLine()}
	}
	return err
}

// reviveInactiveInbound applies ADR-093 D4 when msg's session is terminal or
// stopped for its current generation. handled is true when the instruction is
// owned by a continuation and must not also be enqueued. A blank id, a
// missing store, an unreadable record, or a live record is not handled: the
// caller enqueues as before. When ReviveStoppedSession declines, handled is
// false and the caller enqueues too.
//
// An ordinary root continues as a fresh inbound turn, whose canonical admission
// revives and stamps atomically after handoff (MAJ-003: never steered redispatch
// or a steered instruction write). Damaged
// and legacy rows (nil classify error, not an ordinary root) keep the
// pre-ADR-093 revive-and-redispatch; a classify ERROR — including unreadable
// metadata — fails the enqueue and does NOT revive.
func (al *AgentLoop) reviveInactiveInbound(route routing.ResolvedRoute, msg bus.InboundMessage) (bool, error) {
	if !reviveInboundIsHumanTurn(msg) {
		return false, nil
	}
	sessionID := strings.TrimSpace(msg.SessionID)
	if sessionID == "" {
		return false, nil
	}
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil {
		return false, nil
	}
	rec, err := lifecycle.Load(sessionID)
	if err != nil {
		if errors.Is(err, session.ErrLifecycleNotFound) {
			return false, nil
		}
		logger.ErrorCF("agent", "adr093: could not read the lifecycle record while routing an inbound message",
			map[string]any{"session_id": sessionID, "error": err.Error()})
		return false, fmt.Errorf("enqueueSteeringFromMessage: load %q: %w", sessionID, err)
	}
	// [2026-10-04, in-flight fence] Same split ReviveStoppedSession makes,
	// before any revive: a stop fence still in flight for the record's
	// current generation (state still live) is NOT a landed stop. It is a
	// visible error — false, nil would send the caller to enqueue the
	// message into the dying turn's steering queue, and falling through
	// would revive a session whose turn has not exited yet.
	if lifecycleInFlightStopFence(rec) {
		// #1512 (CA ruling option A): a person's message the sender already
		// stored (TranscriptEntryID) never runs on the dying turn; it is
		// dropped and reported like the queued input the Stop discarded, and
		// handled here so the caller does not run it either. Without a stored
		// entry there is nothing to label: the visible retry refusal below
		// stays, so the message is never lost silently.
		if entryID := strings.TrimSpace(msg.TranscriptEntryID); entryID != "" {
			if derr := al.discardStoppingInput(sessionID, entryID, al.stopDiscardHook(sessionID)); derr != nil {
				logger.WarnCF("agent", "#1512: message dropped while a Stop was in flight; its discarded label failed",
					map[string]any{"session_id": sessionID, "error": derr.Error()})
			}
			return true, nil
		}
		// curatedTurnError: Omnipus-authored refusal text, publishable as
		// written (translate_error.go::userVisibleTurnError).
		return false, &curatedTurnError{text: fmt.Sprintf("enqueueSteeringFromMessage: session %q is stopping (a stop is in flight for its current generation); retry once the stop has landed", sessionID)}
	}
	if !rec.Terminal() && !rec.Stopped() {
		return false, nil
	}
	classifier := NewSteerRecordClassifier(lifecycle, al.ResolveSessionStore(sessionID))
	class, cerr := classifier.Classify(context.Background(), sessionID)
	if cerr != nil {
		return false, fmt.Errorf("enqueueSteeringFromMessage: classify %q: %w", sessionID, cerr)
	}
	by := steer.Principal{Kind: steer.PrincipalKindHuman, ID: msg.GatewayUserID}
	if class == steer.ClassOrdinaryRoot {
		// The detached ordinary turn owns this instruction from here, not the
		// dying turn's steering queue. After handoff its processMessage entry
		// performs the canonical atomic revival+execution stamp. Pre-reviving
		// here would persist a live nil-identity root before that admission.
		// Keep execution asynchronous so the pump is not blocked and a turn
		// error is not mistaken for an enqueue refusal that runs the text twice.
		// The handoff wait inside runRevivedOrdinaryTurn looks the replaced
		// turn up in activeTurnStates under the key runTurn registers it
		// under — resolveScopeKey's output, the same expression processMessage
		// evaluates for THIS message (loop.go). The bare lifecycle id is a
		// different string ("agent:<id>:session:<sid>" vs "<sid>"), and a
		// lookup with it always misses, so the wait never ran and the resumed
		// turn overlapped the turn it replaces while that turn was still
		// appending its final history writes (rev2 review, gate CC-2's
		// overlap half).
		if !al.runRevivedOrdinaryTurn(msg, resolveScopeKey(route, msg.SessionKey)) {
			return false, fmt.Errorf("enqueueSteeringFromMessage: ordinary root %q continuation refused after intake closed: %w", sessionID, context.Canceled)
		}
		return true, nil
	}
	// #1231: msg.TranscriptEntryID is set by the producer only after it
	// durably stored THIS message (the web chat send, a bound connector, the
	// channel intake); the revive then names that entry instead of storing
	// the text a second time.
	store := al.ResolveSessionStore(sessionID)
	undoPick := func() error { return nil }
	savePick := func() error {
		if store == nil {
			return nil // storing the instruction refuses the revive next
		}
		if previous, err := storedModelPick(store, sessionID); err == nil {
			// A newer message's pick stays. One saved between this comparison and the
			// write is still lost.
			undoPick = func() error {
				if now, err := storedModelPick(store, sessionID); err != nil || now != modelPickFromMetadata(msg.Metadata) {
					return err
				}
				return saveModelPick(previous, store, sessionID)
			}
		}
		return savePersonModelPick(msg, store, sessionID)
	}
	revived, rerr := al.reviveStoppedSessionWith(secretCardRevivalContext(msg), sessionID, by, msg.Content, false, strings.TrimSpace(msg.TranscriptEntryID), "", savePick, "")
	if rerr != nil {
		undoErr := undoPick()
		// #1979 C-3 / S-1: the person sees the chat line, as written; no
		// execution starts.
		var finalEnd *finalEndRefusalError
		if errors.As(rerr, &finalEnd) {
			rerr = &curatedTurnError{text: finalEnd.PersonLine()}
		} else {
			rerr = fmt.Errorf("enqueueSteeringFromMessage: revive stopped session %q: %w", sessionID, rerr)
		}
		return false, errors.Join(rerr, undoErr)
	}
	return revived, nil
}

// ReviveStoppedSession implements Finding 1's fix (ADR-091 fix lane 2 —
// founder decision Q17/D8): "a Stop survives a restart; only a newer
// instruction revives the session, as a new generation." Before this,
// SteerCanceller.Revive had zero production callers — a session durably
// stopped at its current generation (a queued child the cascade stamped, or
// a parked child caught by a Stop) could never run again, and the delegate
// tool's own steer/respond enqueued into a steering queue no live turn would
// ever drain, silently orphaning the message.
//
// Returns (false, nil) when the record is neither terminal nor durably
// stopped at its current generation (ADR-093 D4) — the caller's ordinary path
// applies instead. A TERMINAL record (a finished child) takes this same
// revive path — ADR-093 D4 keeps a terminal child resumable until
// housekeeping deletes it; SteerCanceller.Revive accepts both states.
// instruction, when non-blank, is appended to the session's durable history
// BEFORE dispatch, exactly like follow_up's own appendFollowUpInstruction
// (pkg/tools/delegate_followup.go), so the reconstructed turn actually sees
// it.
func (al *AgentLoop) ReviveStoppedSession(ctx context.Context, sessionID string, by steer.Principal, instruction string) (bool, error) {
	return al.reviveStoppedSession(ctx, sessionID, by, instruction, false, tools.ToolJobOrigin(ctx))
}

// ReviveStoppedSessionAsRedirect is ReviveStoppedSession for a redirect: the
// instruction is stored under the "redirect-" entry id. The delegate tool's
// redirect of a stopped helper reaches it through the tools-side steerRedirecter.
func (al *AgentLoop) ReviveStoppedSessionAsRedirect(ctx context.Context, sessionID string, by steer.Principal, instruction string) (bool, error) {
	return al.reviveStoppedSession(ctx, sessionID, by, instruction, true, tools.ToolJobOrigin(ctx))
}

// reviveAfterAvailabilityTestHook is a test-only seam fired right after the
// external-conversation availability decision and before the revival writes
// anything. Always nil in production; never set outside a _test.go file. It lets
// a test land a competing release of the driver in exactly the window NEW-4
// closes.
var reviveAfterAvailabilityTestHook func(sessionID string)

// revivalRegisteredTestHook is a test-only seam fired right after a revival
// is counted and before the record is read again and the instruction is
// saved; no queue lock is held. Nil in production. It lets a test finish a
// removal in exactly the window the second record read closes (#1979
// FR-038).
var revivalRegisteredTestHook func(sessionID string)

// reviveBeforeReservationTestHook is the matching test-only seam fired after the
// revival's own lifecycle read and before the external-conversation reservation,
// so a test can fail the reservation's later reads (NEW-8). Always nil in
// production; never set outside a _test.go file.
var reviveBeforeReservationTestHook func(sessionID string)

// reviveRedirectAnswerHeldTestHook is a test-only seam, nil by default (CA test
// seams ruling, decisions/2026-12-04-ca-l4-test-seams.md). It fires in a
// redirect's own revive right after holdRedirectAnswer handed the redirect's
// mark to the new generation's dispatch, before the dispatch and before the
// mark is dropped (redirectRevived), with no lock held; it may block. A test
// holds a second redirect here to run the first redirect's end decision
// while the second one revives the task. Ids only. Never set outside a
// _test.go file.
var reviveRedirectAnswerHeldTestHook func(sessionID string, generation int)

// reviveStoppedSession is ReviveStoppedSession's body. asRedirect is true only
// for the /stop-redirect delivery (RedirectSteeredSession's waiter and the
// stopped-helper branch of RedirectSessionTurn): the instruction is then
// stored under the same "redirect-<uuid>" transcript id the ordinary-chat
// redirect writes (stop_redirect_root.go::continueOrdinaryAfterStop), which
// is what the SPA keys on to drop the "(interrupted)" marker of the redirected
// turn after reload. Follow-ups, answers and steer completions pass false.
// instructionOrigin is the instructing turn's current job origin when the
// caller captured one from a turn context; a caller without one (a person's
// own-chat revive, a task run feeding its end inputs back) passes none, which
// never changes the target's saved origin.
func (al *AgentLoop) reviveStoppedSession(ctx context.Context, sessionID string, by steer.Principal, instruction string, asRedirect bool, instructionOrigin ...joborigin.Value) (bool, error) {
	origin := joborigin.Value("")
	if len(instructionOrigin) > 0 {
		origin = instructionOrigin[0]
	}
	return al.reviveStoppedSessionWith(ctx, sessionID, by, instruction, asRedirect, "", "", nil, origin)
}

// reviveStoppedSessionWith is reviveStoppedSession with storedEntryID: the id
// of the transcript entry the caller already wrote for this instruction
// (#1231, bus.InboundMessage.TranscriptEntryID), or empty when nobody stored
// it. chatRowText is the text the new chat row shows; "" means the row shows
// instruction itself. See appendSteeredInstructionWith. savePick saves the
// model picked with the instruction, or is nil.
func (al *AgentLoop) reviveStoppedSessionWith(ctx context.Context, sessionID string, by steer.Principal, instruction string, asRedirect bool, storedEntryID, chatRowText string, savePick func() error, instructionOrigin joborigin.Value) (bool, error) {
	if al == nil {
		return false, fmt.Errorf("steer: revive %q: no AgentLoop wired", sessionID)
	}
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil {
		return false, session.ErrLifecycleNotFound
	}
	rec, err := lifecycle.Load(sessionID)
	if err != nil {
		return false, err
	}
	// [2026-10-04, in-flight fence] Stopped() is true for TWO shapes: a
	// landed LifecycleStopped record, OR a stop fence still stamped for the
	// record's CURRENT generation while the state is still live
	// (queued/running/needs_input) — the dying turn has not exited yet.
	// Reviving the fence shape would clear the fence, mark the record queued
	// and clear its ExecutionID, then dispatch a helper turn that admission
	// refuses because the dying turn is still registered — the helper left
	// queued with nobody running it. Refuse visibly instead (the delegate
	// steer/respond closures already make this same refusal before they
	// reach here). A landed LifecycleStopped record and a terminal record
	// still take the revive paths below, exactly as before.
	if lifecycleInFlightStopFence(rec) {
		// curatedTurnError: Omnipus-authored refusal text, publishable as
		// written (translate_error.go::userVisibleTurnError).
		return false, &curatedTurnError{text: fmt.Sprintf("steer: revive %q: session is stopping (a stop is in flight for its current generation); retry once the stop has landed", sessionID)}
	}
	// Neither terminal nor durably stopped for this generation: nothing to
	// revive — the caller's ordinary path applies. (A terminal child takes
	// the revive path below, not this decline branch.)
	if !rec.Terminal() && !rec.Stopped() {
		return false, nil
	}
	// #1214: the stop has landed (record stopped, fence cleared) but the
	// dying turn is still registered. Reviving now would store the
	// instruction and mint a new generation, then admission would refuse the
	// dispatch ("an execution is already registered"), leaving the record
	// queued with nobody running it and the internal text in front of the
	// caller. Wait (bounded) for the old turn to unregister and re-read the
	// record, since a concurrent revive may have moved it meanwhile; if the
	// turn is still registered, refuse visibly before anything is stored.
	if al.getActiveTurnState(sessionID) != nil {
		if !al.awaitTurnUnregistered(ctx, sessionID) {
			return false, &curatedTurnError{text: fmt.Sprintf("steer: revive %q: session is still stopping (its previous turn has not exited yet); retry in a few seconds", sessionID)}
		}
		rec, err = lifecycle.Load(sessionID)
		if err != nil {
			return false, err
		}
		if lifecycleInFlightStopFence(rec) {
			return false, &curatedTurnError{text: fmt.Sprintf("steer: revive %q: session is stopping (a stop is in flight for its current generation); retry once the stop has landed", sessionID)}
		}
		if !rec.Terminal() && !rec.Stopped() {
			// Another revive won while we waited: the session is live
			// again, so the caller's ordinary path (live steering queue)
			// delivers this instruction once.
			return false, nil
		}
	}
	// #1979 C-1..C-3, S-1: a helper whose isolated copy was removed at a clean
	// final end, or of which only part is left, is final. Every revival path
	// reaches this point, so the refusal is decided once here, on the record
	// as last read and before anything is reserved, stored or minted. A
	// session that never had a copy, or whose copy is intact, is unaffected.
	if refusal := finalEndRevivalRefusal(rec); refusal != nil {
		return false, refusal
	}
	// N7 / FR-043: an external-CLI helper that already ran can only continue its
	// retained native CLI conversation. When that conversation is gone (driver
	// released at the end of its episode, or the gateway restarted) the revive
	// refuses visibly, before the instruction is stored or the generation moves,
	// rather than dispatching a turn that starts a fresh CLI conversation inside
	// the old chat.
	// NEW-3/NEW-4: the decision and the hold on the retained driver are one
	// step, and the hold lasts until the revived turn begins (or the revival
	// fails below), so a completion still unwinding cannot release the driver
	// between this check and the dispatch.
	if reviveBeforeReservationTestHook != nil {
		reviveBeforeReservationTestHook(sessionID)
	}
	externalHold, availErr := al.reserveExternalConversation(sessionID, rec)
	if availErr != nil {
		// Only the authored "conversation no longer available" refusal is
		// publishable text. A lifecycle read fault carries store paths: it stays an
		// ordinary wrapped error (cause preserved for logs and errors.Is) and is
		// never given the publishable-text capability (NEW-8).
		// #1857 B16a: the refusal is typed delegation_not_resumable with the
		// helper's CLI fact, keeps the sentinel's identity, and keeps the
		// authored sentence the delegate tool shows the calling agent.
		if errors.Is(availErr, errExternalResumeUnavailable) {
			return false, newResumeUnavailableRefusal(al.executorCLIOf(rec.AgentID), &reviveRefusalError{
				text:  fmt.Sprintf("steer: revive %q: %s", sessionID, errExternalResumeUnavailable.Error()),
				cause: availErr,
			})
		}
		return false, fmt.Errorf("steer: revive %q: %w", sessionID, availErr)
	}
	dispatched := false
	defer func() {
		if !dispatched {
			externalHold.cancel()
		}
	}()
	if reviveAfterAvailabilityTestHook != nil {
		reviveAfterAvailabilityTestHook(sessionID)
	}
	// #1979 FR-038: counted directly before anything is saved, and released
	// on every exit after the generation change. While counted, the run end
	// step keeps the copy; once its removal mark is set, nothing is saved.
	if al.steering != nil {
		release, refused := al.steering.registerRevival(sessionID)
		defer release()
		var removing *isolationCopyRemovingError
		if errors.As(refused, &removing) {
			return false, removing.revivalRefusal()
		}
		if refused != nil {
			return false, refused
		}
	}
	if revivalRegisteredTestHook != nil {
		revivalRegisteredTestHook(sessionID)
	}
	// #1979 FR-038: the removal may have finished completely while this
	// revival waited above, its mark already gone. The record as it is now
	// decides, before anything is saved.
	current, cerr := lifecycle.Load(sessionID)
	if cerr != nil {
		return false, fmt.Errorf("steer: revive %q: re-read the record: %w", sessionID, cerr)
	}
	if refusal := finalEndRevivalRefusal(current); refusal != nil {
		return false, refusal
	}
	// The revived turn is rebuilt from the session, not from the message, so the
	// pick must be there first. Only a failure to store or start is left below.
	if savePick != nil {
		if err := savePick(); err != nil {
			return false, err
		}
	}
	// [Defect 4, ADR-091 fix lane RX-DELIVERY, HIGH] The instruction lands
	// BEFORE the generation is minted, and a failure refuses the revive
	// outright. Both halves matter:
	//   - Ordering: nothing in the lifecycle record is touched until the new
	//     instruction is durable, so a refusal cannot strand a record at a
	//     freshly minted generation in `running` with no turn behind it.
	//   - Refusal: the append used to be fire-and-forget, so a revival whose
	//     new instruction never landed still dispatched — and
	//     reconstructSteeredTurn (wake == nil) then rebuilt the turn from the
	//     last `user` TRANSCRIPT entry, i.e. the ORIGINAL pre-Stop
	//     instruction. The user typed "stop, do X instead" and the session
	//     confidently answered the OLD question, then reported that answer
	//     upward as a real result. Failing the revive is strictly better than
	//     running the wrong instruction.
	if trimmed := strings.TrimSpace(instruction); trimmed != "" {
		if aerr := al.appendSteeredInstructionWith(sessionID, rec.AgentID, trimmed, asRedirect, storedEntryID, chatRowText); aerr != nil {
			return false, fmt.Errorf("steer: revive %q: %w", sessionID, aerr)
		}
	}
	// #1979 FR-038: the removal mark is read inside the record change that
	// starts the next round, so either this revival comes first and the run
	// end step keeps the copy, or the mark comes first and this is refused.
	// The instruction handover runs in the same record change: an accepted
	// instruction replaces a steered target's saved origin with its writer's
	// current origin before the revived turn can read the record, and a
	// refused revival leaves the origin as it was.
	newGeneration, rerr := al.steerCanceller().reviveWithExecution(ctx, sessionID, by, nil, nil,
		func(rec *session.LifecycleRecord) error {
			if al.steering != nil {
				if rerr := al.steering.copyRemovalRefusal(sessionID); rerr != nil {
					return rerr
				}
			}
			applyInstructionOrigin(rec, instructionOrigin, instruction)
			return nil
		})
	var removing *isolationCopyRemovingError
	if errors.As(rerr, &removing) {
		return false, removing.revivalRefusal()
	}
	if rerr != nil {
		// Gate SFH#6: record the failed revive so the D2 launch backstop
		// refuses truthfully instead of send-a-new-message — the user's
		// revive attempt itself just failed, so pointing at "send another
		// message" repeats the failure. Sibling site:
		// reviveRecordForHumanTurn.
		al.markRevivalFailure(sessionID, rerr)
		return false, fmt.Errorf("steer: revive %q: %w", sessionID, rerr)
	}
	// ADR-093 MIN-002 (gate SFH#5): the child revive now resets the
	// session-list status to active with the same helper the human-message
	// path uses, so a resumed child no longer stays "interrupted" in the
	// session list while it runs. Failures are error-logged, never
	// success-pretended (gate SFH#4). The failed-revive memory is dropped
	// too: the session IS live again, so a later refusal must not be
	// mislabelled (gate SFH#6).
	al.clearRevivalFailure(sessionID)
	al.resetUnifiedMetaStatusActive(sessionID)
	// NEW-5/NEW-6: the hold now names the turn that will consume it, so only that
	// turn (reaching the holder, or ending) retires it; a failed dispatch below
	// still cancels this revival's own hold through the deferred owner-clear.
	// The run identity is minted here (exactly what dispatchSteeredSession does)
	// so the hold can name the execution it was dispatched as.
	runID, bootSeq := freshRunID(), al.bootEpochFor()
	externalHold.bind(newGeneration, runID)
	// #2043 HO-3: a task-origin session is dispatched into its task run, not
	// rebuilt from its newest transcript entry; hand the run the instruction
	// so its first turn sends it as the person's latest message
	// (task_revived_instruction.go). Forgotten again if the dispatch fails.
	// redirectMarkID is the own mark of the redirect whose waiter revives
	// here (steer_redirect.go::RedirectSteeredSession). Any other revive
	// takes over the session's oldest mark, as it took the one mark before
	// marks had ids (task_redirect_stop.go::oldestRedirectMarkID).
	ownRedirectRevive := redirectMarkIDFrom(ctx) != 0
	redirectMarkID := redirectMarkIDFrom(ctx)
	if !ownRedirectRevive {
		redirectMarkID = al.taskExecutor.oldestRedirectMarkID(sessionID)
	}
	if instr := strings.TrimSpace(instruction); instr != "" && rec.Origin != nil &&
		rec.Origin.Kind == session.OriginKindTask && al.taskExecutor != nil {
		al.taskExecutor.holdRevivedInstruction(sessionID, newGeneration, instr)
		// A redirect's revive is its one answering turn: the run ends after
		// it as the redirect's Stop would have (task_redirect_stop.go).
		al.taskExecutor.holdRedirectAnswer(sessionID, newGeneration, redirectMarkID)
		if ownRedirectRevive && reviveRedirectAnswerHeldTestHook != nil {
			reviveRedirectAnswerHeldTestHook(sessionID, newGeneration)
		}
		defer func() {
			if !dispatched {
				al.taskExecutor.dropRevivedInstruction(sessionID, newGeneration)
				al.taskExecutor.dropRedirectAnswer(sessionID, newGeneration)
			}
		}()
	}
	// al.dispatchSteeredSession IS steer.SessionLauncher.Dispatch's own body
	// (SteerLauncher.Dispatch, steer_launcher.go: "a thin delegate onto
	// AgentLoop.dispatchSteeredSession") — called directly here, exactly as
	// admission.go::drainSteerQueue already does for its own redispatch, so
	// revival works whether or not the optional externally-injected
	// steer.SessionLauncher (SetSteerSessionLauncher, wired post-boot for
	// pkg/tools callers that cannot import pkg/agent) has been set.
	if _, derr := al.dispatchSteeredSessionWithReservation(ctx, sessionID, newGeneration, false, runID, bootSeq); derr != nil {
		return false, fmt.Errorf("steer: revive %q: dispatch generation %d: %w", sessionID, newGeneration, derr)
	}
	dispatched = true
	// #2043 HO-3: a task run held for this redirect runs again; only this
	// redirect's own mark is dropped.
	al.taskExecutor.redirectRevived(sessionID, redirectMarkID)
	return true, nil
}

// appendSteeredInstruction is ReviveStoppedSession's analogue of
// pkg/tools/delegate_followup.go::appendFollowUpInstruction, for the two
// AgentLoop-native revival paths (a human's message into an open child, and
// the delegate tool's own steer via the steerReviver capability it type-
// asserts al into) rather than the tools-package follow_up flow.
//
// [Defect 4, ADR-091 fix lane RX-DELIVERY] It writes BOTH halves of the pair
// SteerLauncher.Launch already writes for the launch instruction
// (steer_launcher.go: sessions.AddMessage AND
// sessions.AppendTranscriptStrict), and reports whether the instruction
// actually landed. Before this it did neither:
//
//   - The TRANSCRIPT write did not exist. AddMessage writes context.jsonl
//     (the model's history) only, but the turn a revival reconstructs takes
//     its UserMessage from the TRANSCRIPT — steer_reconstruct.go::
//     reconstructSteeredTurn scans transcript.jsonl backwards for the last
//     non-blank `user` entry when wake == nil. So the revived turn re-ran the
//     ORIGINAL pre-Stop instruction even when AddMessage had succeeded.
//   - The ERROR return did not exist. UnifiedStore.AddMessage has no return
//     value at all (it logs internally and tells the caller nothing) and a
//     nil store was a silent no-op, so the caller dispatched regardless.
//
// AppendTranscriptStrict is the strict variant on purpose: it refuses to
// write against a session that does not exist rather than minting an orphan
// directory, and it propagates its transcript.jsonl error — so it is both the
// write the reconstructed turn actually reads AND the one that can report.
// The entry id is fresh per call (a repeat revive is a new instruction, never
// a duplicate of the last one).
//
// asRedirect selects the entry id shape: "redirect-<uuid>" for a /stop-redirect
// instruction (the convention the SPA's clearRedirectedTurnMarkers reads),
// "<sid>-instruction-<uuid>" for every other revival.
func (al *AgentLoop) appendSteeredInstruction(sessionID, agentID, instruction string, asRedirect bool) error {
	return al.appendSteeredInstructionWith(sessionID, agentID, instruction, asRedirect, "", "")
}

// appendSteeredInstructionWith is appendSteeredInstruction with storedEntryID,
// the id of the transcript entry the caller already wrote for this
// instruction (#1231), or empty, and with chatRowText: the text the new chat
// (transcript) row shows. "" means the row shows instruction itself. The
// model history always gets instruction, whatever chatRowText is.
// #2181 (CA ruling 18:03Z): a run-end revive that carries several messages,
// some already shown in the person's chat, passes only the ones the chat does
// not show yet, so no message appears twice. Only the run-end hand-on
// (task_run_end_input.go::handOnRunEndMessages) passes a non-empty value; a
// non-empty value from any other caller needs the Chief Architect's yes first.
func (al *AgentLoop) appendSteeredInstructionWith(sessionID, agentID, instruction string, asRedirect bool, storedEntryID, chatRowText string) error {
	store := al.ResolveSessionStore(sessionID)
	if store == nil {
		return fmt.Errorf("record the new instruction for %q: no session store owns this session", sessionID)
	}
	// #1178 (amendment §4.2): the model-history write is the first half of the
	// pair; if it fails, the revived turn would start without the instruction
	// it was told to run. Return the write's error instead of a false success.
	if err := store.AddMessage(sessionID, "user", instruction); err != nil {
		return fmt.Errorf("record the new instruction for %q in the model history: %w", sessionID, err)
	}
	// #1231: a person's message into a stopped helper's chat is already in
	// the transcript — the chat send persists it before this revive runs and
	// says so with storedEntryID. Appending it again stored one message
	// twice. The decision is by that explicit id only, never by text: when the
	// caller's entry is the newest transcript entry, it is the entry the
	// revived turn reads, and nothing more is written or published. The model
	// history write above still lands: the chat send does not make it.
	if !asRedirect && storedEntryID != "" && transcriptNewestEntryIs(store, sessionID, storedEntryID) {
		return nil
	}
	entryID := sessionID + "-instruction-" + uuid.NewString()
	if asRedirect {
		entryID = "redirect-" + uuid.NewString()
	}
	content := instruction
	if shown := strings.TrimSpace(chatRowText); shown != "" {
		content = shown
	}
	entry := session.TranscriptEntry{
		ID:        entryID,
		Role:      "user",
		AgentID:   agentID,
		Content:   content,
		Timestamp: time.Now().UTC(),
	}
	if err := store.AppendTranscriptStrict(sessionID, entry); err != nil {
		return fmt.Errorf("record the new instruction for %q in the transcript the revived turn reads: %w", sessionID, err)
	}
	// #2043 HO-3: show the saved instruction live in the session's open chat
	// (a task or scheduled run chat is revived here); nothing else on this
	// path publishes it, so it appeared only after a reload.
	al.publishUserEntry(sessionID, entry)
	return nil
}

// EnqueueSteeringMessage is the exported wrapper used by the delegate tool
// after it has synchronously verified the caller's authority for the target
// session. The queue transports the resulting user message plus a
// correlation id for issue #870's steering_receipt: correlationID is the
// caller-supplied id when non-blank, otherwise EnqueueSteeringMessage mints
// a server-assigned one (SubagentStateFrame.yaml's steering_receipt.
// correlation_id: "supplied, when one was supplied; otherwise a
// server-assigned reference"). The resolved id is always returned so the
// caller (the delegate tool's steer action) can hand it back to whoever
// steered, to match a later receipt to this instruction.
//
// Status is the round-3 typed carrier the delegate tool maps onto its
// caller-facing result text (issue #1020 round-3): a "post-finish" status
// means the item landed in a terminal-transition's finishingItems buffer
// rather than the main queue, and the closing hand-off (completeSteeredTurn)
// will either revive the child into a new generation carrying it (steer) or
// drop it durably (wake on a now-terminal record). A normal status means
// the item joined the main queue as before.
func (al *AgentLoop) EnqueueSteeringMessage(scope, agentID string, msg providers.Message, correlationID string) (string, error) {
	resolved, _, err := al.enqueueDelegateSteer(scope, agentID, msg, correlationID, "")
	return resolved, curateSteerRefusal(scope, err)
}

// EnqueueSteeringMessageWithStatus is the rich return shape the round-4
// correction exposes to the delegate tool (issue #1020 round-4
// correction): returns the EnqueueStatus alongside the correlation id so
// the delegate tool's executeSteer can map a PostFinish status onto its
// "queued; the child is finishing and will see it next" caller-facing
// result text — the spec's visible signal that a late steer landed in a
// finishing-window buffer rather than the main queue, and the closing
// hand-off will revive the child into a new generation to consume it.
//
// Kept as a parallel method rather than changing EnqueueSteeringMessage's
// signature so the DelegateSteeringSink interface (pkg/tools/delegate.go)
// and every existing test fake stay unchanged. delegateSteeringSink converts
// the named status to int for the delegate tool's optional-capability type
// assertion (see delegate_followup.go's enqueueSteeringWithStatus), mirroring
// steerReviver's parallel-capability pattern.
func (al *AgentLoop) EnqueueSteeringMessageWithStatus(scope, agentID string, msg providers.Message, correlationID string) (string, EnqueueStatus, error) {
	resolved, status, err := al.enqueueDelegateSteer(scope, agentID, msg, correlationID, "")
	return resolved, status, curateSteerRefusal(scope, err)
}

// enqueueDelegateSteer is the delegate steer/respond enqueue (the exported
// EnqueueSteeringMessage* sink methods). For a steered session it records the
// D4 steer receipt (ledger line first, then the queue push); a push that is
// then refused leaves the receipt superseded with the refusal as its reason,
// never a dangling queued line. Other sessions have no control ledger and
// keep the plain enqueue. instructionOrigin, when non-empty, is the calling
// turn's current job origin: once the instruction is accepted it replaces the
// steered target's saved origin, and the queued item carries it so a running
// target applies it from the first command after it reads the instruction. A
// refused instruction leaves the target's origin as it was.
func (al *AgentLoop) enqueueDelegateSteer(scope, agentID string, msg providers.Message, correlationID string, instructionOrigin joborigin.Value) (string, EnqueueStatus, error) {
	lifecycle := al.GetSessionLifecycleStore()
	sessionID := normalizeSteeringScope(scope)
	if lifecycle == nil {
		return al.enqueueSteeringMessage(scope, agentID, msg, correlationID)
	}
	rec, err := lifecycle.Load(sessionID)
	if errors.Is(err, session.ErrLifecycleNotFound) || (err == nil && rec.SteeredBy == nil) {
		return al.enqueueSteeringMessage(scope, agentID, msg, correlationID)
	}
	if err != nil {
		return "", EnqueueStatusNormal, fmt.Errorf("check steering session lifecycle: %w", err)
	}
	if correlationID, err = callerSteeringCorrelation(correlationID); err != nil {
		return "", EnqueueStatusNormal, err
	}
	if correlationID == "" {
		correlationID = "corr_" + uuid.NewString()
	}
	grant, err := lifecycle.AcceptSteerControl(sessionID, msg.Content, session.StopActorAgent(agentID), correlationID)
	if err != nil {
		return "", EnqueueStatusNormal, err
	}
	item := steeringQueueItem{
		message:         msg,
		correlationID:   correlationID,
		steerControlID:  grant.ControlID,
		origin:          inputOrigin{provenance: instructionOrigin},
		leadInstruction: instructionOrigin != "",
	}
	status, pushErr := al.enqueueSteeringItemWithStatus(scope, agentID, item, func() EnqueueStatus {
		return EnqueueStatusPostFinish
	})
	if pushErr != nil {
		recordErr := lifecycle.RecordSteerControlState(sessionID, grant.ControlID, session.SteerStateSuperseded, "refused: "+pushErr.Error())
		return "", status, errors.Join(pushErr, recordErr)
	}
	al.replaceSteeredOrigin(sessionID, instructionOrigin)
	return correlationID, status, nil
}

// EnqueueSteeringMessageStatus is the rich return shape of the internal
// enqueueSteeringMessage. pkg/agent-internal callers that need to react to
// the round-3 post-finish status read this directly; the public
// EnqueueSteeringMessage wrapper above strips the status to keep the
// pkg/tools DelegateSteeringSink interface unchanged.
func (al *AgentLoop) enqueueSteeringMessage(scope, agentID string, msg providers.Message, correlationID string) (string, EnqueueStatus, error) {
	return al.enqueueSteeringMessageEntry(scope, agentID, msg, correlationID, "", inputOrigin{})
}

// enqueueHumanSteeringMessage queues a person's web/channel message and keeps
// its archive entry id, so a Stop that discards it before delivery (FR-024) can
// label that original message.
func (al *AgentLoop) enqueueHumanSteeringMessage(scope, agentID string, msg providers.Message, transcriptEntryID string) (string, EnqueueStatus, error) {
	return al.enqueueSteeringMessageEntry(scope, agentID, msg, "", transcriptEntryID, inputOrigin{})
}

// enqueueInboundSteeringMessage is enqueueHumanSteeringMessage for an inbound
// message whose origin (§6.18: a channel person, another agent) is known, so
// consuming it mid-turn records that origin on the running turn.
func (al *AgentLoop) enqueueInboundSteeringMessage(scope, agentID string, msg providers.Message, transcriptEntryID string, origin inputOrigin) (string, EnqueueStatus, error) {
	return al.enqueueSteeringMessageEntry(scope, agentID, msg, "", transcriptEntryID, origin)
}

// enqueueSteeringMessageEntryWithOrigin carries a server-derived room-aware
// approval origin through the same per-input carrier and queue admission.
func (al *AgentLoop) enqueueSteeringMessageEntryWithOrigin(scope, agentID string, msg providers.Message, correlationID, transcriptEntryID string, origin approvalOrigin) (string, EnqueueStatus, error) {
	return al.enqueueSteeringMessageEntry(scope, agentID, msg, correlationID, transcriptEntryID, inputOrigin{approval: origin})
}

func (al *AgentLoop) enqueueSteeringMessageEntry(scope, agentID string, msg providers.Message, correlationID, transcriptEntryID string, origins ...inputOrigin) (string, EnqueueStatus, error) {
	var origin inputOrigin
	if len(origins) > 0 {
		origin = origins[0]
	}
	return al.enqueueSteeringMessageWithPick(scope, agentID, msg, correlationID, transcriptEntryID, origin, nil)
}

// enqueueSteeringMessageWithPick is enqueueSteeringMessageEntry for a person's
// message whose model pick savePick saves once the queue accepts it.
func (al *AgentLoop) enqueueSteeringMessageWithPick(scope, agentID string, msg providers.Message, correlationID, transcriptEntryID string, origin inputOrigin, savePick func() error) (string, EnqueueStatus, error) {
	origin.approval = origin.approvalFor(al)
	correlationID, err := callerSteeringCorrelation(correlationID)
	if err != nil {
		return "", EnqueueStatusNormal, err
	}
	if correlationID == "" {
		correlationID = "corr_" + uuid.NewString()
	}
	item := steeringQueueItem{message: msg, correlationID: correlationID, transcriptEntryID: transcriptEntryID, origin: origin, savePick: savePick}
	// onPostFinish fires only when the closing hand-off's transition buffer
	// accepted this item during a terminal transition with non-refusal; its
	// return value becomes enqueueSteeringItemWithStatus's own returned
	// status, so there is nothing left to reconcile here.
	status, err := al.enqueueSteeringItemWithStatus(scope, agentID, item, func() EnqueueStatus {
		return EnqueueStatusPostFinish
	})
	if err != nil {
		return "", status, err
	}
	return correlationID, status, nil
}

// EnqueueStatus is the typed carrier for the round-3 finishing-window
// outcome (issue #1020 round-3, founder ruling Q10 "the subagent decide
// what to do"). pkg/tools's delegate-steer action maps this onto a
// caller-facing text ("queued; the child is finishing and will see it
// next") so a late steer is never silently accepted AND silently dropped.
type EnqueueStatus int

const (
	// EnqueueStatusNormal: the item joined the main queue; it will be
	// consumed by the child's next steering-poll at the next tool boundary.
	EnqueueStatusNormal EnqueueStatus = iota
	// EnqueueStatusPostFinish: the item arrived while the closing hand-off
	// had the scope locked for terminal delivery. It was held in the
	// transition's finishingItems buffer rather than refused; the closing
	// hand-off either revives the child into a new generation carrying it
	// (a steer) or drops it durably (a wake on a now-terminal record).
	EnqueueStatusPostFinish
)

// EnqueueSteeringWake queues an upward wake into an already-live turn while
// retaining the inbox message identity needed by I-3's consumed marker.
// A wake accepted into a terminal-transition finishingItems buffer (round-3
// finishing-window protocol, S3/S4) is held there for the closing hand-off
// to revive or drop; otherwise it joins the main queue as before. The single
// error return does not surface which case occurred — a caller that needs to
// distinguish them uses enqueueSteeringItemWithStatus, whose EnqueueStatus
// does.
func (al *AgentLoop) EnqueueSteeringWake(scope, agentID, transcriptSessionID, messageID string, msg providers.Message) error {
	if strings.TrimSpace(transcriptSessionID) == "" || strings.TrimSpace(messageID) == "" {
		return fmt.Errorf("steering wake requires transcript session id and message id")
	}
	return al.enqueueSteeringItem(scope, agentID, steeringQueueItem{
		message: msg,
		wake: &steeringWake{
			messageID:           messageID,
			transcriptSessionID: transcriptSessionID,
			agentID:             agentID,
		},
	})
}

func (al *AgentLoop) enqueueSteeringItem(scope, agentID string, item steeringQueueItem) error {
	_, err := al.enqueueSteeringItemWithStatus(scope, agentID, item, nil)
	return err
}

// enqueueSteeringItemWithStatus is enqueueSteeringItem's round-3 sibling:
// when the underlying pushItemScopeChecked lands the item in a terminal-
// transition finishingItems buffer (rather than refusing it or joining the
// main queue), onPostFinish is invoked so the caller can record the
// post-finish status in its return shape. The onPostFinish hook is nil-safe
// for callers that don't care (every existing caller except the internal
// post-finish-revival path).
func (al *AgentLoop) enqueueSteeringItemWithStatus(scope, agentID string, item steeringQueueItem, onPostFinish func() EnqueueStatus) (EnqueueStatus, error) {
	if al.steering == nil {
		return EnqueueStatusNormal, fmt.Errorf("steering queue is not initialized")
	}
	// FR-123 / §6.4: an item with no named sender runs under the session's
	// canonical owner. When the scope names an owner (an agent-scoped key, or
	// a stored session's owner) that no longer resolves, the item is refused
	// visibly here — never queued for a drain that would lose it, and never
	// handed to an invented sender. A scope that names no owner at all is
	// queued as before, with no sender attributed.
	if strings.TrimSpace(agentID) == "" {
		ownerID, owner, named := al.steeringScopeOwner(scope)
		if named && owner == nil {
			err := fmt.Errorf("steering refused: the session's owner agent %s no longer exists", ownerID)
			logger.WarnCF("agent", "Steering refused: no canonical owner", map[string]any{
				"scope": normalizeSteeringScope(scope), "owner_agent_id": ownerID,
			})
			return EnqueueStatusNormal, err
		}
		if owner != nil {
			agentID = owner.ID
		}
	}

	var status EnqueueStatus
	// Pushed via pushItemScope directly, not pushScope/pushWakeScope: those
	// two rebuild a steeringQueueItem from only message+wake, which would
	// silently drop correlationID (issue #870) on every enqueue.
	finishing, err := al.steering.pushItemScopeChecked(scope, item, func() error {
		lifecycle := al.GetSessionLifecycleStore()
		if lifecycle == nil {
			return nil
		}
		rec, loadErr := lifecycle.Load(normalizeSteeringScope(scope))
		switch {
		case errors.Is(loadErr, session.ErrLifecycleNotFound):
			return nil
		case loadErr != nil:
			return fmt.Errorf("check steering session lifecycle: %w", loadErr)
		case rec.Terminal():
			return fmt.Errorf("%w: %s", errSteeringScopeClosed, normalizeSteeringScope(scope))
		default:
			return nil
		}
	})
	// Round-3 finishing-window flag: when pushItemScopeChecked lands the
	// item in a terminal-transition finishingItems buffer (rather than
	// refusing it or joining the main queue), record the post-finish
	// status on the caller's return shape via onPostFinish.
	if err == nil && finishing && onPostFinish != nil {
		status = onPostFinish()
	}
	if err != nil {
		logger.WarnCF("agent", "Failed to enqueue steering message", map[string]any{
			"error": err.Error(),
			"role":  item.message.Role,
			"scope": normalizeSteeringScope(scope),
		})
		return status, err
	}

	queueDepth := al.steering.lenScope(scope)
	logger.DebugCF("agent", "Steering message enqueued", map[string]any{
		"role":        item.message.Role,
		"content_len": len(item.message.Content),
		"media_count": len(item.message.Media),
		"queue_len":   queueDepth,
		"scope":       normalizeSteeringScope(scope),
		"status":      int(status),
	})

	meta := EventMeta{
		Source:    "Steer",
		TracePath: "turn.interrupt.received",
	}
	// Attribute the event to the turn that owns THIS scope. A process-wide
	// "first active turn" would report a steer for session B against whichever
	// session happens to be registered first.
	if ts := al.getActiveTurnState(normalizeSteeringScope(scope)); ts != nil {
		meta = ts.eventMeta("Steer", "turn.interrupt.received")
	} else {
		if strings.TrimSpace(agentID) != "" {
			meta.AgentID = agentID
		}
		normalizedScope := normalizeSteeringScope(scope)
		if normalizedScope != "" {
			meta.SessionKey = normalizedScope
		}
	}

	al.emitEvent(
		EventKindInterruptReceived,
		meta,
		InterruptReceivedPayload{
			Kind:       InterruptKindSteering,
			Role:       item.message.Role,
			ContentLen: len(item.message.Content),
			QueueDepth: queueDepth,
		},
	)

	return status, nil
}

func (al *AgentLoop) dequeueSteeringMessagesForScope(scope string) ([]providers.Message, []string) {
	if al.steering == nil {
		return nil, nil
	}
	actualScope, items := al.steering.dequeueItemsScope(scope)
	msgs, correlationIDs, consumed := al.consumeDequeuedSteering(actualScope, items)
	al.noteConsumedOriginsForScope(scope, consumed)
	return msgs, correlationIDs
}

func (al *AgentLoop) dequeueSteeringMessagesForScopeWithFallback(scope string) ([]providers.Message, []string) {
	if al.steering == nil {
		return nil, nil
	}
	actualScope, items := al.steering.dequeueItemsScopeWithFallback(scope)
	msgs, correlationIDs, consumed := al.consumeDequeuedSteering(actualScope, items)
	al.noteConsumedOriginsForScope(scope, consumed)
	return msgs, correlationIDs
}

// noteConsumedOriginsForScope raises the live turn's approval origin with the
// origins of the inputs it just consumed (spec §6.18; the turn polling its
// own scope is the one registered under it).
func (al *AgentLoop) noteConsumedOriginsForScope(scope string, consumed []steeringQueueItem) {
	merged := mergedItemOrigin(consumed)
	if merged.none {
		return
	}
	if v, ok := al.activeTurnStates.Load(scope); ok {
		if ts, ok := v.(*turnState); ok {
			ts.noteConsumedOrigin(merged)
		}
	}
}

// mergedItemOrigin folds the origins of consumed items under the §6.18
// precedence rule (first of the highest class wins).
func mergedItemOrigin(items []steeringQueueItem) approvalOrigin {
	merged := noApprovalOrigin
	for _, item := range items {
		merged = mergeApprovalOrigin(merged, item.origin.approval)
	}
	return merged
}

// dequeueSteeringItemsForScopeWithFallback is dequeueSteeringMessagesForScopeWithFallback's
// item-preserving sibling: used by callers that may need to RESTORE what they
// just dequeued (Continue on a post-dequeue turn failure; abandonQueuedSteering
// on its own panic-recovery path) and therefore need the original
// steeringQueueItem values — wake field included — not just the flattened
// msgs/correlationIDs slices. actualScope is the scope the dequeue actually
// resolved to (scope itself, or the manual fallback scope), the same value a
// restore call must pass to steeringQueue.prependItemsScope.
func (al *AgentLoop) dequeueSteeringItemsForScopeWithFallback(scope string) (actualScope string, consumedItems []steeringQueueItem, msgs []providers.Message, correlationIDs []string) {
	actualScope, consumedItems, msgs, correlationIDs, _ = al.dequeueSteeringItemsForScopeWithFallbackResult(scope)
	return actualScope, consumedItems, msgs, correlationIDs
}

func (al *AgentLoop) dequeueSteeringItemsForScopeWithFallbackResult(scope string) (actualScope string, consumedItems []steeringQueueItem, msgs []providers.Message, correlationIDs []string, err error) {
	if al.steering == nil {
		return normalizeSteeringScope(scope), nil, nil, nil, nil
	}
	actualScope, items := al.steering.dequeueItemsScopeWithFallback(scope)
	msgs, correlationIDs, consumedItems, err = al.consumeDequeuedSteeringResult(actualScope, items)
	return actualScope, consumedItems, msgs, correlationIDs, err
}

// consumeDequeuedSteering flattens dequeued steeringQueueItems into their
// providers.Message payloads and a parallel slice of correlation ids
// (issue #870): correlationIDs[i] is the id — possibly "" for an item with
// none — that belongs to msgs[i]. Kept as a parallel slice rather than a
// field on providers.Message itself: that struct is the literal wire shape
// of an LLM provider request, never a carrier for receipt bookkeeping.
//
// The third return value, consumedItems, is the ORIGINAL steeringQueueItem
// for every index i that made it into msgs/correlationIDs — wake field and
// all — plus any resume-only continuation (which has no new model message).
// A caller that later needs to restore what it just consumed (e.g.
// Continue on a post-dequeue turn failure, or abandonQueuedSteering's own
// panic recovery) can call steeringQueue.prependItemsScope with the SAME
// item shape that was dequeued, rather than reconstructing an approximation
// from the flattened msgs/correlationIDs slices that drops the wake pointer.
func (al *AgentLoop) consumeDequeuedSteering(scope string, items []steeringQueueItem) ([]providers.Message, []string, []steeringQueueItem) {
	msgs, correlationIDs, consumedItems, _ := al.consumeDequeuedSteeringResult(scope, items)
	return msgs, correlationIDs, consumedItems
}

func (al *AgentLoop) consumeDequeuedSteeringResult(scope string, items []steeringQueueItem) ([]providers.Message, []string, []steeringQueueItem, error) {
	if len(items) == 0 {
		return nil, nil, nil, nil
	}
	msgs := make([]providers.Message, 0, len(items))
	correlationIDs := make([]string, 0, len(items))
	consumedItems := make([]steeringQueueItem, 0, len(items))
	al.recordConsumedInputOrigins(scope, items)
	for i, item := range items {
		if item.resumeOnly {
			consumedItems = append(consumedItems, item)
			continue
		}
		if item.secretRequestID != "" {
			message, claimed, claimErr := al.claimSecretSteeringInput(scope, item.secretRequestID)
			if claimErr != nil {
				al.steering.prependItemsScope(scope, items[i:])
				return msgs, correlationIDs, consumedItems, claimErr
			}
			if !claimed {
				continue
			}
			item.message, item.wake = message, nil
		}
		if item.steerControlID != "" {
			// D4: a delegate steer is delivered once its exact text is durable
			// in the session transcript; only then is it handed to the turn
			// and its queue slot released. A failure keeps it queued.
			if err := al.recordDeliveredDelegateSteer(scope, item); err != nil {
				al.steering.prependItemsScope(scope, items[i:])
				// F4: the live tool-boundary polls drop this error, so the
				// refusal is made visible here, to the steering parent.
				al.reportUndeliveredDelegateSteer(scope, item, err)
				return msgs, correlationIDs, consumedItems, err
			}
		}
		if item.wake != nil {
			// A saved helper input is only dequeued here. Placement and its
			// consumed marker wait for the model fence, after all tool results.
			if store := al.GetSessionStore(); store != nil {
				addr, _, savedErr := store.SavedChatInput(item.wake.transcriptSessionID, "saved-input-"+item.wake.messageID)
				if savedErr != nil {
					al.steering.prependItemsScope(scope, items[i:])
					// The live tool-boundary polls drop this error, so it is made
					// visible here; the item stays queued and retryable.
					logger.ErrorCF("agent", "saved helper input could not be looked up; restored to the steering queue",
						map[string]any{"scope": scope, "session_id": item.wake.transcriptSessionID,
							"outcome_id": item.wake.messageID, "error": savedErr.Error()})
					al.publishSavedWakeReadPending(item.wake.transcriptSessionID, item.wake.messageID)
					return msgs, correlationIDs, consumedItems, savedErr
				}
				if addr.EntryID != "" {
					// PW-D15: a card parked after this item was queued holds it.
					// The saved record stays pending for the answer's fence; the
					// claim goes back so nothing treats it as in flight.
					open, cardErr := al.openQuestionCard(item.wake.transcriptSessionID)
					if cardErr != nil {
						al.steering.prependItemsScope(scope, items[i:])
						logger.ErrorCF("agent", "question card unreadable; saved helper input restored to the steering queue",
							map[string]any{"scope": scope, "session_id": item.wake.transcriptSessionID,
								"outcome_id": item.wake.messageID, "error": cardErr.Error()})
						al.publishSavedWakeReadPending(item.wake.transcriptSessionID, item.wake.messageID)
						return msgs, correlationIDs, consumedItems, cardErr
					}
					if open {
						al.releaseWakePublication(item.wake.transcriptSessionID, item.wake.messageID)
						continue
					}
					msgs = append(msgs, item.message)
					correlationIDs = append(correlationIDs, savedWakeCorrelation(item.wake.transcriptSessionID, item.wake.messageID))
					consumedItems = append(consumedItems, item)
					continue
				}
			}
			if err := al.recordAcceptedSteeredInstruction(*item.wake, item.message); err != nil {
				al.steering.prependItemsScope(scope, items[i:])
				slog.Error("agent: accepted steered instruction not recorded; restored unmarked suffix to queue",
					"scope", scope, "message_id", item.wake.messageID, "error", err)
				return msgs, correlationIDs, consumedItems,
					fmt.Errorf("record accepted steered instruction %q: %w", item.wake.messageID, err)
			}
			claimed, err := al.writeSteeringConsumedMarker(*item.wake)
			if err != nil {
				al.steering.prependItemsScope(scope, items[i:])
				slog.Error("agent: steering wake not consumed; restored unmarked suffix to queue",
					"scope", scope, "message_id", item.wake.messageID, "error", err)
				return msgs, correlationIDs, consumedItems,
					fmt.Errorf("write steering consumed marker %q: %w", item.wake.messageID, err)
			}
			// The durable inbox entry behind this wake is acknowledged once its
			// consumed marker exists, by whichever consumer gets here (the
			// acknowledgement is idempotent), exactly as the system-wake path
			// does. A failed acknowledgement is returned, never only logged.
			ackErr := al.ackConsumedSteeringWake(*item.wake)
			if !claimed {
				// Another consumer already consumed this accepted identity:
				// a retry is not a second delivery (ADR-20261004 C1).
				if ackErr != nil {
					al.steering.prependItemsScope(scope, items[i+1:])
					return msgs, correlationIDs, consumedItems, ackErr
				}
				continue
			}
			if ackErr != nil {
				// This consumer owns the input (its marker is written): deliver
				// it, restore the rest, and surface the acknowledgement failure.
				msgs = append(msgs, item.message)
				correlationIDs = append(correlationIDs, item.correlationID)
				consumedItems = append(consumedItems, item)
				al.steering.prependItemsScope(scope, items[i+1:])
				return msgs, correlationIDs, consumedItems, ackErr
			}
		}
		correlationID := item.correlationID
		if item.wake == nil && strings.HasPrefix(correlationID, savedWakeCorrelationPrefix) {
			// PW-SEC-R3: only a wake item mints the saved-wake form. An ordinary
			// item carrying it (an intake that bypassed callerSteeringCorrelation)
			// is delivered as plain text with no receipt, never as another
			// session's saved input.
			logger.ErrorCF("agent", "ordinary steering item carried a reserved saved-wake correlation; receipt dropped",
				map[string]any{"scope": scope})
			correlationID = ""
		}
		msgs = append(msgs, item.message)
		correlationIDs = append(correlationIDs, correlationID)
		consumedItems = append(consumedItems, item)
	}
	return msgs, correlationIDs, consumedItems, nil
}

// writeSteeringConsumedMarker writes the wake's consumed marker once. claimed
// is true only for the consumer that wrote it: that consumer alone delivers
// the input; a concurrent or retried consumer of the same identity skips it.
func (al *AgentLoop) writeSteeringConsumedMarker(wake steeringWake) (claimed bool, err error) {
	store := al.ResolveSessionStore(wake.transcriptSessionID)
	if store == nil {
		return false, fmt.Errorf("no transcript store for session %q", wake.transcriptSessionID)
	}
	return store.AppendTranscriptOnce(wake.transcriptSessionID, session.TranscriptEntry{
		ID:      "consumed-" + wake.messageID,
		Type:    session.EntryTypeSystem,
		Role:    "system",
		Content: "consumed " + wake.messageID,
		AgentID: wake.agentID,
	})
}

// recordPolledFinalConsumed records that parentID already received a
// helper's final hand-back (messageID) through a delegate status or inbox
// poll: the same consumed marker and inbox acknowledgement the hand-back
// wake writes, so that wake finds it consumed and starts no second parent
// turn with the same result (D5, exactly once).
func (al *AgentLoop) recordPolledFinalConsumed(parentID, agentID, messageID string) (alreadyReceived bool, err error) {
	wake := steeringWake{messageID: messageID, transcriptSessionID: parentID, agentID: agentID}
	claimed, err := al.writeSteeringConsumedMarker(wake)
	if err != nil {
		return false, fmt.Errorf("record final %q as received: %w", messageID, err)
	}
	return !claimed, al.ackConsumedSteeringWake(wake)
}

// ackConsumedSteeringWake acknowledges the wake's durable inbox entry in its
// recipient's inbox once its consumed marker exists.
func (al *AgentLoop) ackConsumedSteeringWake(wake steeringWake) error {
	inbox := al.GetMessageInboxStore()
	if inbox == nil {
		return nil
	}
	if err := inbox.Ack(wake.transcriptSessionID, []string{wake.messageID}); err != nil {
		return fmt.Errorf("acknowledge consumed steering wake %q: %w", wake.messageID, err)
	}
	return nil
}

// recordDeliveredDelegateSteer makes an accepted delegate steer durable in
// its session's transcript (once per control id, so a retried consumption
// never writes it twice) and then marks its D4 receipt delivered. Every
// failure is returned; the receipt stays queued.
func (al *AgentLoop) recordDeliveredDelegateSteer(scope string, item steeringQueueItem) error {
	sessionID := normalizeSteeringScope(scope)
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil {
		return fmt.Errorf("deliver steer %q: no lifecycle store for session %q", item.steerControlID, sessionID)
	}
	rec, err := lifecycle.Load(sessionID)
	if err != nil {
		return fmt.Errorf("deliver steer %q: load lifecycle of %q: %w", item.steerControlID, sessionID, err)
	}
	store := al.ResolveSessionStore(sessionID)
	if store == nil {
		return fmt.Errorf("deliver steer %q: no transcript store for session %q", item.steerControlID, sessionID)
	}
	if _, err := store.AppendTranscriptOnce(sessionID, session.TranscriptEntry{
		ID:      steeredInstructionEntryID(item.steerControlID),
		Role:    "user",
		Content: item.message.Content,
		AgentID: rec.AgentID,
	}); err != nil {
		return fmt.Errorf("deliver steer %q: record it in the transcript of %q: %w", item.steerControlID, sessionID, err)
	}
	if err := lifecycle.RecordSteerControlState(sessionID, item.steerControlID, session.SteerStateDelivered, ""); err != nil {
		return fmt.Errorf("deliver steer %q: record its receipt: %w", item.steerControlID, err)
	}
	return nil
}

// reportUndeliveredDelegateSteer logs a delegate steer whose durable
// injection was refused and tells the steering parent, which accepted it,
// that it is still waiting. The steer itself stays queued.
func (al *AgentLoop) reportUndeliveredDelegateSteer(scope string, item steeringQueueItem, cause error) {
	sessionID := normalizeSteeringScope(scope)
	logger.ErrorCF("agent", "steer: an accepted steering instruction could not be saved into the helper's conversation; it stays queued",
		map[string]any{"session_id": sessionID, "control_id": item.steerControlID, "error": cause.Error()})
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil {
		return
	}
	rec, err := lifecycle.Load(sessionID)
	if err != nil {
		logger.ErrorCF("agent", "steer: the parent of a helper could not be told about a refused steering instruction",
			map[string]any{"session_id": sessionID, "error": err.Error()})
		return
	}
	parentID := steerParentSessionID(rec)
	if parentID == "" {
		return
	}
	al.deliverSubagentMessage(parentID, rec, "error",
		fmt.Sprintf("Your steering instruction for helper %s could not be saved into its conversation and has not reached it yet; it stays queued and will be retried: %v", sessionID, cause), nil)
}

// supersedePendingSteers is D5's precedence for a newer Stop: the session's
// pending delegate steers accepted BEFORE that Stop are taken off the queue
// and their receipts marked superseded by it (reason "stop",
// superseded_by_seq the Stop's sequence; D4S-01). A steer accepted after the
// Stop (a later run's input, F1) stays queued. A receipt that cannot be
// written puts its item back and is returned.
func (al *AgentLoop) supersedePendingSteers(sessionID, stopControlID string) error {
	lifecycle := al.GetSessionLifecycleStore()
	if al.steering == nil || lifecycle == nil {
		return nil
	}
	taken := al.steering.takeSteerReceiptItemsScope(sessionID)
	var restore []steeringQueueItem
	var errs []error
	for _, item := range taken {
		superseded, err := lifecycle.SupersedeSteersByStop(normalizeSteeringScope(sessionID), stopControlID, []string{item.steerControlID})
		if err != nil {
			restore = append(restore, item)
			errs = append(errs, fmt.Errorf("supersede steer %q: %w", item.steerControlID, err))
			continue
		}
		if len(superseded) == 0 {
			// Accepted after this Stop (F1): it belongs to a newer run and
			// stays queued for it.
			restore = append(restore, item)
		}
	}
	if len(restore) > 0 {
		al.steering.prependItemsScope(sessionID, restore)
	}
	return errors.Join(errs...)
}

func (al *AgentLoop) pendingSteeringCountForScope(scope string) int {
	if al.steering == nil {
		return 0
	}
	return al.steering.lenScope(scope)
}

func (al *AgentLoop) continueWithSteeringMessages(
	ctx context.Context,
	agent *AgentInstance,
	sessionKey, channel, chatID, workspaceID string,
	steeringMsgs []providers.Message,
	steeringCorrelationIDs []string,
) (string, error) {
	return al.continueWithConsumedSteering(ctx, agent, sessionKey, channel, chatID, workspaceID, "",
		steeringMsgs, steeringCorrelationIDs, nil)
}

// continueWithConsumedSteering runs the ordinary continuation turn for
// dequeued steering, recording the consumed items' origins on that new turn
// (§6.18 / FR-240) — the turn that consumed them did not exist at dequeue.
// transcriptSessionID is the conversation the continuation belongs to; like
// processMessage it gives the turn its transcript context (tool recording,
// secret cards, approval session ids). Empty keeps the context unset.
func (al *AgentLoop) continueWithConsumedSteering(
	ctx context.Context,
	agent *AgentInstance,
	sessionKey, channel, chatID, workspaceID, transcriptSessionID string,
	steeringMsgs []providers.Message,
	steeringCorrelationIDs []string,
	consumedOrigins []inputOrigin,
) (string, error) {
	var transcriptStore *session.UnifiedStore
	if transcriptSessionID != "" {
		transcriptStore = al.ResolveSessionStore(transcriptSessionID)
		if transcriptStore == nil {
			logger.WarnCF("agent", "continuation session_id present but store not found — tool calls will not be recorded",
				map[string]any{"session_id": transcriptSessionID})
			transcriptSessionID = ""
		}
	} else {
		// A session-scoped key names its conversation (release:
		// continuationTranscript); a chat-scoped key stays unbound.
		transcriptSessionID, transcriptStore = al.continuationTranscript(sessionKey)
	}
	origin := noApprovalOrigin
	for _, consumed := range consumedOrigins {
		origin = mergeApprovalOrigin(origin, consumed.approvalFor(al))
	}
	resp, err := al.runAgentLoop(ctx, agent, processOptions{
		approvalOrigin:                origin,
		TranscriptSessionID:           transcriptSessionID,
		TranscriptStore:               transcriptStore,
		SessionKey:                    sessionKey,
		Channel:                       channel,
		ChatID:                        chatID,
		DefaultResponse:               defaultResponse,
		SendResponse:                  false,
		InitialSteeringMessages:       steeringMsgs,
		InitialSteeringCorrelationIDs: steeringCorrelationIDs,
		SkipInitialSteeringPoll:       true,
		ConsumedInputOrigins:          consumedOrigins,
		executionDisposition:          ordinaryDispositionFromContext(ctx),
		// The person's message left over from the last turn saved its pick when
		// it was queued.
		continuesChat: true,
		// FIX 1 (re-review): see AgentLoop.resolveWorkspaceIDForContinuation
		// (loop.go) for the resolution this value is sourced from — this
		// function previously left WorkspaceID unset entirely, degrading a
		// steering-continued turn's tool media to the private/global room.
		WorkspaceID: workspaceID,
	})
	// F9: the ordinary root is settled from its LAST executed turn, so a
	// continuation's outcome replaces the first turn's.
	ordinaryDispositionFromContext(ctx).recordTurnOutcome(err)
	return resp, err
}

// sessionIDFromScopeKey returns the session a scope key names, only for the
// canonical session-key grammar "agent:<agent>:session:<nonempty id>" (parsed
// with routing.ParseAgentSessionKey). Every other key kind names no session,
// including a chat or peer key that merely contains ":session:<id>", a
// prefixless key or a malformed one (gate round 4, architect ruling): reading
// an id out of any ":session:" substring could attribute a turn to a session
// the key does not name. The one parser for continuationTranscript,
// attendanceSessionID and newRoomMeterForOptions.
func sessionIDFromScopeKey(key string) string {
	parsed := routing.ParseAgentSessionKey(key)
	if parsed == nil {
		return ""
	}
	id, ok := strings.CutPrefix(parsed.Rest, "session:")
	if !ok {
		return ""
	}
	return id
}

// continuationTranscript binds a steering continuation to the concrete session
// its session-scoped key "agent:<agent>:session:<id>" names, so the
// continuation's transcript rows (its reply, tool rows and a refused Ask call's
// visible refusal, amendment §1.2 R4) land in that conversation and its audit
// rows name the acting session rather than the routing key (gate round 2,
// code-reviewer F01 residual / security S1 remainder). A chat-scoped key names
// no session, and a session that does not exist has no transcript: both stay
// unbound, exactly as before.
func (al *AgentLoop) continuationTranscript(sessionKey string) (string, *session.UnifiedStore) {
	sessionID := sessionIDFromScopeKey(sessionKey)
	if sessionID == "" {
		return "", nil
	}
	store := al.ResolveSessionStore(sessionID)
	if store == nil {
		return "", nil
	}
	return sessionID, store
}

// errContinuePostDequeueFailure marks a Continue failure that happened AFTER
// steering messages were already destructively dequeued — continueWithSteeringMessages's
// own turn (runAgentLoop -> runTurn) failed with an ordinary error (provider
// error, mid-turn failure) — as opposed to one of the four PRE-dequeue guard
// failures (active-turn guard, ensureHooksInitialized, ensureMCPInitialized,
// agentForSession==nil), none of which ever touch the queue.
//
// session_worker.go's drain-loop retry checks errors.Is against this sentinel
// to decide whether to keep retrying, and the reason the two classes are
// treated differently is cost/side-effect asymmetry, not the error already
// having "had its turn" at classification. The four pre-dequeue causes fail
// before runTurn ever starts, so retrying them re-runs a cheap, local,
// no-LLM-call guard — safe to repeat. A post-dequeue failure means Continue
// already ran runTurn's ordinary, tool-capable turn pipeline (the same one
// every other turn uses, not a restricted variant) against the dequeued
// item(s) before it errored. Retrying that at the outer drain-loop level
// would re-invoke the same tool-capable pipeline from scratch against
// identical restored content, risking re-firing a tool call that already
// succeeded inside the failed attempt — a risk the four pre-dequeue causes
// structurally cannot have, since none of them ever reach runTurn. So the
// drain loop breaks out of its retry loop on this sentinel and lets
// abandonQueuedSteering dequeue-and-report the restored item(s) straight
// away, trading a possible one-off transient miss for never risking a
// duplicated side effect.
var errContinuePostDequeueFailure = errors.New("continue: turn failed after dequeuing steering messages")

// steeringScopeOwner resolves the canonical owner a steering scope names:
// the agent of an agent-scoped key, else the owner of the stored session the
// scope is. named reports whether the scope names an owner at all; owner is
// nil when the named owner does not resolve in the live registry.
func (al *AgentLoop) steeringScopeOwner(scope string) (ownerID string, owner *AgentInstance, named bool) {
	registry := al.GetRegistry()
	key := normalizeSteeringScope(scope)
	if parsed := routing.ParseAgentSessionKey(key); parsed != nil && parsed.AgentID != "" {
		ownerID, named = parsed.AgentID, true
	} else if key != "" {
		if store := al.ResolveSessionStore(key); store != nil {
			if meta, err := store.GetMeta(key); err == nil && meta != nil && strings.TrimSpace(meta.AgentID) != "" {
				ownerID, named = strings.TrimSpace(meta.AgentID), true
			}
		}
	}
	if !named || registry == nil {
		return ownerID, nil, named
	}
	if inst, ok := registry.GetAgent(ownerID); ok {
		return ownerID, inst, true
	}
	return ownerID, nil, true
}

func (al *AgentLoop) agentForSession(sessionKey string) *AgentInstance {
	registry := al.GetRegistry()
	if registry == nil {
		return nil
	}

	// The canonical owner the key names (an agent-scoped key, or a stored
	// session's owner) — a missing owner is nil, never a default agent
	// (FR-123, §6.4).
	_, owner, _ := al.steeringScopeOwner(sessionKey)
	return owner
}

// continuePendingSteering is the one destructive dequeue-and-run path for an
// idle session's queued steering. The ordinary session-worker continuation
// and a steered child's post-turn drain supply different turn runners, but
// both share the same guards, wake-consumption markers, queue restoration and
// post-dequeue error classification here. Keeping that machinery singular is
// what prevents the steered path from becoming a second injection path.
func (al *AgentLoop) continuePendingSteering(
	ctx context.Context,
	sessionKey string,
	run continuationRunner,
) (string, error) {
	return al.continuePendingSteeringWithAgent(ctx, sessionKey, al.agentForSession(sessionKey), run)
}

// continuationRunner runs the turn that consumes one dequeued batch. origins
// are the trusted, server-derived origins of exactly the consumed items, in
// the same order as steeringMsgs; the runner records them on its new turn.
type continuationRunner func(agent *AgentInstance, steeringMsgs []providers.Message, steeringCorrelationIDs []string, origins []inputOrigin) (string, error)

func (al *AgentLoop) continuePendingSteeringWithAgent(
	ctx context.Context,
	sessionKey string,
	agent *AgentInstance,
	run continuationRunner,
) (string, error) {
	// Bug 1 fix (design note "Caller survey"): the active-turn guard must be
	// scoped to THIS session's own key, not the whole activeTurnStates map —
	// GetActiveTurn() ranges the map and returns the first entry found
	// regardless of which session is asking, so an unrelated session's
	// genuinely active turn would wrongly block this session's own drain.
	if active := al.GetActiveTurnBySession(sessionKey); active != nil {
		return "", fmt.Errorf("turn %s is still active", active.TurnID)
	}
	if err := al.ensureHooksInitialized(ctx); err != nil {
		return "", err
	}
	if err := al.ensureMCPInitialized(ctx); err != nil {
		return "", err
	}

	// Bug 2 fix (design note "A bug inside the confirmed bug"): the
	// agentForSession nil-check must run BEFORE the dequeue. Dequeuing is
	// destructive (no peek-without-consume accessor exists) — if it ran first
	// and this check then failed, the just-dequeued messages would sit in
	// local variables that go out of scope on return, gone outright rather
	// than merely stranded in the queue. This reorder is the invariant the
	// drain-loop redesign (session_worker.go) depends on: every Continue
	// error return must leave the steering queue exactly as it was.
	if agent == nil {
		return "", fmt.Errorf("no agent available for session %q", sessionKey)
	}

	actualScope, consumedItems, steeringMsgs, steeringCorrelationIDs, consumeErr := al.dequeueSteeringItemsForScopeWithFallbackResult(sessionKey)
	if len(steeringMsgs) == 0 && !hasSteeringContinuation(consumedItems) {
		return "", consumeErr
	}

	if tool, ok := agent.Tools.Get("send_message"); ok {
		if resetter, ok := tool.(interface{ ResetSentInRound() }); ok {
			resetter.ResetSentInRound()
		}
	}

	origins := make([]inputOrigin, 0, len(consumedItems))
	for _, item := range consumedItems {
		origins = append(origins, item.origin)
	}
	resp, err := run(agent, steeringMsgs, steeringCorrelationIDs, origins)
	// SFH-02: this consumer owns every saved input it dequeued until it exits.
	// A run refused before its turn took the receipts (workspace, provider or
	// model preparation) gives the claims back here; a placed input already
	// released its own, so this is a no-op for it. Wake items are not restored
	// below, so the saved record stays pending for the next legitimate fence.
	al.releaseSavedWakeClaims("", steeringCorrelationIDs)
	if err != nil {
		// Gate finding, CRITICAL: continueWithSteeringMessages's own turn can
		// fail with an ordinary error (provider error, mid-turn failure — the
		// most realistic Continue failure mode) with the queue already
		// destructively drained above and nothing restoring it. Restore the
		// SAME items — wake field and all — exactly as consumeDequeuedSteering's
		// own wake-write-failure branch does (steeringQueue.prependItemsScope),
		// so this failure never silently discards a message nobody sees again.
		// Wrapped in errContinuePostDequeueFailure so the drain-loop retry
		// (session_worker.go processTurn) can tell this apart from a
		// pre-dequeue guard failure and stop retrying immediately instead of
		// re-running the same restored turn from scratch.
		al.steering.prependItemsScope(actualScope, restorableSteeringItems(consumedItems))
		return "", fmt.Errorf("%w: %w", errContinuePostDequeueFailure, err)
	}
	if consumeErr != nil {
		return resp, consumeErr
	}
	return resp, nil
}

// restorableSteeringItems excludes wakes whose consumed marker was already
// written before their turn ran. Restoring those items would append the same
// marker again and could later abandon a wake that recovery already treats as
// consumed. Room inputs were settled by their failed continuation too and
// cannot be restored as new work. Other plain steering remains restorable.
func restorableSteeringItems(items []steeringQueueItem) []steeringQueueItem {
	restored := make([]steeringQueueItem, 0, len(items))
	for _, item := range items {
		if item.wake == nil && !strings.HasPrefix(item.correlationID, roomSteerCorrelationPrefix) {
			restored = append(restored, item)
		}
	}
	return restored
}

// Continue resumes an idle agent by dequeuing any pending steering messages
// and running them through the agent loop. This is used when the agent's last
// message was from the assistant (i.e., it has stopped processing) and the
// user has since enqueued steering messages.
//
// If no steering messages are pending, it returns an empty string.
//
// workspaceID (FIX 1 re-review) is the workspace this continuation should run
// inside — the caller (session_worker.go) resolves it once via
// AgentLoop.resolveWorkspaceIDForContinuation from the ORIGINAL triggering
// message and threads it straight through; Continue has no message of its
// own to resolve it from (only the already-collapsed sessionKey/channel/
// chatID), so it cannot recompute this value itself.
func (al *AgentLoop) Continue(ctx context.Context, sessionKey, channel, chatID, workspaceID string) (string, error) {
	return al.continueSession(ctx, sessionKey, channel, chatID, workspaceID, "")
}

// continueSession is Continue for a known conversation: transcriptSessionID
// (the continuation target's session id) gives the continuation turn the same
// transcript context processMessage gives a direct turn.
func (al *AgentLoop) continueSession(ctx context.Context, sessionKey, channel, chatID, workspaceID, transcriptSessionID string) (string, error) {
	return al.continuePendingSteering(ctx, sessionKey,
		func(agent *AgentInstance, steeringMsgs []providers.Message, steeringCorrelationIDs []string, origins []inputOrigin) (string, error) {
			return al.continueWithConsumedSteering(
				ctx, agent, sessionKey, channel, chatID, workspaceID, transcriptSessionID,
				steeringMsgs, steeringCorrelationIDs, origins,
			)
		})
}

// collectDescendantTurnIDs walks activeTurnStates and returns the turn IDs of
// every turnState whose routingSessionID matches sessionID. This is the
// canonical session-match predicate shared by Interrupt's whole-chat cascade
// and RequestCancel so both callers produce an identical descendants list.
//
// ADR-057 FR-015 (role-B predicate, one of the seven post-W13): rebased from
// transcriptSessionID onto routingSessionID — see turnState.routingSessionID's
// doc comment (turn.go) for the full identity-split rationale, including the
// post-ADR-091 derivation that replaced the direct copy this paragraph
// describes. Pre-D1 (before the deleted spawnSubTurn, pkg/agent/subturn.go,
// ADR-057 U7, overwrote a child's routingSessionID
// onto its root's) this is behaviourally IDENTICAL to the old
// transcriptSessionID match: routingSessionID defaults to a turn's own
// transcriptSessionID at construction (newTurnState, turn.go), and every
// descendant's transcriptSessionID is itself still inherited verbatim
// pre-D1. Post-D1 it remains the correct match: routingSessionID keeps being
// inherited verbatim through the whole subtree while transcriptSessionID
// becomes each delegate's own distinct, store-backed session id.
//
// The returned slice is freshly allocated; modifying it does not affect the
// sync.Map. Returns nil (not an error) when no matching turns are found.
func (al *AgentLoop) collectDescendantTurnIDs(sessionID string) []string {
	var ids []string
	al.activeTurnStates.Range(func(key, value any) bool {
		ts, ok := value.(*turnState)
		if !ok {
			slog.Error("activeTurnStates contains non-*turnState value",
				"session_key", key, "value_type", fmt.Sprintf("%T", value))
			return true
		}
		if string(ts.routingSessionID) == sessionID {
			ids = append(ids, ts.turnID)
		}
		return true
	})
	return ids
}

// InterruptScope names how far a graceful (Interrupt) or hard
// (InterruptSessionHard) interrupt cascades from the turn(s) matching id.
// ADR-057 D8/FR-041: this is the mandatory third argument that collapses the
// four pre-existing entry points (InterruptSession, InterruptSessionHard,
// InterruptBySessionKey, InterruptBySessionKeyHard) into two — one per
// escalation stage — so the compiler forces every caller to name its
// intent. There is no zero-value default that means "pick one for me": the
// only two values are ScopeSubtree and ScopeSelfOnly, and every call site
// must write one of them out.
type InterruptScope int

const (
	// ScopeSubtree reaches the turn(s) matching id AND every turn currently
	// descended from them, walked via the LIVE in-memory parentTurnID chain
	// (collectLiveDescendantTurnStates). Rooted at a CHAT's own session id
	// this reaches the whole delegation tree — byte-identical to the old
	// InterruptSession/InterruptSessionHard cascade, because every member of
	// a chat's tree shares that chat's routingSessionID (resolveInterruptAnchors's
	// Range fallback already finds all of them directly; the descendant walk
	// on top is redundant-but-harmless in that case). Rooted at a DELEGATE's
	// own sessionKey (found via the point-lookup half of
	// resolveInterruptAnchors) it reaches exactly that delegate and its own
	// descendants — never the parent, never a sibling (FR-042, AC-8). This is
	// the NEW capability D8/R-13 add: `delegate action=cancel` moves from
	// "that one turn" to "that child's subtree", closing the
	// grandchild/background-shell leak D4 names.
	ScopeSubtree InterruptScope = iota
	// ScopeSelfOnly reaches EXACTLY the turn(s) resolveInterruptAnchors finds
	// for id — no descendant walk. This is the old
	// InterruptBySessionKey/InterruptBySessionKeyHard direct point-lookup
	// behaviour, byte-identical when id is a delegate's own sessionKey (the
	// only shape any current caller uses it with).
	ScopeSelfOnly
)

// String renders the scope for logs/audit trails.
func (s InterruptScope) String() string {
	switch s {
	case ScopeSubtree:
		return "subtree"
	case ScopeSelfOnly:
		return "self_only"
	default:
		return fmt.Sprintf("InterruptScope(%d)", int(s))
	}
}

// resolveInterruptAnchors finds the LIVE turnState(s) that id addresses,
// trying BOTH mechanisms the four now-collapsed functions used separately —
// exactly the confusion class D8 exists to end, now unified behind one
// resolver instead of left for a caller to pick between:
//
//  1. A direct point Load keyed by sessionKey — the exact mechanism
//     InterruptBySessionKey/InterruptBySessionKeyHard used. Hits when id is
//     a delegate's own sessionKey: turn.go's registerActiveTurn/
//     registerTurnIfAbsent register a delegated child's turnState under its
//     own child session id (SessionKey: childID; pre-ADR-091, the deleted
//     spawnSubTurn did this same registration), which is always unique per
//     delegation regardless of the transcriptSessionID/routingSessionID
//     identity split.
//  2. Only if that misses, a Range matching string(ts.routingSessionID) ==
//     id — the exact mechanism InterruptSession/InterruptSessionHard used
//     (ADR-057 FR-015 role-B predicate, rebased from transcriptSessionID).
//     Hits when id is a CHAT's own session id: a root chat turn is
//     registered under a composite "agent:<id>:<peer>" sessionKey
//     (pkg/routing.BuildAgentPeerSessionKey), never the plain session id, so
//     a point Load with the plain id can never hit it — only the Range,
//     matching on the field every member of that chat's tree shares.
//
// Trying the point Load first is deliberate and load-bearing, not an
// optimization: a delegate's own routingSessionID is NOT its own distinct
// id — it is inherited verbatim from the chat root (turnState.routingSessionID's
// doc comment, turn.go) — so a Range-only lookup keyed on a delegate's own id
// would find zero matches for a delegate address, and if it were instead
// matched against the delegate's shared routingSessionID it would reach the
// whole chat tree, exactly the sibling/cousin-reaching bug #577 fixed. The
// point Load's key space (sessionKey) is the only namespace in which a
// delegate's own address is genuinely unique.
func (al *AgentLoop) resolveInterruptAnchors(id string) []*turnState {
	if id == "" {
		return nil
	}
	if val, ok := al.activeTurnStates.Load(id); ok {
		ts, ok := val.(*turnState)
		if !ok || ts == nil {
			// A Load hit but the value is not a *turnState: activeTurnStates
			// is keyed by sessionKey and every Store puts a *turnState in it
			// (turn.go registerActiveTurn / clearActiveTurnStateEntry), so a
			// non-conforming value means the registry is corrupted. Log the
			// invariant violation at Error and fall through to "no anchor" —
			// there is no live turn to interrupt via this path.
			slog.Error("activeTurnStates contains non-*turnState value",
				"session_key", id, "value_type", fmt.Sprintf("%T", val))
			return nil
		}
		return []*turnState{ts}
	}
	var anchors []*turnState
	al.activeTurnStates.Range(func(key, value any) bool {
		ts, ok := value.(*turnState)
		if !ok {
			slog.Error("activeTurnStates contains non-*turnState value",
				"session_key", key, "value_type", fmt.Sprintf("%T", value))
			return true
		}
		if string(ts.routingSessionID) == id {
			anchors = append(anchors, ts)
		}
		return true
	})
	return anchors
}

// collectLiveDescendantTurnStates returns every turnState currently
// registered in al.activeTurnStates whose parentTurnID chain leads back to
// rootTurnID — i.e. every LIVE turn descended, at any depth, from the turn
// identified by rootTurnID. rootTurnID itself is never included.
//
// KNOWN LIMITATION, stated rather than silently shipped: this walk only
// reaches a descendant through a chain of turnStates that are ALL still
// live. If an intermediate delegate has already finished and been cleared
// from activeTurnStates while ITS OWN child survives (an orphaned
// background/Critical delegate — the exact scenario ADR-045's watchdog,
// pkg/agent/orphan_watch.go, exists to police), that surviving grandchild is
// unreachable through this chain alone. This is a non-issue for
// ScopeSubtree rooted at a CHAT's own session id (the common case, and the
// only shape any current caller uses): resolveInterruptAnchors's Range
// fallback already finds every such orphan directly via its own
// (permanently root-inherited) routingSessionID, with no chain-walk needed —
// this function then only adds members the Range missed, which is nothing
// in that case. It is a real, narrower gap for ScopeSubtree rooted at a
// NON-root delegate whose own subtree contains a mid-chain orphan; no
// FR/BDD/AC in ADR-057's W13 scope exercises that combination, and the
// durable SteeringSessionID walk (D3/D7) — which does not have this gap,
// because it is not in-memory — is reserved by D4 for non-turn resources
// off the escalation path, not for this in-memory turn cascade.
func (al *AgentLoop) collectLiveDescendantTurnStates(rootTurnID string) []*turnState {
	if rootTurnID == "" {
		return nil
	}
	// Snapshot every live turnState once so parentTurnID chains can be walked
	// in memory without repeated sync.Map iteration.
	var all []*turnState
	al.activeTurnStates.Range(func(_, value any) bool {
		if ts, ok := value.(*turnState); ok && ts != nil {
			all = append(all, ts)
		}
		return true
	})

	// Fixed-point BFS from rootTurnID over the in-memory snapshot's
	// parentTurnID edges. N is bounded by the shared performance admission
	// limit, so the repeated O(N) passes
	// below cost nothing in practice.
	reached := map[string]bool{rootTurnID: true}
	var result []*turnState
	for changed := true; changed; {
		changed = false
		for _, ts := range all {
			if reached[ts.turnID] {
				continue
			}
			if reached[ts.parentTurnID] {
				reached[ts.turnID] = true
				result = append(result, ts)
				changed = true
			}
		}
	}
	return result
}

// resolveInterruptTargets resolves id + scope into the concrete set of LIVE
// turnStates a caller's cascade must reach: exactly the anchor(s)
// resolveInterruptAnchors finds for ScopeSelfOnly, or the anchor(s) PLUS
// their live descendants (collectLiveDescendantTurnStates) for ScopeSubtree.
// Shared by Interrupt and InterruptSessionHard so the two escalation stages
// always agree on which turns are in scope (FR-042, AC-8).
func (al *AgentLoop) resolveInterruptTargets(id string, scope InterruptScope) []*turnState {
	anchors := al.resolveInterruptAnchors(id)
	if len(anchors) == 0 || scope == ScopeSelfOnly {
		return anchors
	}
	seen := make(map[string]bool, len(anchors))
	targets := make([]*turnState, 0, len(anchors))
	for _, ts := range anchors {
		if !seen[ts.turnID] {
			seen[ts.turnID] = true
			targets = append(targets, ts)
		}
	}
	for _, anchor := range anchors {
		for _, d := range al.collectLiveDescendantTurnStates(anchor.turnID) {
			if !seen[d.turnID] {
				seen[d.turnID] = true
				targets = append(targets, d)
			}
		}
	}
	return targets
}

// markTurnsCancelling sets turnState.cancelling on every turn in targets —
// the GATE half of the chain-reaction supersession of ADR-057 FR-024 (see
// that field's own doc comment, turn.go, for the full mechanism). Called by
// BOTH Interrupt and InterruptSessionHard, right after resolving targets and
// before any interrupt signal actually fires, so the two cancel surfaces that
// share this resolution (RequestCancel's chat-wide Stop, and
// `delegate action=cancel`'s per-delegate cascade — both ultimately call
// Interrupt/InterruptSessionHard) get the gate uniformly with one change.
// Idempotent: setting an already-true flag is harmless, so calling this from
// both Interrupt (PHASE A) and InterruptSessionHard (PHASE B) for the SAME
// target is not a bug — it is redundant-but-safe, exactly like this file's
// existing resolveInterruptTargets sharing.
func markTurnsCancelling(targets []*turnState) {
	for _, ts := range targets {
		ts.cancelling.Store(true)
	}
}

// Interrupt gracefully cancels the turn(s) addressed by id, according to
// scope. FR-6, FR-10, FR-12a, FR-15, FR-41.
//
// ADR-057 D8/FR-041 collapses the four pre-existing entry points
// (InterruptSession, InterruptSessionHard, InterruptBySessionKey,
// InterruptBySessionKeyHard) into this function (graceful) and
// InterruptSessionHard (hard, same file), both now taking a mandatory
// InterruptScope so the compiler forces every caller to name its intent —
// see resolveInterruptAnchors and InterruptScope's doc comments for the full
// mechanism and the #577 reconciliation.
//
// The cascade spawns a goroutine per resolved target that calls
// requestGracefulInterrupt AND providerCancel in parallel so the in-flight
// LLM HTTP request is aborted immediately (FR-12a) rather than waiting for
// the stream to drain naturally within the 3s graceful window.
//
// Returns the list of turn IDs that received the cancel signal. The cancel
// handler includes this in the turn_canceled audit/transcript entry when
// scope is ScopeSubtree rooted at a chat. Returns an error only if id is
// empty. No matching live turn is not an error — callers treat it as a
// no-op (was_fired=false for a chat-wide Stop; "already terminated" for a
// delegate cancel, whose caller ownership was already verified before
// reaching here).
func (al *AgentLoop) Interrupt(id string, scope InterruptScope, hint string) (descendants []string, err error) {
	if id == "" {
		return nil, fmt.Errorf("empty session_id")
	}

	targets := al.resolveInterruptTargets(id, scope)
	if len(targets) == 0 {
		return nil, nil // no active turn — caller emits turn_cancel_attempt{was_fired:false}
	}
	// [Chain-reaction supersession of ADR-057 FR-024 — the GATE half] Mark
	// every resolved target as cancelling FIRST, before anything else in this
	// function — see turnState.cancelling's doc comment (turn.go) for the
	// full mechanism, INCLUDING the ADR-091 fix lane RX-SUBTURN finding that
	// grep finds no current reader of this flag (cancelling.Load()) anywhere
	// in the repo. This was what actually closed the "a new child born
	// during cancellation escapes it" race: recursion (the fresh re-scan/
	// chain-reaction-latch machinery elsewhere in this file and cancel.go)
	// only ever reaches a child that has ALREADY registered, or is ALREADY
	// known to be imminent — it cannot stop a spawn that has not even been
	// attempted yet. Pre-ADR-091, the deleted spawnSubTurn (subturn.go)
	// checked this flag, walking the parentTurnState ancestor chain, before
	// creating any new child.
	markTurnsCancelling(targets)
	for _, ts := range targets {
		descendants = append(descendants, ts.turnID)
	}

	var wg sync.WaitGroup
	for _, ts := range targets {
		// capture loop variable (Go 1.22+ per-iteration scoping)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					logger.ErrorCF("agent", "Panic in Interrupt goroutine",
						map[string]any{"panic": r, "turn_id": ts.turnID})
				}
			}()
			// FR-12a: call providerCancel first so the in-flight HTTP stream is
			// aborted immediately, before the graceful-interrupt flag is polled.
			ts.mu.Lock()
			pc := ts.providerCancel
			ts.mu.Unlock()
			if pc != nil {
				pc()
			}
			if ts.requestGracefulInterrupt(hint) {
				al.emitEvent(
					EventKindInterruptReceived,
					ts.eventMeta("Interrupt", "turn.interrupt.received"),
					InterruptReceivedPayload{
						Kind:    InterruptKindGraceful,
						HintLen: len(hint),
					},
				)
			}
		}()
	}
	wg.Wait()
	return descendants, nil
}

// InterruptSessionHard escalates a previously-graceful cancel to a hard
// abort for the turn(s) addressed by id, according to scope. Called at t=3s
// after Interrupt per FR-11. See InterruptHard (below) for the legacy
// process-wide single-turn path, which takes no session id and is out of
// scope for this collapse (FR-041).
//
// ADR-057 D8/FR-041: this is the hard-escalation half of the two-function
// collapse — see Interrupt's doc comment for the full mechanism. It keeps
// the name InterruptSessionHard (one of the four retired names) rather than
// "InterruptHard" specifically to avoid colliding with the existing
// zero-argument process-wide InterruptHard below.
//
// Returns the list of turn IDs that received the hard-abort signal.
func (al *AgentLoop) InterruptSessionHard(id string, scope InterruptScope, hint string) (descendants []string, err error) {
	if id == "" {
		return nil, fmt.Errorf("empty session_id")
	}

	targets := al.resolveInterruptTargets(id, scope)
	if len(targets) == 0 {
		return nil, nil
	}
	// Chain-reaction supersession of ADR-057 FR-024 — GATE half; see
	// Interrupt's identical call site (above) for the full rationale.
	// Idempotent against a target Interrupt already marked moments earlier
	// (the common PHASE-A-then-PHASE-B ordering) — atomic.Bool.Store(true)
	// twice is harmless.
	markTurnsCancelling(targets)
	for _, ts := range targets {
		descendants = append(descendants, ts.turnID)
	}

	var wg sync.WaitGroup
	for _, ts := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					logger.ErrorCF("agent", "Panic in InterruptSessionHard goroutine",
						map[string]any{"panic": r, "turn_id": ts.turnID})
				}
			}()
			// requestHardAbort sets hardAbort and fires providerCancel+turnCancel
			// atomically (see turn.go:requestHardAbort). The else branch executes
			// only when hardAbort was already true — meaning a concurrent caller
			// already flipped the flag and fired providerCancel. We re-fire it here
			// defensively in case its providerCancel pointer was reset between the
			// two calls (e.g. a new turn started on the same turnState slot).
			if !ts.requestHardAbort() {
				ts.mu.Lock()
				pc := ts.providerCancel
				ts.mu.Unlock()
				if pc != nil {
					pc()
				}
			}
			al.emitEvent(
				EventKindInterruptReceived,
				ts.eventMeta("InterruptSessionHard", "turn.interrupt.received"),
				InterruptReceivedPayload{
					Kind: InterruptKindHard,
				},
			)
		}()
	}
	wg.Wait()
	return descendants, nil
}

// sessionTurnsStillAlive returns every turnState matching sessionID
// (routingSessionID equality — ADR-057 FR-015 role-B predicate, rebased from
// transcriptSessionID; the same predicate Interrupt/InterruptSessionHard's
// whole-chat Range fallback and collectDescendantTurnIDs use) that has NOT
// yet finished (turnState.IsAlive()).
//
// Root cause this closes: RequestCancel's PHASE B/C escalation timers
// (pkg/agent/cancel.go) used to
// gate hard-abort escalation on `activeTurn.IsAlive()` alone, where
// activeTurn is the SINGLE hook resolved once via GetActiveTurnHookForSession
// — which always prefers the ROOT turn when one exists (see that method's
// doc comment). A background (async) delegate sub-turn shares the parent's
// transcriptSessionID but is a SEPARATE turnState; when the root/parent turn
// finishes gracefully within the 3s escalation window (routine — the
// graceful providerCancel() an interrupt fires usually unwinds the root's
// own in-flight LLM call almost immediately), `activeTurn.IsAlive()` goes
// false and the OLD code skipped InterruptSessionHard for the WHOLE
// session — never reaching the still-running child at all. The child's own
// graceful nudge (also delivered by Interrupt's cascade) only aborts
// its CURRENT in-flight LLM call; because the retry loop only treats a
// canceled call as terminal when THIS turn's own hardAbortRequested() is
// true (pkg/agent/loop.go, the `errors.Is(err, context.Canceled)` checks),
// an un-hard-aborted child simply retries with a fresh, uncanceled context
// and keeps running — invisibly, for as long as its own task takes (minutes,
// for a multi-step delegate) — until it resurfaces, sometimes concurrently
// with a later, unrelated delegate call on the same session.
//
// Callers use this to decide whether ANY turn in the session cascade —
// not just the one originally resolved — is still alive and therefore
// still needs the hard-abort escalation.
func (al *AgentLoop) sessionTurnsStillAlive(sessionID string) []*turnState {
	if sessionID == "" {
		return nil
	}
	var alive []*turnState
	al.activeTurnStates.Range(func(key, value any) bool {
		ts, ok := value.(*turnState)
		if !ok {
			slog.Error("activeTurnStates contains non-*turnState value",
				"session_key", key, "value_type", fmt.Sprintf("%T", value))
			return true
		}
		if string(ts.routingSessionID) == sessionID && ts.IsAlive() {
			alive = append(alive, ts)
		}
		return true
	})
	return alive
}

// ====================== SubTurn Result Polling ======================
//
// dequeuePendingSubTurnResults was deleted 2026-09-24 as an unreachable
// ADR-091 leftover (golangci unused): grep found no caller anywhere in the
// repo.

// ====================== Hard Abort ======================

// HardAbort immediately cancels the running agent loop for the given session,
// cascading the cancellation to all child SubTurns. This is a destructive operation
// that terminates execution without waiting for graceful cleanup.
//
// Use this when the user explicitly requests immediate termination (e.g., "stop now", "abort").
// For graceful interruption that allows the agent to finish the current tool and summarize,
// use a session-scoped steer instead.
func (al *AgentLoop) HardAbort(sessionKey string) error {
	tsInterface, ok := al.activeTurnStates.Load(sessionKey)
	if !ok {
		return fmt.Errorf("no active turn state found for session %s", sessionKey)
	}

	ts, ok := tsInterface.(*turnState)
	if !ok {
		return fmt.Errorf("invalid turn state type for session %s", sessionKey)
	}

	logger.InfoCF("agent", "Hard abort triggered", map[string]any{
		"session_key":            sessionKey,
		"turn_id":                ts.turnID,
		"depth":                  ts.depth,
		"initial_history_length": ts.initialHistoryLength,
	})

	// IMPORTANT: Trigger cascading cancellation FIRST to stop all child SubTurns
	// from adding more messages to the session. This prevents race conditions
	// where rollback happens while children are still writing.
	// Use isHardAbort=true for hard abort to immediately cancel all children.
	ts.Finish(true)

	if ts.session != nil {
		return ts.restoreSession(ts.currentAgent())
	}

	return nil
}

// ====================== ADR-053 S3: Typed SessionMessage Transport ======================
//
// GENERALIZATION, not a new mechanism (BOM discipline, delivery brief
// DoD-11): a parent->child `steer`/`respond` SessionMessage is translated
// into the SAME providers.Message this file has always queued and injected
// into the CHILD's steering-queue scope via the EXISTING
// enqueueSteeringMessage — same MaxQueueSize, same drain-at-tool-boundary
// semantics, same skip-remaining-batch behavior (INV-3). No second queue,
// no second injection path is introduced.
//
// Correlation routing for `respond` (INV-4 — answers a parked `question` by
// correlation_id, out-of-order safe) happens ONE LAYER UP, at the caller
// (pkg/tools/delegate.go's respond action): it validates correlation_id
// against the child's parked SessionLifecycleRecord.NeedsInput before ever
// reaching here, and a native child parked on `question(wait=true)` has
// exactly one open correlation at a time — so by the time
// DeliverSessionMessage runs, "which question is this answering" is already
// resolved; only the answer TEXT needs to reach the child's next turn.

// ErrSessionMessageNotTurnInjectable is returned by DeliverSessionMessage
// for any SessionMessage kind that is not a parent->child turn injection
// (steer/respond). Every other kind — child->parent reporting
// (progress/checkpoint/artifact/blocker/question/error/
// handback) and engine/session_to_ui kinds (revision_entry/goal_status) —
// is inbox/UI delivery, not a turn injection, and must be routed to the
// durable inbox (pkg/session.MessageInboxStore) or the bounded typed wake
// (AsyncNotifier.WakeParent, async_notifier.go) instead. Distinguishable via
// errors.Is so a bus-consumer wiring (another wave) can branch on it rather
// than treating it as a hard failure.
var ErrSessionMessageNotTurnInjectable = errors.New("agent: session message kind is not a turn injection")

// sessionMessageEnvelope is the minimal shape every SessionMessage variant
// flattens inline (ADR-034 precedent) — used here only to read
// SessionId/Text for the two turn-injectable kinds without a full
// per-variant switch.
type sessionMessageTextEnvelope struct {
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
}

// DeliverSessionMessage is the single entry point that turns a typed
// ADR-053 SessionMessage into the appropriate EXISTING delivery mechanism.
// For `kind: steer` and `kind: respond` (both parent->child), it enqueues
// the message's Text as a providers.Message into the CHILD's steering-queue
// scope (childSessionKey — the same "agent:<id>:<sid>" scope key runTurn
// registers the active turn under, mirroring enqueueSteeringFromMessage's
// own scope resolution) via the existing enqueueSteeringMessage, so it
// lands at the child's next tool boundary exactly like a chat steer does
// today. Any other kind returns ErrSessionMessageNotTurnInjectable — it is
// the caller's job to route those to the inbox/wake mechanisms instead.
func (al *AgentLoop) DeliverSessionMessage(_ context.Context, childSessionKey, childAgentID string, msg generated.SessionMessage) error {
	kind, err := msg.Discriminator()
	if err != nil {
		return fmt.Errorf("agent: session message: malformed envelope: %w", err)
	}

	switch kind {
	case "steer", "respond":
		raw, merr := msg.MarshalJSON()
		if merr != nil {
			return fmt.Errorf("agent: session message: marshal: %w", merr)
		}
		var env sessionMessageTextEnvelope
		if uerr := json.Unmarshal(raw, &env); uerr != nil {
			return fmt.Errorf("agent: session message: kind %q: %w", kind, uerr)
		}
		if strings.TrimSpace(env.Text) == "" {
			return fmt.Errorf("agent: session message: kind %q: empty text", kind)
		}
		_, _, enqErr := al.enqueueSteeringMessage(childSessionKey, childAgentID, providers.Message{
			Role:    "user",
			Content: env.Text,
		}, "")
		return enqErr
	default:
		return fmt.Errorf("%w: kind %q", ErrSessionMessageNotTurnInjectable, kind)
	}
}

// awaitTurnUnregistered waits until sessionID has no registered turn (the
// same registration checkNewAdmission refuses on), bounded by the forced
// stop (cancelHardAbortDelay) plus stopSettleMargin, as AwaitStoppedTurns
// is. It reports whether the registration is gone. #2181 / #1214.
func (al *AgentLoop) awaitTurnUnregistered(ctx context.Context, sessionID string) bool {
	deadline := time.Now().Add(cancelHardAbortDelay + stopSettleMargin)
	for {
		if al.getActiveTurnState(sessionID) == nil {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// transcriptNewestEntryIs reports whether the newest transcript entry of
// sessionID has the id entryID — the entry a caller already stored for the
// instruction being revived (#1231). Identity only, never text. Any other
// answer (a newer entry after it, an unknown id, an unreadable transcript) is
// false, so the instruction is appended as before: the revived turn must never
// start without reading it.
func transcriptNewestEntryIs(store *session.UnifiedStore, sessionID, entryID string) bool {
	entries, err := store.ReadTranscript(sessionID)
	if err != nil {
		logger.WarnCF("agent", "#1231: could not read the transcript before recording a revive instruction; appending it",
			map[string]any{"session_id": sessionID, "entry_id": entryID, "error": err.Error()})
		return false
	}
	if len(entries) == 0 {
		return false
	}
	if newest := entries[len(entries)-1].ID; newest != entryID {
		logger.WarnCF("agent", "#1231: the stored message is not the newest transcript entry; appending the revive instruction",
			map[string]any{"session_id": sessionID, "entry_id": entryID, "newest_entry_id": newest})
		return false
	}
	return true
}
