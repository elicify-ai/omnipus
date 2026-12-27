// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// The run end step of an isolated helper's own copy (#1979 FR-012, FR-013,
// FR-025, FR-027, FR-038), in this order:
//
//  1. The round's end mark rides its final record (stampIsolationEndMark,
//     inside the terminal commit), before any check. The final record never
//     changes afterwards.
//  2. publishCommittedFinal, the one place every terminal commit of every
//     helper kind publishes through, runs runIsolationEnd before the
//     hand-back: a message already accepted for the helper keeps the copy
//     for its next round; something still using the copy (a running
//     background command of the helper, or a live helper, or a background
//     command of a helper, below it in the same copy, stopped or not) keeps
//     it, with nothing checked, removed or handed over; otherwise the
//     end-of-copy check (gitevidence.CheckChildCopy), then removal of a
//     clean copy (gitevidence.RemoveChildCopy) or the hand-over of a changed
//     one only through gitevidence.FetchChildCopy, followed by
//     gitevidence.WorkOutsideBranch (yes, no or not checked).
//  3. The result goes in a separate later isolation update line of the same
//     generation (session.LifecycleStore.AppendIsolationUpdate), and one
//     notice tells the parent, before the hand-back.
//
// A restart between 1 and 3 leaves the copy and its binding: the boot pass
// (recoverIsolationEnd) tells the parent the folder and that no result was
// recorded, and runs no check, removal or hand-over. A restart after 3 sends
// the recorded notice again under the same id unless the parent's receipt
// shows it handled. A clean end that removed
// the copy is final; a later round of that helper is refused.

// isolationEndResult is what one run end settled.
type isolationEndResult struct {
	// removed: the whole copy is gone; the binding is cleared.
	removed bool
	// deferred: nothing was checked (inUse: something still ran in it).
	deferred bool
	inUse    bool
	changed  *bool
	fetched  bool
	// fetchFailure is git's own output from a failed hand-over.
	fetchFailure     string
	outside          bool
	outsideUnchecked bool
	checkFailure     string
	notRemoved       string
	// partlyRemoved: a removal that stopped partway (the folder remains,
	// not intact).
	partlyRemoved bool
	// withheld: a message was accepted before the removal (FR-038); the
	// copy stays for the next round and nothing is recorded.
	withheld bool
}

// stampIsolationEndMark puts the round's end mark on the final record cur
// when cur has an intact copy of its own. runID is the committing run.
func stampIsolationEndMark(cur *session.LifecycleRecord, runID string) {
	if cur == nil || !cur.Isolation.Bound() || cur.Isolation.Survivor() {
		return
	}
	marked := *cur.Isolation
	marked.EndMark = &session.IsolationEndMark{RunID: runID, At: time.Now().UTC()}
	cur.Isolation = &marked
}

// helperResultWaiting reports whether a result of one of sessionID's own
// helpers is still on its way to it (FR-038): a wake for it is in flight, or
// its inbox holds an unacknowledged final hand-back or fatal error from a
// helper it steers. Other saved messages, such as a sub-helper's copy notice,
// do not count. An inbox or record that cannot be read counts as waiting, so
// the copy is kept.
func (al *AgentLoop) helperResultWaiting(sessionID string) bool {
	if al.sessionWakeInFlight(sessionID) {
		return true
	}
	waiting, err := al.unconsumedHelperFinal(sessionID)
	if err != nil {
		logger.WarnCF("agent", "steer: complete: isolated copy kept: waiting results could not be read",
			map[string]any{"session_id": sessionID, "error": err.Error()})
		return true
	}
	return waiting
}

// unconsumedHelperFinal scans sessionID's unacknowledged inbox entries for a
// final hand-back or fatal error sent up by one of its own helpers.
func (al *AgentLoop) unconsumedHelperFinal(sessionID string) (bool, error) {
	inbox := al.GetMessageInboxStore()
	lifecycle := al.GetSessionLifecycleStore()
	if inbox == nil || lifecycle == nil {
		return false, nil
	}
	cursor := ""
	for {
		msgs, next, more, err := inbox.Drain(sessionID, "", cursor, session.DefaultInboxUnackedMax)
		if err != nil {
			return false, fmt.Errorf("read the inbox of %q: %w", sessionID, err)
		}
		for _, m := range msgs {
			sender, final := helperFinalSender(m)
			if !final {
				continue
			}
			child, loadErr := lifecycle.Load(sender)
			if loadErr != nil {
				return false, fmt.Errorf("read helper %q of %q: %w", sender, sessionID, loadErr)
			}
			if child.SteeringSessionID() == sessionID {
				return true, nil
			}
		}
		if !more || next == cursor {
			return false, nil
		}
		cursor = next
	}
}

