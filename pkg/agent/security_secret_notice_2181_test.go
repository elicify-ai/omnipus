package agent

// FROZEN SECRET-NOTICE TESTS for #2181 fix rounds 5–6 (the test author's
// versions; the developer's zz_fix5/zz_fix6 files are uncommitted evidence
// only — qa-lead owns the frozen tests). Every expected value comes from the
// spec and the rulings, never from the implementation:
//
//   - founder B4 answer A (10 Dec 2026): a person who answers a run's ask is
//     never left with silence.
//   - CA #cross-team 1583273896889684023: a secret supplied into a run whose
//     task has finished (and, round 6, a run cancelled after the supply)
//     gets one plain line in that chat; the value appears nowhere.
//   - The coordinator's F5-1/F5-3/F5-4 and the exact agreed wording (lead
//     01:00Z/01:30Z/01:32Z); CHECK-fix6-sonnet.md F6-1 (the plan-root
//     variant) and F6-2 (dedup on the stopped path) are requirements too.
//   - CA 03:33Z (#cross-team 1583326133980758159; CA round-7 OK
//     1583326358875017267): the person sees the line in the chat where they
//     pressed Save — for a task run that is the Omnipus main (root) chat.
//   - CA ruling 05:58Z (#cross-team 1583356054027247641): in the ROOT chat
//     the line carries the prefix Task "<task title>" (<agent display
//     name>):; the run's own chat keeps the bare line.
//
// RED on ef5a3ec8f5 (round 5) where round 6 changed behaviour: the shorter
// wording and the cancelled-run line. GREEN on 0ebb6189b3. Case (8) (the
// Save-chat line) is RED on 4fe0aedb45 (round 7 writes the line to the root
// chat in the bare form; the ruling's prefixed form is round 8's) and goes
// green only when the developer's round 8 lands. Runs are proven
// -race -count=3, plain heavy, -tags goolm,stdjson.
//
// Seven tests: E1 the finished-run line (F5-4/F5-1); E2 the board-cancelled
// run (StopTask — the REST /tasks/{id}/stop route) gets the same line, once,
// repeats deduped; E3 the control — a stopped run of a live task keeps the
// retryable refusal and no line (also F5-1(3)'s still-running negative);
// E4 the same cancelled-run line under a finished plan root (F6-1); E5 the
// stopped-run branch itself (a session-level Stop of an idle finished run)
// with its own dedup (F6-2); E6 and E7 the Save-chat case (8): the card's
// chat is the root session and the ruled prefixed line must reach the root
// chat too (the run's own chat keeps the bare line) — after a finished run
// (E6) and on the stopped-run branch (E7).
//
// The task run in every case is a REAL run: a person-started task started
// with StartTaskNow (no initiator — spec row T2), dispatched as a MAIN-mode
// run (a real child of the person's main session), its first model call held
// by the fixture's gate while the secret card is raised mid-run, then either
// really ended (provider released, the executor finalizes the task) or
// really cancelled (RequestCancel — the canonical cancel entry point).

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// frozen2181SecretNotice is the exact agreed line (lead 01:00Z), not a
// reference to the implementation's constant.
const frozen2181SecretNotice = "Your secret is saved. This task has finished, so I can't ask you to approve " +
	"steps in it. To use the secret, start a new task."

// frozen2181FakeSecret is an obvious fake: never a real secret.
const frozen2181FakeSecret = "FAKE-2181-FROZEN-E-NOT-A-REAL-SECRET-0000"

// frozen2181SaveChatLine is the ROOT (Omnipus main) chat's form of the line —
// CA ruling 05:58Z (#cross-team 1583356054027247641): in the chat the person
// saved in, the line carries the prefix Task "<task title>" (<agent display
// name>):. The title and the display name are this fixture's own input data
// (newFrozenSecretRun's task title; the fixture config's Name for agent id
// "omnipus"), never values read off the product. The run's own chat keeps the
// bare line (frozen2181SecretNotice), exactly once.
const frozen2181SaveChatLine = "Task \"Frozen 2181 secret main run\" (Omnipus): " + frozen2181SecretNotice

// frozenSecretRun is one real MAIN-mode run of a person-started task, held
// open at its first model call, with a pending secret card raised mid-run.
type frozenSecretRun struct {
	f    *secretWakeAcceptanceFixture
	tk   *task.Task
	sid  string
	card secretrequest.Record
}

// newFrozenSecretRun starts the real run and waits until its turn is live
// (the fixture gate holds the model call). The card is raised separately by
// raiseCard, at the ordering each test's scenario needs.
func newFrozenSecretRun(t *testing.T) *frozenSecretRun {
	t.Helper()
	f := newSecretWakeAcceptanceFixture(t, true /* blockFirst */, false)
	// Wire the executor's main resolver to the fixture's real main session —
	// the same wiring production does in the gateway, so StartTaskNow takes
	// the real MAIN-mode path (the run becomes a real child of the person's
	// main, which is also what lets the run raise a secret card).
	f.al.taskExecutor.SetMainSessionResolver(&u6FakeMainResolver{elig: map[[2]string]string{
		{testHarnessWorkspaceMembershipID, "omnipus"}: f.root,
	}})
	store := GetTaskStore(f.al)
	require.NotNil(t, store)
	oneAttempt := 1
	tk := &task.Task{
		Title: "Frozen 2181 secret main run", Prompt: "Set up the key.", AgentID: "omnipus",
		Action: task.ActionLLM, Priority: 3, WorkspaceID: testHarnessWorkspaceMembershipID,
		Status: task.StatusInProgress, MaxAttempts: &oneAttempt,
	}
	require.NoError(t, store.Create(tk))
	sid, err := f.al.taskExecutor.StartTaskNow(context.Background(), tk.ID)
	require.NoError(t, err, "the person's real run must start (main-mode, spec row T2)")
	require.NotEmpty(t, sid)
	select {
	case <-f.provider.entered:
	case <-time.After(20 * time.Second):
		t.Fatal("the run's first model call was not observed; the turn is not live")
	}
	return &frozenSecretRun{f: f, tk: tk, sid: sid}
}

