// task_run_place.go gives a task run's place in the queue back while the run
// waits for a person, and takes it again after the answer (#2305 point 3).
//
// A running execution holds one place in one of two pools: the dispatch
// semaphore (dispatch_sema.go, runs in a fresh chat) or the steered admission
// gate (admission.go, main-chat runs and every helper). An execution that
// waits for an approval does no work, so it lends its place to other work.
// After the answer it needs a place again before it may go on: a free one at
// once, else the next one that frees up, before any work that has not
// started, in the order of the answers. No execution runs without a place, so
// the limit holds.
//
// Giving a place back changes the count only. The execution keeps its claim,
// its Stop barrier and its entry in the running tasks.
package agent

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// approvedStepQueuedNotice is the line in the run's chat when an approved
// step has to wait for a place.
const approvedStepQueuedNotice = "Approved. The step starts as soon as a place is free."

// placeReturn is one answered execution's wait for a place. ready is closed
// when the wait is over; granted is written before that and tells whether the
// execution holds a place again (false: the execution ended meanwhile).
type placeReturn struct {
	claim   executionClaim
	ready   chan struct{}
	granted bool
}

// placeReturns keeps the executions of one pool whose place is given back.
// The pool's own lock guards it. away holds every such execution, with a nil
// value while its card is still open; order holds the answered ones, first
// answer first. The zero value is ready to use. One execution has one open
// card at a time: the tool calls of a turn run one after the other.
type placeReturns struct {
	away  map[executionClaim]*placeReturn
	order []*placeReturn
}

// giveBack marks claim's place as given back. It reports false when it
// already is.
func (p *placeReturns) giveBack(claim executionClaim) bool {
	if _, gone := p.away[claim]; gone {
		return false
	}
	if p.away == nil {
		p.away = make(map[executionClaim]*placeReturn)
	}
	p.away[claim] = nil
	return true
}

// comeBack puts claim at the end of the answered row and returns its wait,
// or nil when claim holds its place. Asked again, it returns the same wait.
func (p *placeReturns) comeBack(claim executionClaim) *placeReturn {
	ret, gone := p.away[claim]
	if !gone || ret != nil {
		return ret
	}
	ret = &placeReturn{claim: claim, ready: make(chan struct{})}
	p.away[claim] = ret
	p.order = append(p.order, ret)
	return ret
}

// grantFirst gives a place to the first answered execution. The caller has
// checked that one is free and that the row is not empty.
func (p *placeReturns) grantFirst() {
	ret := p.order[0]
	p.order = p.order[1:]
	delete(p.away, ret.claim)
	ret.granted = true
	close(ret.ready)
}

// endedPlaceReturn is the wait of an execution that is over: it never gets a
// place again.
func endedPlaceReturn(claim executionClaim) *placeReturn {
	ret := &placeReturn{claim: claim, ready: make(chan struct{})}
	close(ret.ready)
	return ret
}