// helperFinalSender returns the sending session of a final hand-back or a
// fatal error sent from a child to its parent.
func helperFinalSender(m generated.SessionMessage) (string, bool) {
	kind, _ := m.Discriminator()
	switch kind {
	case "handback":
		v, err := m.AsSessionMessageHandback()
		if err == nil && v.Mode == generated.SessionMessageHandbackModeFinal &&
			v.Direction == generated.SessionMessageHandbackDirectionChildToParent {
			return v.SessionId, true
		}
	case "error":
		v, err := m.AsSessionMessageError()
		if err == nil && v.Fatal && v.Direction == generated.SessionMessageErrorDirectionChildToParent {
			return v.SessionId, true
		}
	}
	return "", false
}

// isolationNoticeID is the deterministic id of a round's isolation notice,
// so a repeated delivery is deduplicated by the parent's inbox.
func isolationNoticeID(sessionID string, generation int) string {
	return session.IsolationNoticeID(sessionID, generation)
}

// runIsolationEnd settles the copy whose end mark the committed final
// carries, records the result and tells the parent. It does nothing when
// the round has no unsettled end mark of this commit (no copy of its own,
// or already settled), so a repeated publication never checks twice.
func (al *AgentLoop) runIsolationEnd(ctx context.Context, rec *session.LifecycleRecord, commit *session.FinalDeliveryCommit) error {
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil || rec == nil || commit == nil {
		return nil
	}
	cur, err := lifecycle.Load(rec.SessionID)
	if err != nil {
		return fmt.Errorf("steer: complete: isolated copy: read %q: %w", rec.SessionID, err)
	}
	if cur.Generation != commit.Generation || !cur.Isolation.EndUnsettled() || cur.Isolation.EndMark.RunID != commit.CommitID {
		return nil
	}
	// FR-038: a message accepted for this helper starts its next round in
	// this same copy; nothing is checked, removed or handed over.
	if al.steering != nil && al.steering.finishingPending(rec.SessionID) {
		return nil
	}
	// #1979: a result on its way to a completed helper starts its next round
	// in this copy too.
	if cur.State == session.LifecycleCompleted && al.helperResultWaiting(rec.SessionID) {
		return nil
	}
	c := *cur.Isolation
	var res isolationEndResult
	// held is the refusal the record gives once the result below is
	// recorded; nil while the copy is kept.
	var held *session.FinalEndRefusal
	users, usersErr := al.isolationCopyUsers(cur)
	switch {
	case usersErr != nil:
		res = isolationEndResult{deferred: true, notRemoved: "it could not be checked whether anything still uses it: " + usersErr.Error()}
	case len(users) > 0:
		res = isolationEndResult{deferred: true, inUse: true}
	default:
		var marked bool
		var reloadErr error
		mayRemove := func() bool {
			if al.steering == nil {
				return true
			}
			if al.steering.markCopyRemoval(rec.SessionID, isolationOutcomeWord(cur.State)) != copyRemovalMarked {
				return false
			}
			marked = true
			// A revival that started a new round before the mark keeps the
			// copy; one after it is refused by the mark.
			again, loadErr := lifecycle.Load(rec.SessionID)
			if loadErr != nil {
				reloadErr = loadErr
				return false
			}
			ok := again.Generation == commit.Generation &&
				(again.State != session.LifecycleCompleted || !al.helperResultWaiting(rec.SessionID))
			if ok && isolationCopyRemovingTestHook != nil {
				isolationCopyRemovingTestHook(rec.SessionID)
			}
			return ok
		}
		// The mark goes only after the result below is recorded, on every
		// path; the recorded marker refuses from then on. A copy that is
		// gone keeps it, saying what the record says, until the finishing
		// window closes.
		defer func() {
			if marked {
				al.steering.releaseCopyRemoval(rec.SessionID, held)
			}
		}()
		res = settleIsolationCopyGuarded(context.WithoutCancel(ctx), c, workspace.WorkspaceDir(omnipusHome(), cur.WorkspaceID), mayRemove)
		if reloadErr != nil {
			return fmt.Errorf("steer: complete: isolated copy at %s kept: re-read %q before the removal: %w", c.Path, rec.SessionID, reloadErr)
		}
	}
	if res.withheld {
		// FR-038: a message accepted during the check, or a new round begun
		// before the removal, keeps this same copy for that round.
		return nil
	}
	helper := al.isolationHelperName(cur.AgentID, cur.Is3P)
	settled := settledIsolationCopy(c, res, helper)
	line := isolationEndLine(helper, *settled, res)
	var recordErr error
	if res.removed {
		removed := &session.IsolationCopyRemoved{Outcome: cur.State, RemovedAt: time.Now().UTC(), EndNotice: line}
		ended := *cur
		ended.IsolationCopyRemoved = removed
		held = session.FinalEndRefusalFor(&ended)
		recordErr = lifecycle.AppendIsolationUpdate(rec.SessionID, commit.Generation, commit.CommitID, nil, removed)
	} else {
		settled.EndNotice = line
		ended := *cur
		ended.Isolation, ended.IsolationCopyRemoved = settled, nil
		held = session.FinalEndRefusalFor(&ended)
		recordErr = lifecycle.AppendIsolationUpdate(rec.SessionID, commit.Generation, commit.CommitID, settled, nil)
	}
	if recordErr != nil {
		recordErr = fmt.Errorf("steer: complete: isolated copy at %s: the result could not be recorded: %w", c.Path, recordErr)
	}
	noticeErr := deliverIsolationNotice(ctx, al.getUpwardDeliverer(), cur, line)
	if !res.removed {
		al.saveIsolationNoticeLine(cur, line)
	}
	return errors.Join(recordErr, noticeErr)
}