// raiseCard raises the secret card on the run's session. Create needs the
// chain root (the person's main) and no pending card in the session; it does
// not need the run to be live, so a test whose scenario has the card arrive
// around the run's end may call it after the real end (disclosed per test).
func (r *frozenSecretRun) raiseCard(t *testing.T) {
	t.Helper()
	card, err := r.f.al.SecretRequests().Create(context.Background(), r.sid, "omnipus", "frozen2181-chat", "",
		secretrequest.Input{Purpose: "OpenAI setup key", Endpoint: "https://api.openai.com/v1"})
	require.NoError(t, err, "the run's chain roots in the person's main, so it can raise a card")
	require.Equal(t, "pending", card.Card.State)
	r.card = card
}

// raiseCardInRootChat raises the same card with its CHAT set to the root
// session — case (8)'s real shape: for a task run the secret card is shown
// in the Omnipus main (root) chat, so Save is pressed there (CA 03:33Z).
// The card's session stays the run's own session; only the chat differs.
func (r *frozenSecretRun) raiseCardInRootChat(t *testing.T) {
	t.Helper()
	card, err := r.f.al.SecretRequests().Create(context.Background(), r.sid, "omnipus", r.f.root, "",
		secretrequest.Input{Purpose: "OpenAI setup key", Endpoint: "https://api.openai.com/v1"})
	require.NoError(t, err, "the run's chain roots in the person's main, so it can raise a card")
	require.Equal(t, "pending", card.Card.State)
	r.card = card
}

// endRunForReal releases the model gate and waits for the executor to
// finalize the task — the run ends by really running, never by a store edit.
// With the scripted provider the turn ends without a completion claim, so the
// goal loop's own brake fails the task ("no met verdict within 20 tries") in
// seconds; a PENDING card would park the run instead (a parked run has no fast
// natural end — diag receipt out-2181-frozen-e-diag1), which is why tests that
// hold a pending card across the end do not call this.
func (r *frozenSecretRun) endRunForReal(t *testing.T) {
	t.Helper()
	r.f.provider.open()
	require.Eventually(t, func() bool {
		got, err := GetTaskStore(r.f.al).Get(r.tk.ID)
		return err == nil && got != nil && task.IsTerminal(got.Status)
	}, 20*time.Second, 20*time.Millisecond, "the real run must end with the task terminal")
	att := r.f.al.classifySessionChain(r.sid, "")
	require.False(t, att.Unattended, "instrument: a person-started run is attended (T2)")
	require.Equal(t, r.sid, att.ApprovalSessionID, "instrument: the run's own chat is the approval chat")
	require.True(t, att.RootFinished, "instrument: the root's task has ended")
	rec, err := r.f.al.GetSessionLifecycleStore().Load(r.sid)
	require.NoError(t, err)
	require.False(t, rec.Stopped(), "instrument: the run ended naturally, it was not stopped")
}

// submit submits the fake secret and returns the published continuation wake.
// The value itself never enters the message. Submit refuses into a STOPPED
// session, so tests that land a Stop call this before their stop step.
func (r *frozenSecretRun) submit(t *testing.T) bus.InboundMessage {
	t.Helper()
	values := map[string]string{"api_key": frozen2181FakeSecret}
	submitted, err := r.f.al.SecretRequests().Submit(r.card.Card.RequestId, r.card.Owner,
		gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err)
	require.Equal(t, "submitted", submitted.Card.State)
	wake := r.f.takeWake(t, r.card.Card.RequestId)
	require.Equal(t, "system", wake.Channel, "instrument: a steered system wake (the run is live/steered)")
	require.NotContains(t, wake.Content, frozen2181FakeSecret)
	return wake
}

// stopRunLandsStopped lands ONLY the run record Stopped while the task is
// still live — the control state "a stopped run of an unfinished task". It is
// the minimal fixture for that state: the executor's own lifecycle transition
// on the run record, with the task untouched.
func (r *frozenSecretRun) stopRunLandsStopped(t *testing.T) {
	t.Helper()
	r.f.al.taskExecutor.transitionTaskLifecycle(r.sid, session.LifecycleStopped, "",
		&session.StopNote{At: time.Now().UTC(), By: "frozen2181-person", Cause: session.StopCauseStop})
	rec, err := r.f.al.GetSessionLifecycleStore().Load(r.sid)
	require.NoError(t, err)
	require.True(t, rec.Stopped(), "instrument: the run record is Stopped")
}

// noticeLines counts the finished-task notice lines in the run's chat: exact
// matches of the agreed line, and entries with the notice's entry-id prefix.
func (r *frozenSecretRun) noticeLines(t *testing.T) (exact, prefixed int, raw string) {
	t.Helper()
	return r.noticeLinesIn(t, r.sid)
}