// drop forgets claim's given-back place and ends its wait without a grant. It
// reports whether the place was given back.
func (p *placeReturns) drop(claim executionClaim) bool {
	ret, gone := p.away[claim]
	if !gone {
		return false
	}
	delete(p.away, claim)
	if ret == nil {
		return true
	}
	for i, queued := range p.order {
		if queued == ret {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
	close(ret.ready)
	return true
}

// executionPlaces is what a waiting execution needs from its pool.
type executionPlaces interface {
	// giveBackPlace frees the place claim holds. It reports false when claim
	// holds none here or gave it back already.
	giveBackPlace(claim executionClaim) bool
	// takePlaceAgain takes a place for claim. nil means claim holds one now;
	// otherwise the caller waits on the returned entry.
	takePlaceAgain(claim executionClaim) *placeReturn
	// keepPlace ends claim's absence without waiting: it counts as holding a
	// place again, so its ordinary end takes it off exactly once. The count
	// may pass the limit until then. That starts nothing, it only holds other
	// work back, so it is for an execution that is about to end.
	keepPlace(claim executionClaim)
	// refillPlaces re-checks the limit, which can grow while work waits.
	refillPlaces()
}

// steerPlaces is the steered admission gate as an execution's pool.
type steerPlaces struct{ al *AgentLoop }

func (p steerPlaces) giveBackPlace(claim executionClaim) bool {
	next, hasNext, gave := p.al.steerAdmission().giveBackPlace(claim)
	if hasNext {
		p.al.promoteSteeredExecution(next)
	}
	return gave
}

func (p steerPlaces) takePlaceAgain(claim executionClaim) *placeReturn {
	return p.al.steerAdmission().takePlaceAgain(claim)
}

func (p steerPlaces) keepPlace(claim executionClaim) { p.al.steerAdmission().keepPlace(claim) }

func (p steerPlaces) refillPlaces() { p.al.steerAdmission().refillPlaces() }

// runPlace is one waiting execution's place. A nil runPlace is an execution
// whose place this file does not manage: every method then does nothing. It
// belongs to one goroutine.
type runPlace struct {
	pool  executionPlaces
	claim executionClaim
	away  bool
}

// runPlaceOf returns the place of execution d. dispatch is the semaphore of
// the executor that dispatched d as a task run, nil for any other execution:
// outside the steered gate only such a run holds a place.
func (al *AgentLoop) runPlaceOf(d *executionDisposition, dispatch *DispatchSemaphore) *runPlace {
	switch {
	case d == nil:
		return nil
	case d.steered:
		return &runPlace{pool: steerPlaces{al: al}, claim: d.claim}
	case dispatch != nil:
		return &runPlace{pool: dispatch, claim: d.claim}
	default:
		return nil
	}
}

// giveBack lends the place to other work and reports whether it did.
func (p *runPlace) giveBack() bool {
	if p == nil || !p.pool.giveBackPlace(p.claim) {
		return false
	}
	p.away = true
	return true
}

// keep ends the absence of a place without waiting for one. Every caller that
// gives a place back defers it, so no way out of the wait can leak a place.
func (p *runPlace) keep() {
	if p != nil && p.away {
		p.away = false
		p.pool.keepPlace(p.claim)
	}
}

// placeRecheck is how often a wait for a place looks again at things nobody
// announces: a raised limit, or a Stop that reached the run without waking
// this wait. It is not a deadline.
const placeRecheck = time.Second

// placeAnswer is how a wait for a place ended.
type placeAnswer int

const (
	// placeGranted: the execution holds a place and may go on.
	placeGranted placeAnswer = iota
	// placeStopped: the run was ended. Nothing more may start. The place may
	// still be away; the caller's deferred keep settles the count.
	placeStopped
	// placeEnded: the execution itself is over and never gets a place again.
	placeEnded
)

// takeAgain waits until the execution holds a place again. Only placeGranted
// lets it go on, and stopped is asked once more after every grant, also after
// one that needed no wait. onQueued runs once, after the execution has joined
// the row, only when no place is free. The wake channels (each may be nil)
// make the wait ask stopped at once.
func (p *runPlace) takeAgain(stopped func() bool, onQueued func(), ended, woken, taskEnded <-chan struct{}) placeAnswer {
	if p == nil {
		return placeGranted
	}
	if stopped() {
		return placeStopped
	}
	ret := p.pool.takePlaceAgain(p.claim)
	if ret == nil {
		p.away = false
		return grantedUnless(stopped)
	}
	select {
	case <-ret.ready: // settled already, so nothing is queued
	default:
		if onQueued != nil {
			onQueued()
		}
	}
	for !stopped() {
		recheck := time.NewTimer(placeRecheck)
		select {
		case <-ret.ready:
			recheck.Stop()
			p.away = false
			if !ret.granted {
				return placeEnded
			}
			return grantedUnless(stopped)
		case <-ended:
		case <-woken:
		case <-taskEnded:
		case <-recheck.C:
			p.pool.refillPlaces()
		}
		recheck.Stop()
	}
	return placeStopped
}

func grantedUnless(stopped func() bool) placeAnswer {
	if stopped() {
		return placeStopped
	}
	return placeGranted
}

// askWithPlaceGivenBack runs one approval request of a tool call. While ask
// waits for the person, a task run and the helpers below it lend their place
// to other work; the answer is returned only once the execution holds a place
// again. A Stop in between turns a yes into a refusal: the step does not run.
//
// The approval stays counted as waiting until the place is there. The run
// above therefore keeps holding (holdWhileTreeApprovalWaits) and does not take
// the place its own helper needs.
func (al *AgentLoop) askWithPlaceGivenBack(ctx context.Context, sessionID, turnID string, ask func(context.Context) (bool, string)) (approved bool, denialReason string) {
	defer func() {
		if al.isStopping() && denialReason != "session canceled" {
			approved, denialReason = false, "restart"
			al.abortOnSessionStop(ctx, approved, denialReason, sessionID, turnID)
		}
	}()
	defer approvalWaits.begin(approvalWaitSession(ctx, sessionID))() // #2181 F-O1D-1: a task run's goal loop holds while this waits
	place, run := al.approvalRunPlace(ctx)
	defer place.keep()
	gaveBack := place.giveBack()
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(al.inboundRunContext(), cancel)()
	ts := turnStateFromContext(ctx)
	var check *approvalTaskCheck
	var taskEnded <-chan struct{}
	if run != nil && al.taskExecutor != nil {
		var release func()
		check, release = al.taskExecutor.approvalTask(run.TaskID, run.ID)
		taskEnded = check.ended.Done()
		defer release()
		defer check.beginWait()()
		defer context.AfterFunc(check.ended, func() {
			problem := check.failure()
			// A status change keeps an already-open helper card as before;
			// the run stands down and the answer below cannot start the step.
			// A deleted or unreadable task withdraws every card.
			if problem != nil && (problem.err != nil || ts.transcriptSessionID == run.ID) {
				cancel()
			}
		})()
		if check.failure() != nil {
			ts.requestHardAbort()
			return false, "cancel"
		}
	}
	approved, denialReason = ask(waitCtx)
	al.abortOnSessionStop(ctx, approved, denialReason, sessionID, turnID)
	if check != nil && check.failure() != nil {
		ts.requestHardAbort()
		return false, "cancel"
	}
	if denialReason == "restart" || al.isStopping() { // a closing gateway goes on with nothing
		return approved, denialReason
	}
	if !gaveBack {
		if approved && check != nil && check.awaitRead(waitCtx, al.stopping()) == nil {
			ts.requestHardAbort()
			return false, "cancel"
		}
		return approved, denialReason
	}

	// A Stop is accepted on the execution before it reaches the turn's flags,
	// and a freed place can wake this wait in between: ask both.
	stopAccepted := func() bool { return ts.stopReached() || executionStopPending(ts.opts.executionDisposition) }
	// A shutdown ends only the wait in the row: a free place is taken as usual.
	queued := false
	stopped := func() bool {
		return ctx.Err() != nil || stopAccepted() || queued && al.isStopping() || check != nil && check.ended.Err() != nil
	}
	onQueued := func() {
		if !queued && approved {
			al.noteApprovedStepQueued(run.ID, run.AgentID)
		}
		queued = true
	}
	for place.takeAgain(stopped, onQueued, waitCtx.Done(), ts.cancelWake(), taskEnded) == placeGranted {
		if check == nil || !approved {
			return approved, denialReason
		}
		// Queue in answer order, then read the task even on an immediate grant:
		// a Yes can beat the next scheduled check after deletion.
		current, retry, _ := check.inspect()
		if current != nil && !stopped() {
			return approved, denialReason
		}
		if !retry || stopped() {
			break
		}
		// A read first failed at the grant. Do not hold a place during its
		// retry; enter the answered queue again only if the task recovers.
		place.giveBack()
		if check.awaitRead(waitCtx, al.stopping()) == nil {
			break
		}
	}
	if check != nil && check.failure() != nil {
		ts.requestHardAbort()
		return false, "cancel"
	}
	if !approved {
		return approved, denialReason
	}
	switch {
	case stopAccepted():
		denialReason = "session canceled"
	case al.isStopping():
		denialReason = "restart"
	default:
		denialReason = "cancel"
	}
	logger.InfoCF("agent", "approval: the run ended before its approved step had a place, so the step does not run",
		map[string]any{"session_id": sessionID, "run_session_id": run.ID, "turn_id": turnID, "reason": denialReason})
	al.abortOnSessionStop(ctx, false, denialReason, sessionID, turnID)
	return false, denialReason
}

// stopping is closed once the gateway shuts this loop down, before it waits for
// running tasks. Task runs are detached from that and have to look here. nil
// (a loop built without its constructor) never closes.
func (al *AgentLoop) stopping() <-chan struct{} {
	if al == nil || al.loopCtx == nil {
		return nil
	}
	return al.loopCtx.Done()
}

func (al *AgentLoop) isStopping() bool {
	return al != nil && ((al.loopCtx != nil && al.loopCtx.Err() != nil) || al.inboundRunContext().Err() != nil)
}

// stopReached reports whether a Stop or cancel has reached this turn in any
// form: claimed, asked to end gracefully, or forced.
func (ts *turnState) stopReached() bool {
	if ts.cancelFired.Load() {
		return true
	}
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.gracefulInterrupt || ts.hardAbort
}

// approvalRunPlace returns the place the asking turn holds and the task run it
// belongs to. The place is nil for a turn outside a task run: a helper of an
// ordinary chat keeps its place while its card is open.
func (al *AgentLoop) approvalRunPlace(ctx context.Context) (*runPlace, *session.UnifiedMeta) {
	ts := turnStateFromContext(ctx)
	if ts == nil || ts.opts.executionDisposition == nil {
		return nil, nil
	}
	d := ts.opts.executionDisposition
	var dispatch *DispatchSemaphore
	if al.taskExecutor != nil && (ts.opts.IsTaskRun || taskExecutionFor(ctx, d.claim.SessionID) == d) {
		dispatch = al.taskExecutor.dispatchSema
	}
	place := al.runPlaceOf(d, dispatch)
	if place == nil {
		return nil, nil
	}
	run := al.taskRunAbove(d.claim.SessionID)
	if run == nil {
		return nil, nil
	}
	return place, run
}

// taskRunAbove walks from sessionID up its parent sessions to the session of
// the task run it works for: the first one that carries a task. nil means
// there is none, or the chain cannot be read (logged).
func (al *AgentLoop) taskRunAbove(sessionID string) *session.UnifiedMeta {
	store := al.GetSessionStore()
	if store == nil {
		return nil
	}
	sid := sessionID
	for hop := 0; hop < attendanceMaxHops && sid != ""; hop++ {
		meta, err := store.GetMeta(sid)
		if err != nil || meta == nil {
			fields := map[string]any{"session_id": sessionID, "ancestor_session_id": sid}
			if err != nil {
				fields["error"] = err.Error()
			}
			logger.WarnCF("agent", "approval: the run above could not be read, so the place is kept while the approval waits", fields)
			return nil
		}
		if meta.TaskID != "" {
			return meta
		}
		sid = meta.ParentSessionID
	}
	if sid != "" {
		logger.WarnCF("agent", "approval: the parent chain is too long or has a cycle, so the place is kept while the approval waits",
			map[string]any{"session_id": sessionID, "ancestor_session_id": sid})
	}
	return nil
}

// noteApprovedStepQueued saves approvedStepQueuedNotice in the run's chat and
// shows it to anyone watching. A failed save is logged; the step still runs.
func (al *AgentLoop) noteApprovedStepQueued(sessionID, agentID string) {
	al.noteApprovalWaitInChat(sessionID, agentID, approvedStepQueuedNotice, "queued")
}

// noteApprovalWaitInChat emits the same system line live and on replay.
func (al *AgentLoop) noteApprovalWaitInChat(sessionID, agentID, notice, kind string) {
	entry := session.TranscriptEntry{
		ID: uuid.NewString(), Type: session.EntryTypeSystem, Role: "system",
		Content: notice, AgentID: agentID, Timestamp: time.Now().UTC(),
		ViewMembership: session.ViewMembershipChat,
	}
	store := al.ResolveSessionStore(sessionID)
	if store == nil {
		logger.WarnCF("agent", "approval: the line about the wait could not be saved",
			map[string]any{"session_id": sessionID, "reason": "transcript store unavailable"})
		return
	}
	if err := store.AppendTranscriptStrict(sessionID, entry); err != nil {
		logger.WarnCF("agent", "approval: the line about the wait could not be saved",
			map[string]any{"session_id": sessionID, "error": err.Error()})
		return
	}
	stamp := entry.Timestamp.Format(time.RFC3339Nano)
	al.emitEvent(EventKindError, EventMeta{SessionKey: sessionID, TracePath: "approval." + kind}, ErrorPayload{
		Stage: "approval_" + kind, SessionID: sessionID, Message: entry.Content,
		ChatNotice: &generated.ReplayMessageFrame{
			Type: string(generated.WsFrameTypeReplayMessage), SessionId: sessionID,
			Id: &entry.ID, Role: entry.Role, Content: entry.Content, AgentId: &entry.AgentID, Timestamp: &stamp,
		},
	})
}