// saveIsolationNoticeLine gives the person's chat the notice of a copy that
// stays, as one "finished" helper line per round (the round's fixed notice id
// keeps it to one). It runs before the hand-back is published. A line that
// cannot be saved is logged with the helper's session id and the cause and is
// deliberately not returned: the hand-back must still reach the parent, whose
// input carries the notice anyway.
func (al *AgentLoop) saveIsolationNoticeLine(rec *session.LifecycleRecord, line string) {
	id := isolationNoticeID(rec.SessionID, rec.Generation)
	if err := al.saveHelperEvent(steerParentSessionID(rec), id, isolationNoticeEvent(rec, line)); err != nil {
		logger.WarnCF("agent", "isolated copy: the notice line for the person could not be saved", map[string]any{
			"helper_session_id": rec.SessionID, "notice_id": id, "error": err.Error(),
		})
	}
}

// isolationNoticeEvent is the person's helper line for the round's notice.
func isolationNoticeEvent(rec *session.LifecycleRecord, line string) generated.HelperEvent {
	return generated.HelperEvent{
		HelperSessionId: rec.SessionID, Kind: generated.HelperEventKindFinished, Text: line, CreatedAt: time.Now().UTC(),
	}
}

// isolationCopyRemovingTestHook is a test-only seam fired once the run end
// step has set the removal mark and found the generation unchanged, right
// before the copy is removed; no queue lock is held. Nil in production. It
// lets a test land a message or a revival in exactly the window the mark
// closes (#1979 FR-038).
var isolationCopyRemovingTestHook func(sessionID string)

// settledIsolationCopy is c with res recorded and its end mark settled. An
// unchecked end records no check result, never an earlier round's.
func settledIsolationCopy(c session.IsolationCopy, res isolationEndResult, helper string) *session.IsolationCopy {
	c.Changed = res.changed
	c.InUse = res.inUse
	c.Helper = ""
	if res.inUse {
		c.Helper = helper
	}
	c.EndNotice = ""
	c.BranchFetched = res.fetched
	c.FetchFailure = res.fetchFailure
	c.WorkOutsideBranch = res.outside
	c.WorkOutsideUnchecked = res.outsideUnchecked
	c.CheckFailure = res.checkFailure
	c.NotRemoved = res.notRemoved
	c.PartlyRemoved = res.partlyRemoved
	now := time.Now().UTC()
	mark := *c.EndMark
	mark.SettledAt = &now
	c.EndMark = &mark
	return &c
}