// noticeLinesIn is noticeLines for an arbitrary session's transcript — used
// for the run's own chat and, in case (8), for the root chat the person
// saved in.
func (r *frozenSecretRun) noticeLinesIn(t *testing.T, sid string) (exact, prefixed int, raw string) {
	t.Helper()
	return r.noticeLinesInExact(t, sid, frozen2181SecretNotice)
}

// noticeLinesInExact is noticeLinesIn for a specific wanted line text — the
// CA 05:58Z ruling gives the root chat a prefixed form of the line while the
// run's own chat keeps the bare one.
func (r *frozenSecretRun) noticeLinesInExact(t *testing.T, sid, want string) (exact, prefixed int, raw string) {
	t.Helper()
	entries, err := r.f.al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	for _, e := range entries {
		if e.Role == "system" && e.Content == want {
			exact++
		}
		if strings.HasPrefix(e.ID, "secret-finished-task-") {
			prefixed++
		}
	}
	blob, err := json.Marshal(entries)
	require.NoError(t, err)
	return exact, prefixed, string(blob)
}

// requireNoNoticeLine asserts the chat carries no finished-task line at all.
func (r *frozenSecretRun) requireNoNoticeLine(t *testing.T) {
	t.Helper()
	exact, prefixed, raw := r.noticeLines(t)
	require.Zero(t, exact, "no finished-task notice may exist in this chat")
	require.Zero(t, prefixed, "no finished-task notice entry may exist in this chat")
	require.NotContains(t, raw, frozen2181SecretNotice)
}

// requireNoSecretValue sweeps the surfaces a person and an operator see for
// the fake value: every transcript line, the responses and error texts, the
// slog stream, the package logger file, the model's inputs, and every readable
// file under the home directory.
func (r *frozenSecretRun) requireNoSecretValue(t *testing.T, resp, resp2 string, runErr, runErr2 error, slogs *capturedLogs, zlogs func() string) {
	t.Helper()
	require.NotContains(t, resp, frozen2181FakeSecret, "no response text carries the value")
	require.NotContains(t, resp2, frozen2181FakeSecret, "no repeat-response text carries the value")
	if runErr != nil {
		require.NotContains(t, runErr.Error(), frozen2181FakeSecret, "no error text carries the value")
	}
	if runErr2 != nil {
		require.NotContains(t, runErr2.Error(), frozen2181FakeSecret, "no repeat-error text carries the value")
	}
	_, _, raw := r.noticeLines(t)
	require.NotContains(t, raw, frozen2181FakeSecret, "no transcript line carries the value")
	require.Empty(t, slogs.matching(frozen2181FakeSecret), "no slog line carries the value")
	require.NotContains(t, zlogs(), frozen2181FakeSecret, "no logger line carries the value")
	for _, calls := range r.f.provider.calls(r.sid) {
		blob, err := json.Marshal(calls)
		require.NoError(t, err)
		require.NotContains(t, string(blob), frozen2181FakeSecret, "the model never sees the value")
	}
	r.sweepHomeForSecret(t)
}

// sweepHomeForSecret reads every readable file under the fixture home and
// asserts the fake value is in none of them (the last leg of
// requireNoSecretValue, its only file-walking leg — one helper covers all six
// callers).
//
// Why the walk repeats: while a run settles, the chat-history store renames
// its .chat-history/.tmp-… files into their final names, so one whole walk
// can pass a temp path between the directory read and the open and meet
// "no such file or directory" — a read race of the store, not a leak. CA
// shape (#cross-team 02:53Z): repeat the WHOLE walk until one complete pass
// meets no such error, bounded at 5 passes; if all 5 meet one, the test
// FAILS (red) — never a silent pass. Nothing is skipped: a renamed temp file
// is read under its final name on a later pass, so the "in no file"
// assertion holds on that clean pass over the whole tree. No timer wait, and
// no blind skip of missing files: only fs.ErrNotExist repeats; any other
// error fails the test at once with the real fault.
func (r *frozenSecretRun) sweepHomeForSecret(t *testing.T) {
	t.Helper()
	const maxPasses = 5
	var lastErr error
	for pass := 1; pass <= maxPasses; pass++ {
		passErr := filepath.WalkDir(r.f.home, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			require.NotContains(t, string(data), frozen2181FakeSecret, "no readable file holds the value: %s", path)
			return nil
		})
		if passErr == nil {
			return // one complete pass met no rename race: the assertion holds
		}
		if !errors.Is(passErr, fs.ErrNotExist) {
			// A fault a re-pass cannot cure: fail now with the real error.
			require.NoError(t, passErr, "the home sweep failed on a fault no re-pass can cure (pass %d)", pass)
		}
		lastErr = passErr
	}
	require.NoError(t, lastErr,
		"all %d home-sweep passes met a vanished file — the store kept renaming mid-walk, never a clean pass", maxPasses)
}

// (F5-4 + F5-1 1/2/4) A secret supplied into a real run whose task has
// finished gets the exact agreed line in that run's chat, exactly once — a
// repeated delivery of the same request adds no second line — and the value
// appears nowhere. RED on ef5a3ec8f5: the round-5 wording differs.
//
// Fixture disclosure: the run ends FIRST (the goal loop's own brake fails it
// in seconds), and the card is raised on the finished session — a PENDING
// card would park the run, and a parked run has no fast natural end (diag
// out-2181-frozen-e-diag1). The scenario state (a card on a finished task's
// session; the person then submits) and every product step after it —
// Create, Submit, the wake, the refusal, the notice — are the real paths.
func Test2181Frozen_SecretIntoFinishedRun_NoticeOnce_NoValueLeak(t *testing.T) {
	slogs := captureSlogWarnings(t)
	zlogs := captureLogFile(t, logger.DEBUG)
	r := newFrozenSecretRun(t)
	r.endRunForReal(t)
	r.raiseCard(t)

	wake := r.submit(t)
	resp, _, runErr := r.f.al.processSecretResume(context.Background(), wake)
	require.Eventually(t, func() bool { return r.f.al.getActiveTurnState(r.sid) == nil },
		15*time.Second, 20*time.Millisecond)

	exact, prefixed, _ := r.noticeLines(t)
	require.Equal(t, 1, exact,
		"F5-4/F5-1(1): the person sees the exact agreed line, once, in the finished run's chat — never silence")
	require.Equal(t, 1, prefixed, "F5-1(1): exactly one finished-task notice entry per request")

	// F5-1(2): a repeated delivery of the same request (a boot retry) adds no
	// second line — whatever the repeat does upstream (already-consumed no-op
	// or another refusal), the chat must keep exactly one line.
	resp2, _, runErr2 := r.f.al.processSecretResume(context.Background(), wake)
	exact2, prefixed2, _ := r.noticeLines(t)
	require.Equal(t, 1, exact2, "F5-1(2): a repeated delivery adds no second line")
	require.Equal(t, 1, prefixed2, "F5-1(2): still exactly one notice entry")
	_ = resp2
	_ = runErr2

	// The superseded round-5 wording and the retry line are gone from the chat.
	_, _, raw := r.noticeLines(t)
	require.NotContains(t, raw, "already finished", "the superseded round-5 wording must not appear")
	require.NotContains(t, raw, "reopen this chat to retry", "a finished run gets the plain line, not a retry line")

	r.requireNoSecretValue(t, resp, resp2, runErr, runErr2, slogs, zlogs)
}

// banned2181NoticeWording is the founder 21 Dec 16:16Z wording list (the same
// literals the stop-cancel status rows sweep) for the F3 re-aims below.
var banned2181NoticeWording = []string{"password", "secret", "key", "the value you entered"}

// requireNoBannedNoticeWording2181 sweeps the F3 surfaces — the finished-task
// notice entries in the run's and the root's chat, and the task's status text
// (what header, board and pop-up read) — for the banned wording (CA 21 Dec
// 17:01Z re-aim; founder 21 Dec 16:16Z).
func (r *frozenSecretRun) requireNoBannedNoticeWording2181(t *testing.T) {
	t.Helper()
	for _, sid := range []string{r.sid, r.f.root} {
		entries, err := r.f.al.GetSessionStore().ReadTranscript(sid)
		require.NoError(t, err)
		for _, e := range entries {
			if !strings.HasPrefix(e.ID, "secret-finished-task-") {
				continue
			}
			lower := strings.ToLower(e.Content)
			for _, word := range banned2181NoticeWording {
				require.NotContains(t, lower, word,
					"F3 (CA 21 Dec 17:01Z, founder 21 Dec 16:16Z): no finished-task wording may carry %q (session %s, entry %s: %q)", word, sid, e.ID, e.Content)
			}
		}
	}
	got, err := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, err)
	lower := strings.ToLower(got.Result)
	for _, word := range banned2181NoticeWording {
		require.NotContains(t, lower, word,
			"F3 (CA 21 Dec 17:01Z, founder 21 Dec 16:16Z): the task's status text must not carry %q (result %q)", word, got.Result)
	}
}