// deliverIsolationNotice tells rec's parent line as a non-final notice of
// the round, without waking it: the hand-back that follows wakes it.
func deliverIsolationNotice(ctx context.Context, deliverer steer.UpwardDeliverer, rec *session.LifecycleRecord, line string) error {
	if deliverer == nil {
		return errSteerUpwardDelivererNotWired
	}
	message, err := isolationNoticeMessage(rec, line)
	if err != nil {
		return err
	}
	if _, err := deliverer.Deliver(ctx, steer.UpwardEvent{
		ChildSessionID: rec.SessionID,
		Generation:     rec.Generation,
		Outcome:        steer.OutcomeLifecycleNotice,
		Message:        message,
		SuppressWake:   true,
	}); err != nil {
		return fmt.Errorf("steer: complete: deliver the isolated copy notice for %q: %w", rec.SessionID, err)
	}
	return nil
}

// isolationNoticeMessage is the round's isolation notice: a non-final
// notice with the round's fixed id.
func isolationNoticeMessage(rec *session.LifecycleRecord, line string) (generated.SessionMessage, error) {
	var message generated.SessionMessage
	if err := message.FromSessionMessageError(generated.SessionMessageError{
		MessageId:      isolationNoticeID(rec.SessionID, rec.Generation),
		SessionId:      rec.SessionID,
		CreatedAt:      time.Now().UTC(),
		Depth:          1,
		SenderIdentity: rec.AgentID,
		Direction:      generated.SessionMessageErrorDirectionChildToParent,
		Fatal:          false,
		Text:           line,
	}); err != nil {
		return message, fmt.Errorf("steer: complete: isolated copy notice for %q: %w", rec.SessionID, err)
	}
	return message, nil
}

// recoverIsolationEnd is the boot half (FR-036), for a final record of a
// round with an end mark. With its isolation update recorded, the notice
// that update names is sent again under the same id unless the parent's
// receipt shows it handled. With no update, the gateway stopped inside the
// run end step: the copy stays and the parent is told its folder and that
// no result was recorded, under the round's fixed id. No check, removal or
// hand-over runs at a restart, and no update is written.
func (r *SteerBootRecovery) recoverIsolationEnd(ctx context.Context, id string, notice func(string, string)) {
	rec, err := r.Lifecycle.Load(id)
	if err != nil || rec == nil || !rec.Terminal() || rec.SteeredBy == nil {
		return
	}
	var line string
	stays := true
	switch {
	case rec.Isolation.EndUnsettled():
		line = fmt.Sprintf("Its isolated copy stays at folder %s. No isolation result was recorded for this round.", rec.Isolation.Path)
	case rec.Isolation != nil && rec.Isolation.EndMark != nil && rec.Isolation.EndNotice != "":
		line = rec.Isolation.EndNotice
	case rec.Isolation == nil && rec.IsolationCopyRemoved != nil && rec.IsolationCopyRemoved.EndNotice != "":
		line, stays = rec.IsolationCopyRemoved.EndNotice, false
	default:
		return
	}
	message, err := isolationNoticeMessage(rec, line)
	if err != nil {
		notice("isolation-end:"+id, fmt.Sprintf("session %s: the isolated copy notice could not be built: %v", id, err))
		return
	}
	r.deliver(ctx, rec, steer.OutcomeLifecycleNotice, message, notice)
	if stays {
		// The person's line of a copy that stays, under the round's fixed
		// id: a line saved before the restart is kept as it is.
		event := isolationNoticeEvent(rec, line)
		parent := steerParentSessionID(rec)
		rowID := helperEventMessageID(parent, isolationNoticeID(id, rec.Generation), event.Kind)
		if _, err := appendHelperEventEntry(r.Sessions, parent, rowID, &event); err != nil {
			notice("isolation-line:"+id, fmt.Sprintf("session %s: the isolated copy notice line for the person could not be saved: %v", id, err))
		}
	}
}