// (Lead 5 + F5-3 + F6-2) The person submits the secret while the run is live;
// before the continuation runs, the task is cancelled (the canonical
// RequestCancel entry). RE-AIMED (CA #cross-team 21 Dec 17:01Z; founder 21
// Dec 16:16Z: "the user must not be informed about the passwort in that
// case"; CA ruling F3: the finished-task line is NOT sent when the task ended
// by a person Stop — cancel reason stopped_by_user): the line appears ZERO
// times and no banned wording (password, secret, key, "the value you
// entered") appears in the finished-task surfaces, the task's status text
// included; the stored-value and cancel-reason asserts are unchanged.
// History: this test originally pinned the line ONCE (RED on ef5a3ec8f5);
// the F3 ruling supersedes that shape for person endings. The name keeps its
// history.
func Test2181Frozen_SecretSubmittedLiveThenTaskCancelled_SameNoticeOnce(t *testing.T) {
	slogs := captureSlogWarnings(t)
	zlogs := captureLogFile(t, logger.DEBUG)
	r := newFrozenSecretRun(t)
	r.raiseCard(t)

	wake := r.submit(t)

	// Between submit and resume: the person cancels the task through the
	// board's own route (REST /tasks/{id}/stop -> PlanEngine.StopTask): the
	// run's session is cancelled via RequestCancelForSession and the task is
	// marked failed with CancelReason stopped_by_user. The record may land
	// Stopped or a terminal state (the executor's completion races the stop
	// write); the requirement is the line the person sees, not which notice
	// site serves it.
	planDir := t.TempDir()
	pe := NewPlanEngine(r.f.al, plan.New(filepath.Join(planDir, "plans")), GetTaskStore(r.f.al), nil)
	_, cancelErr := pe.StopTask(context.Background(), r.tk.ID, "frozen2181-person", "web")
	require.NoError(t, cancelErr)
	got, err := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, got.Status, "instrument: the cancelled task is failed")
	require.NotEmpty(t, got.CancelReason, "instrument: the cancel reason is recorded")
	require.Equal(t, task.CancelReasonStoppedByUser, got.CancelReason,
		"instrument: the CA's stopped_by_user cancel reason")
	rec, err := r.f.al.GetSessionLifecycleStore().Load(r.sid)
	require.NoError(t, err)
	require.True(t, rec.Stopped() || rec.Terminal(),
		"instrument: the run is no longer live (state=%s)", rec.State)
	require.True(t, r.f.al.classifySessionChain(r.sid, "").RootFinished,
		"instrument: the root's task has ended")

	resp, _, runErr := r.f.al.processSecretResume(context.Background(), wake)
	require.NoError(t, runErr,
		"F5-3: a cancelled task run is served the plain line, not a retryable refusal")
	exact, prefixed, _ := r.noticeLines(t)
	require.Zero(t, exact, "F3 (CA 21 Dec 17:01Z, founder 21 Dec 16:16Z): a person-cancelled task shows NO finished-task line")
	require.Zero(t, prefixed, "F3: no finished-task notice entry after a person-cancelled ending")
	r.requireNoBannedNoticeWording2181(t)

	// F6-2: a repeated delivery adds no second line, whatever the repeat's
	// own outcome is upstream (the branch again, or an already-consumed
	// no-op after the first turn claimed the continuation).
	resp2, _, runErr2 := r.f.al.processSecretResume(context.Background(), wake)
	exact2, prefixed2, _ := r.noticeLines(t)
	require.Zero(t, exact2, "F6-2: still no finished-task line on the repeat")
	require.Zero(t, prefixed2, "F6-2: still no finished-task notice entry on the repeat")
	_ = resp2
	_ = runErr2

	_, _, raw := r.noticeLines(t)
	require.NotContains(t, raw, "reopen this chat to retry",
		"the retry line would mislead: retrying a cancelled run never works")

	r.requireNoSecretValue(t, resp, resp2, runErr, runErr2, slogs, zlogs)
}

// Control (lead 5 + F5-1(3)): a stopped run whose TASK is still live keeps
// the retryable refusal — the continuation is refused with an error and NO
// finished-task line exists, because the task has not finished.
func Test2181Frozen_Control_StoppedRunLiveTask_KeepsRefusal_NoNotice(t *testing.T) {
	slogs := captureSlogWarnings(t)
	zlogs := captureLogFile(t, logger.DEBUG)
	r := newFrozenSecretRun(t)
	r.raiseCard(t)
	wake := r.submit(t)
	r.stopRunLandsStopped(t)
	require.False(t, r.f.al.classifySessionChain(r.sid, "").RootFinished,
		"instrument: the task has not ended")

	_, _, runErr := r.f.al.processSecretResume(context.Background(), wake)
	require.Error(t, runErr,
		"control: a stopped run of a live task keeps the retryable refusal")
	r.requireNoNoticeLine(t)
	r.requireNoSecretValue(t, "", "", runErr, nil, slogs, zlogs)
}

// (F5-3 stopped-run branch + F6-2's dedup ON that branch) The state a
// session-level Stop leaves on a run whose task has finished: the task
// record is failed and the executor's own lifecycle transition — the write
// a Stop performs on a session with no live turn — lands the record Stopped
// while the task stays finished (the run's turn stays parked at the blocked
// provider gate, so the executor's close-out cannot overwrite the stop).
// The person submitted while the run was live; the continuation now reaches
// the stopped-run branch: the same line, once, and a repeated delivery of
// the same request on THIS branch adds no second line.
// RED on ef5a3ec8f5: no stopped-run branch exists there.
func Test2181Frozen_SecretIntoStoppedFinishedRun_StoppedBranchLineOnce(t *testing.T) {
	slogs := captureSlogWarnings(t)
	zlogs := captureLogFile(t, logger.DEBUG)
	r := newFrozenSecretRun(t)
	r.raiseCard(t)
	wake := r.submit(t)
	// The task record is marked failed with a store update — the marker the
	// root-finished classifier reads. A REAL end cannot serve this state:
	// ending the run lets the executor's close-out (finalizeTaskLifecycle)
	// land Failed on the record, deterministically overwriting any Stopped
	// landing (receipts out-2181-frozen-r6-all1 and -e-red6: the wake then
	// saw a Terminal record — first in dispatch admission, then at this very
	// instrument). The run's own loop never finishes here: its turn stays
	// parked at the blocked provider gate (the control test proves a parked
	// turn + landed stop is stable), so no close-out write races the stop.
	failed := task.StatusFailed
	_, err := GetTaskStore(r.f.al).Update(r.tk.ID, task.Patch{Status: &failed})
	require.NoError(t, err, "fixture: the task record is marked failed")
	r.stopRunLandsStopped(t)
	rec, err := r.f.al.GetSessionLifecycleStore().Load(r.sid)
	require.NoError(t, err)
	require.True(t, rec.Stopped(), "instrument: the record is Stopped (a session-level Stop of the idle session)")
	require.True(t, r.f.al.classifySessionChain(r.sid, "").RootFinished,
		"instrument: the root's task has ended")

	resp, _, runErr := r.f.al.processSecretResume(context.Background(), wake)
	require.NoError(t, runErr,
		"F5-3: the stopped-run branch serves the plain line, not the retryable refusal")
	exact, prefixed, _ := r.noticeLines(t)
	require.Equal(t, 1, exact, "F5-3: the person sees the finished-task line")
	require.Equal(t, 1, prefixed)

	// F6-2: a second delivery of the same request on this branch adds no
	// second line (the notice save dedups by request id).
	resp2, _, runErr2 := r.f.al.processSecretResume(context.Background(), wake)
	require.NoError(t, runErr2, "F6-2: the stopped-run branch handles the repeat too")
	exact2, prefixed2, _ := r.noticeLines(t)
	require.Equal(t, 1, exact2, "F6-2: still exactly one line")
	require.Equal(t, 1, prefixed2, "F6-2: still exactly one notice entry")
	_ = resp2

	_, _, raw := r.noticeLines(t)
	require.NotContains(t, raw, "reopen this chat to retry",
		"the retry line would mislead here too")

	r.requireNoSecretValue(t, resp, resp2, runErr, runErr2, slogs, zlogs)
}

// (Lead 6 + F6-1) The same cancelled-run case under a finished PLAN root: a
// person-started plan (no InitiatedBy) with a running member task; the person
// cancels the member run and the plan is stopped. RE-AIMED (CA #cross-team
// 21 Dec 17:01Z; founder 21 Dec 16:16Z: "the user must not be informed about
// the passwort in that case"; CA ruling F3: no finished-task line when the
// task ended by a person Stop — the member's cancel reason is
// stopped_by_user): the line appears ZERO times and no banned wording
// (password, secret, key, "the value you entered") appears in the
// finished-task surfaces or the member task's status text; the stored-value
// and cancel-reason asserts are unchanged. History: RED on ef5a3ec8f5 when
// this pinned the line once. The name keeps its history.
func Test2181Frozen_SecretCancelledUnderFinishedPlanRoot_SameNoticeOnce(t *testing.T) {
	slogs := captureSlogWarnings(t)
	zlogs := captureLogFile(t, logger.DEBUG)
	f := newSecretWakeAcceptanceFixture(t, true /* blockFirst */, false)

	// A person-started plan in the running state, in its own real store.
	planDir := t.TempDir()
	planStore := plan.New(filepath.Join(planDir, "plans"))
	require.NoError(t, planStore.Create(&plan.Plan{
		ID: "plan-frozen2181", Title: "Frozen 2181 plan", WorkspaceID: testHarnessWorkspaceMembershipID,
		OwnerAgentID: "omnipus", State: plan.StateRunning,
	}))
	taskStore := GetTaskStore(f.al)
	al := f.al
	al.taskExecutor.SetMainSessionResolver(&u6FakeMainResolver{elig: map[[2]string]string{
		{testHarnessWorkspaceMembershipID, "omnipus"}: f.root,
	}})
	al.SetPlanStore(planStore)
	al.taskExecutor.SetPlanStore(planStore)
	pe := NewPlanEngine(al, planStore, taskStore, nil)

	// A member task of that plan, started for real (the plan is running, so
	// the plan-state gate permits the member's dispatch).
	oneAttempt := 1
	tk := &task.Task{
		Title: "Frozen 2181 plan member", Prompt: "Set up the key.", AgentID: "omnipus",
		Action: task.ActionLLM, Priority: 3, WorkspaceID: testHarnessWorkspaceMembershipID,
		Status: task.StatusInProgress, PlanID: "plan-frozen2181", MaxAttempts: &oneAttempt,
	}
	require.NoError(t, taskStore.Create(tk))
	sid, err := al.taskExecutor.StartTaskNow(context.Background(), tk.ID)
	require.NoError(t, err, "the running plan permits the member's real dispatch")
	select {
	case <-f.provider.entered:
	case <-time.After(20 * time.Second):
		t.Fatal("the member run's first model call was not observed")
	}
	card, err := al.SecretRequests().Create(context.Background(), sid, "omnipus", "frozen2181-plan-chat", "",
		secretrequest.Input{Purpose: "OpenAI setup key", Endpoint: "https://api.openai.com/v1"})
	require.NoError(t, err, "the member run's chain roots in the person's main too")
	require.Equal(t, "pending", card.Card.State)

	// Instrument: the plan-member run classifies as attended with its own
	// chat (P2/P3: the plan was started by a person, InitiatedBy nil).
	att := al.classifySessionChain(sid, "")
	require.False(t, att.Unattended, "instrument: a person-started plan's member is attended")
	require.Equal(t, sid, att.ApprovalSessionID, "instrument: the member run's own chat asks")

	values := map[string]string{"api_key": frozen2181FakeSecret}
	submitted, err := al.SecretRequests().Submit(card.Card.RequestId, card.Owner,
		gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err)
	require.Equal(t, "submitted", submitted.Card.State)
	wake := f.takeWake(t, card.Card.RequestId)
	require.Equal(t, "system", wake.Channel)
	require.NotContains(t, wake.Content, frozen2181FakeSecret)

	// Between submit and resume: the person cancels the member run through
	// the same board route (StopTask — the member-Stop path), then the plan
	// root is stopped (finished). The member task ends failed(stopped_by_user);
	// its record lands Stopped or a terminal state.
	_, cancelErr := pe.StopTask(context.Background(), tk.ID, "frozen2181-person", "web")
	require.NoError(t, cancelErr)
	got, err := taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, got.Status, "instrument: the cancelled member is failed")
	require.NotEmpty(t, got.CancelReason, "instrument: the cancel reason is recorded")
	require.Equal(t, task.CancelReasonStoppedByUser, got.CancelReason,
		"instrument: the CA's stopped_by_user cancel reason")
	rec, err := al.GetSessionLifecycleStore().Load(sid)
	require.NoError(t, err)
	require.True(t, rec.Stopped() || rec.Terminal(),
		"instrument: the member run is no longer live (state=%s)", rec.State)
	require.True(t, al.classifySessionChain(sid, "").RootFinished,
		"instrument: the member's task has ended (the finished plan root's member)")
	stopped, err := pe.StopPlan(context.Background(), "plan-frozen2181", "frozen2181-person", "web")
	require.NoError(t, err)
	require.NotEqual(t, plan.StateRunning, stopped.State, "instrument: the plan root is finished")
	pe.wakeWG.Wait() // drain the plan engine's own wake work before reading the chat

	resp, _, runErr := al.processSecretResume(context.Background(), wake)
	require.NoError(t, runErr, "F6-1: the finished plan root's cancelled member gets the plain line")
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	exact := 0
	prefixed := 0
	for _, e := range entries {
		if e.Role == "system" && e.Content == frozen2181SecretNotice {
			exact++
		}
		if strings.HasPrefix(e.ID, "secret-finished-task-") {
			prefixed++
		}
	}
	require.Zero(t, exact, "F3 (CA 21 Dec 17:01Z, founder 21 Dec 16:16Z): a person-cancelled member shows NO finished-task line")
	require.Zero(t, prefixed, "F3: no finished-task notice entry after the person-cancelled ending")
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "secret-finished-task-") {
			continue
		}
		lower := strings.ToLower(e.Content)
		for _, word := range banned2181NoticeWording {
			require.NotContains(t, lower, word,
				"F3 (CA 21 Dec 17:01Z, founder 21 Dec 16:16Z): no finished-task wording may carry %q (entry %s: %q)", word, e.ID, e.Content)
		}
	}
	memberGot, err := taskStore.Get(tk.ID)
	require.NoError(t, err)
	lower := strings.ToLower(memberGot.Result)
	for _, word := range banned2181NoticeWording {
		require.NotContains(t, lower, word,
			"F3 (CA 21 Dec 17:01Z, founder 21 Dec 16:16Z): the member task's status text must not carry %q (result %q)", word, memberGot.Result)
	}
	blob, err := json.Marshal(entries)
	require.NoError(t, err)
	require.NotContains(t, string(blob), frozen2181FakeSecret)
	require.NotContains(t, resp, frozen2181FakeSecret)
	if runErr != nil {
		require.NotContains(t, runErr.Error(), frozen2181FakeSecret)
	}
	require.Empty(t, slogs.matching(frozen2181FakeSecret), "no slog line carries the value")
	require.NotContains(t, zlogs(), frozen2181FakeSecret, "no logger line carries the value")
}