// isolationCopyUsers names what still uses owner's copy (FR-025): its own
// running background commands, and every helper below it that works in the
// same copy (no copy of its own on the way down) and is still live, or has
// running background commands, stopped or not.
func (al *AgentLoop) isolationCopyUsers(owner *session.LifecycleRecord) ([]string, error) {
	sm := tools.GetSharedSessionManager()
	var users []string
	if n := sm.CountRunningBackgroundCommands(owner.SessionID); n > 0 {
		users = append(users, fmt.Sprintf("%d background command(s) of this helper", n))
	}
	lifecycle := al.GetSessionLifecycleStore()
	ids, err := CollectDescendantSessionIDs(lifecycle, owner.SessionID)
	if err != nil {
		return users, err
	}
	for _, id := range ids {
		near, found, nerr := al.nearestIsolationRecord(id)
		if nerr != nil {
			return users, nerr
		}
		if !found || near.SessionID != owner.SessionID {
			continue
		}
		d, lerr := lifecycle.Load(id)
		if lerr != nil {
			return users, fmt.Errorf("read helper %s: %w", id, lerr)
		}
		if !d.Terminal() && d.State != session.LifecycleStopped {
			users = append(users, fmt.Sprintf("helper %s is %s", id, d.State))
		}
		if n := sm.CountRunningBackgroundCommands(id); n > 0 {
			users = append(users, fmt.Sprintf("%d background command(s) of helper %s", n, id))
		}
	}
	return users, nil
}

// settleIsolationCopy runs the check and then the removal or the
// hand-over, once nothing uses the copy any more. wsDir is the workspace
// the project is named in: the project's git data must still lie inside it
// (#1979), checked before the check and again right before the hand-over.
func settleIsolationCopy(ctx context.Context, c session.IsolationCopy, wsDir string) isolationEndResult {
	return settleIsolationCopyGuarded(ctx, c, wsDir, nil)
}

// settleIsolationCopyGuarded is settleIsolationCopy whose removal asks
// mayRemove after the check and directly before the deletion (FR-038).
func settleIsolationCopyGuarded(ctx context.Context, c session.IsolationCopy, wsDir string, mayRemove func() bool) isolationEndResult {
	if err := projectGitDataWithin(c.SourceRepo, wsDir); err != nil {
		return isolationEndResult{checkFailure: isolationEndCheckReason(c, err)}
	}
	changed, err := gitevidence.CheckChildCopy(ctx, c.SourceRepo, c.Path, c.Branch, c.BaseCommit)
	if err != nil {
		return isolationEndResult{checkFailure: isolationEndCheckReason(c, err)}
	}
	if changed {
		return handOverIsolationCopy(ctx, c, wsDir)
	}
	return removeIsolationCopy(ctx, c, mayRemove)
}

// projectGitDataWithin is nil when the project at top is still a
// repository whose git folder and common folder lie inside wsDir.
func projectGitDataWithin(top, wsDir string) error {
	id, err := gitevidence.InspectRepository(top)
	if err != nil {
		return err
	}
	return id.GitDataWithin(wsDir)
}

// handOverIsolationCopy fetches the changed copy's branch into the project
// (the one hand-over, gitevidence.FetchChildCopy) and then asks whether
// work stayed outside that branch. When that cannot be decided, the third
// state "not checked" is recorded; "outside" is never guessed.
func handOverIsolationCopy(ctx context.Context, c session.IsolationCopy, wsDir string) isolationEndResult {
	yes := true
	res := isolationEndResult{changed: &yes}
	if err := projectGitDataWithin(c.SourceRepo, wsDir); err != nil {
		res.fetchFailure = isolationCheckReason(err)
		return res
	}
	if err := gitevidence.FetchChildCopy(ctx, c.SourceRepo, c.Path, c.Branch); err != nil {
		res.fetchFailure = isolationCheckReason(err)
		return res
	}
	res.fetched = true
	outside, err := gitevidence.WorkOutsideBranchSince(ctx, c.SourceRepo, c.Path, c.Branch, c.BaseCommit)
	if err != nil {
		res.outsideUnchecked = true
		return res
	}
	res.outside = outside
	return res
}

// removeIsolationCopy removes a clean copy. A removal that fails leaves the
// copy recorded as clean and kept, or, when the folder is no longer an
// intact copy, as a survivor naming what remains. Once the copy is gone, its
// own places in the data folder (installed programs, caches) go after it.
func removeIsolationCopy(ctx context.Context, c session.IsolationCopy, mayRemove func() bool) isolationEndResult {
	no := false
	// The key of the copy's own places is read from the folder, so it is
	// taken while the copy still exists.
	home := omnipusHome()
	placesKey, keyErr := environmentsetup.WorkdirKey(home, c.Path)
	removal, err := gitevidence.RemoveChildCopyGuarded(ctx, c.SourceRepo, c.Path, c.Branch, c.BaseCommit, mayRemove)
	if err == nil {
		removeIsolationCopyPlaces(c, home, placesKey, keyErr)
		return isolationEndResult{removed: true, changed: &no}
	}
	if errors.Is(err, gitevidence.ErrCopyRemovalWithheld) {
		return isolationEndResult{withheld: true}
	}
	return isolationEndResult{changed: &no, notRemoved: isolationCheckReason(err), partlyRemoved: removal.PartlyRemoved}
}