// (8) CA 03:33Z (#cross-team 1583326133980758159; CA round-7 OK
// 1583326358875017267) as amended by CA 05:58Z (#cross-team
// 1583356054027247641): the person must see the line in the chat where they
// pressed Save — for a task run that is the Omnipus main (root) chat. A
// secret submitted AFTER the task run finished, the card's chat the root
// session: the RULED PREFIXED line appears exactly once in the ROOT
// session's transcript, a notice event addressed to the root session carries
// it, and the bare line still appears once in the run's own session; a
// repeat delivery adds nothing in either; the value appears in neither.
// Expected values from the CA criterion and ruling, never from the product
// code.
// RED on 4fe0aedb45: round 7 writes the line to the root chat in the BARE
// form — the ruled prefix is missing. Green only when the developer's
// round 8 lands.
func Test2181Frozen_SecretAfterFinish_CardInRootChat_LineInSaveChat(t *testing.T) {
	slogs := captureSlogWarnings(t)
	zlogs := captureLogFile(t, logger.DEBUG)
	r := newFrozenSecretRun(t)
	r.endRunForReal(t)
	r.raiseCardInRootChat(t)

	wake := r.submit(t)
	sub := r.f.al.SubscribeEvents(64)
	defer r.f.al.UnsubscribeEvents(sub.ID)
	resp, _, runErr := r.f.al.processSecretResume(context.Background(), wake)
	require.Eventually(t, func() bool { return r.f.al.getActiveTurnState(r.sid) == nil },
		15*time.Second, 20*time.Millisecond)

	// The Save chat: the root session's transcript carries the ruled prefixed
	// line exactly once (CA 05:58Z); the run's own chat keeps the bare one.
	rootExact, rootPrefixed, rootRaw := r.noticeLinesInExact(t, r.f.root, frozen2181SaveChatLine)
	require.Equal(t, 1, rootExact,
		"CA 05:58Z: the prefixed line appears once in the chat the person saved in (the root chat)")
	require.Equal(t, 1, rootPrefixed,
		"CA 03:33Z: exactly one finished-task notice entry in the root chat")
	// The run's own session keeps its line (unchanged expectation).
	exact, prefixed, _ := r.noticeLines(t)
	require.Equal(t, 1, exact, "the run's own session still shows the line once")
	require.Equal(t, 1, prefixed)

	// A notice event is addressed to the root session — the delivery the
	// person watching the root chat receives.
	seen := false
	require.Eventually(t, func() bool {
		for {
			select {
			case ev, ok := <-sub.C:
				if !ok {
					return false
				}
				if p, isErr := ev.Payload.(ErrorPayload); isErr && p.ChatNotice != nil &&
					p.ChatNotice.SessionId == r.f.root && p.ChatNotice.Content == frozen2181SaveChatLine {
					seen = true
				}
			default:
				return seen
			}
		}
	}, 10*time.Second, 50*time.Millisecond,
		"CA 03:33Z: a notice event carries the line to the root chat the person saved in")

	// A repeat delivery adds nothing in either chat.
	resp2, _, runErr2 := r.f.al.processSecretResume(context.Background(), wake)
	rootExact2, _, rootRaw2 := r.noticeLinesInExact(t, r.f.root, frozen2181SaveChatLine)
	require.Equal(t, 1, rootExact2, "CA 05:58Z: the repeat adds no second prefixed line in the root chat")
	exact2, _, _ := r.noticeLines(t)
	require.Equal(t, 1, exact2, "the repeat adds no second line in the run's own session")

	// The value appears in neither chat (and nowhere else).
	require.NotContains(t, rootRaw, frozen2181FakeSecret, "no root-chat transcript line carries the value")
	require.NotContains(t, rootRaw2, frozen2181FakeSecret, "no root-chat transcript line carries the value (repeat)")
	r.requireNoSecretValue(t, resp, resp2, runErr, runErr2, slogs, zlogs)
}