// isolationRemoveCopyPlaces removes the places kept for a work folder key;
// a test seam over environmentsetup.RemoveWorkdirPlaces.
var isolationRemoveCopyPlaces = environmentsetup.RemoveWorkdirPlaces

// removeIsolationCopyPlaces removes the removed copy's own places, after the
// copy and only when its folder is really gone. A failure (an installation
// still running included) is one log line: the hand-back stands, and the
// workspace's deletion removes what is left.
func removeIsolationCopyPlaces(c session.IsolationCopy, home, key string, keyErr error) {
	if _, err := os.Lstat(c.Path); !errors.Is(err, fs.ErrNotExist) {
		logger.WarnCF("agent", "isolated copy removed but its folder is still there; its installed programs and caches stay",
			map[string]any{"copy": c.Path, "error": fmt.Sprint(err)})
		return
	}
	if keyErr != nil {
		logger.WarnCF("agent", "isolated copy removed; its installed programs and caches stay: their folder could not be named",
			map[string]any{"copy": c.Path, "error": keyErr.Error()})
		return
	}
	if err := isolationRemoveCopyPlaces(home, key); err != nil {
		logger.WarnCF("agent", "isolated copy removed; its installed programs and caches stay",
			map[string]any{"copy": c.Path, "key": key, "error": err.Error()})
	}
}

// isolationEndCheckReason is the reason the end-of-copy check could not
// decide, as a person reads it. A copy problem keeps its own plain reason;
// anything else (a moved project, history the project no longer holds)
// means Omnipus could not read all of the copy's git data, and the system
// error goes to the log only.
func isolationEndCheckReason(c session.IsolationCopy, err error) string {
	var problem *gitevidence.CopyProblemError
	if errors.As(err, &problem) {
		return gitevidence.PlainCopyProblem(err)
	}
	logger.WarnCF("agent", "isolated copy check could not read the git data",
		map[string]any{"copy": c.Path, "project": c.SourceRepo, "error": err.Error()})
	return gitevidence.CopyUnreadablePlain
}

// isolationCheckReason is the plain reason a check or removal failed.
func isolationCheckReason(err error) string {
	var problem *gitevidence.CopyProblemError
	if errors.As(err, &problem) {
		return gitevidence.PlainCopyProblem(err)
	}
	return gitOutput(err)
}

// isolationEndLine is the notice sentence for one run end (spec "Hand-back
// and stop-notice texts"); c is the settled copy, so the all-work-on-branch
// sentence comes from the same function status uses.
func isolationEndLine(helper string, c session.IsolationCopy, res isolationEndResult) string {
	switch {
	case res.removed:
		return fmt.Sprintf("%s left %s unchanged, so its isolated copy was removed.", helper, c.Repo)
	case res.partlyRemoved:
		return tools.IsolationPartlyRemovedSentence(c.Path)
	case res.inUse:
		return tools.IsolationInUseSentence(helper, c.Repo, c.Path)
	case res.fetched:
		extra := ""
		if sentence := tools.IsolationWorkOnBranchSentence(&c); sentence != "" {
			extra = " " + sentence
		}
		return fmt.Sprintf("%s finished in its own copy of %s. Its changes are kept, not merged: folder %s, branch %s in %s, based on %s at commit %s. Your own uncommitted edits in %s were not part of the copy.%s Please merge the branch in the project; don't run git in the helper's folder.",
			helper, c.Repo, c.Path, c.Branch, c.Repo, c.Repo, c.BaseCommit, c.Repo, extra)
	case res.fetchFailure != "":
		return fmt.Sprintf("%s finished in its own copy of %s, but its branch could not be carried into %s (%q). The copy stays at folder %s. Nothing was merged.",
			helper, c.Repo, c.Repo, res.fetchFailure, c.Path)
	case res.checkFailure != "":
		return fmt.Sprintf("Its isolated copy was not removed (the end-of-copy check could not decide: %s). It stays at folder %s.", res.checkFailure, c.Path)
	default:
		return fmt.Sprintf("Its isolated copy was not removed (%s). It stays at folder %s.", res.notRemoved, c.Path)
	}
}