// (8) on the stopped-run branch (F5-3's branch), the same CA 03:33Z
// expectations: the card's chat is the root session; the person submits
// while the run is live; the task is then marked failed and the run record
// lands Stopped while the run's turn stays parked at the blocked provider
// gate (the executor's close-out cannot overwrite the stop — see E5's
// receipts out-2181-frozen-r6-all1 and -e-red6). The line appears exactly
// once in the ROOT session's transcript (the ruled prefixed form), a notice
// event is addressed to the root session, it still appears once in the run's
// own session, a repeat delivery adds nothing in either, and the value
// appears in neither. Expected values from the CA ruling, never from the
// product code.
// RED on 4fe0aedb45 (round 7 writes the bare form to the root chat; the
// prefix is missing); green only when the developer's round 8 lands.
func Test2181Frozen_SecretStoppedRun_CardInRootChat_LineInSaveChat(t *testing.T) {
	slogs := captureSlogWarnings(t)
	zlogs := captureLogFile(t, logger.DEBUG)
	r := newFrozenSecretRun(t)
	r.raiseCardInRootChat(t)
	wake := r.submit(t)
	// The same deterministic stopped+finished shape as E5: the task record is
	// marked failed with a store update while the run's own loop never
	// finishes, so no close-out write races the Stopped landing.
	failed := task.StatusFailed
	_, err := GetTaskStore(r.f.al).Update(r.tk.ID, task.Patch{Status: &failed})
	require.NoError(t, err, "fixture: the task record is marked failed")
	r.stopRunLandsStopped(t)

	sub := r.f.al.SubscribeEvents(64)
	defer r.f.al.UnsubscribeEvents(sub.ID)
	resp, _, runErr := r.f.al.processSecretResume(context.Background(), wake)
	require.NoError(t, runErr,
		"F5-3: the stopped-run branch serves the plain line, not the retryable refusal")

	// The Save chat first: the root session's transcript carries the ruled
	// prefixed line exactly once (CA 05:58Z).
	rootExact, rootPrefixed, rootRaw := r.noticeLinesInExact(t, r.f.root, frozen2181SaveChatLine)
	require.Equal(t, 1, rootExact,
		"CA 05:58Z: the prefixed line appears once in the chat the person saved in (the root chat)")
	require.Equal(t, 1, rootPrefixed,
		"CA 03:33Z: exactly one finished-task notice entry in the root chat")
	exact, prefixed, _ := r.noticeLines(t)
	require.Equal(t, 1, exact, "the run's own session still shows the line once")
	require.Equal(t, 1, prefixed)

	// A notice event is addressed to the root session.
	seen := false
	require.Eventually(t, func() bool {
		for {
			select {
			case ev, ok := <-sub.C:
				if !ok {
					return false
				}
				if p, isErr := ev.Payload.(ErrorPayload); isErr && p.ChatNotice != nil &&
					p.ChatNotice.SessionId == r.f.root && p.ChatNotice.Content == frozen2181SaveChatLine {
					seen = true
				}
			default:
				return seen
			}
		}
	}, 10*time.Second, 50*time.Millisecond,
		"CA 03:33Z: a notice event carries the line to the root chat the person saved in")

	// F6-2 on this branch: a repeat adds nothing in either chat.
	resp2, _, runErr2 := r.f.al.processSecretResume(context.Background(), wake)
	require.NoError(t, runErr2, "F6-2: the stopped-run branch handles the repeat too")
	rootExact2, _, rootRaw2 := r.noticeLinesInExact(t, r.f.root, frozen2181SaveChatLine)
	require.Equal(t, 1, rootExact2, "CA 05:58Z: the repeat adds no second prefixed line in the root chat")
	exact2, prefixed2, _ := r.noticeLines(t)
	require.Equal(t, 1, exact2, "F6-2: still exactly one line in the run's own session")
	require.Equal(t, 1, prefixed2)

	// The value appears in neither chat (and nowhere else).
	require.NotContains(t, rootRaw, frozen2181FakeSecret, "no root-chat transcript line carries the value")
	require.NotContains(t, rootRaw2, frozen2181FakeSecret, "no root-chat transcript line carries the value (repeat)")
	r.requireNoSecretValue(t, resp, resp2, runErr, runErr2, slogs, zlogs)
}
