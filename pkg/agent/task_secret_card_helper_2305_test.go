// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// Order-legacy-25 items 1, 3 and 4 (secret card of a helper inside a task's
// run; two tasks in one main chat; restart recovery). Expected values come
// from docs/security.md, paragraph "The first Stop in a chat leaves the task's
// card alone":
//
//   - a helper inside a task's run with an open secret card standing in the
//     main chat keeps it on the first Stop there, the answer is accepted and
//     the helper goes on;
//   - Stop on the task closes the helper's card (state "stopped") and refuses
//     an answer; Stop all in the main chat does the same;
//   - Stop on task 1 in a chat with two tasks closes only task 1's cards and
//     its helpers', leaving task 2's card and its helper's card pending and
//     answerable;
//   - after the first Stop in the main chat the task run's card is answered,
//     the gateway stops before the run goes on, and the new start (boot
//     recovery and a new registry on the same data folder) lets the run go on
//     through the real ClaimResume path; when the run was stopped before the
//     restart, it does not go on.
//
// Items 2 (a helper's sign-in card) and 5 (a helper's card in a chat without a
// task) are already shown by the order-24 rows named in report-legacy-25.md;
// no duplicate row is written here.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

func helperSecretScript2305() []providers.LLMResponse {
	return []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{{
			ID: "helper-secret-ask-2305", Type: "function", Name: "request_secret",
			Arguments: map[string]any{"purpose": "OpenAI setup key", "endpoint": "https://api.openai.com/v1"},
		}}},
		{Content: "helper secret continuation finished", FinishReason: "stop"},
	}
}

// awaitPendingCardForSession polls the real registry snapshot for the pending
// card owned by sid and returns the full record. The helper's card stands in
// the main chat, so its root must be the main session.
func (w *taskCard2305World) awaitPendingCardForSession(t *testing.T, sid string) secretrequest.Record {
	t.Helper()
	var cardID string
	require.Eventually(t, func() bool {
		for _, card := range w.al.SecretRequests().Snapshot(w.owner, w.root) {
			if card.SessionId == sid && card.State == "pending" {
				require.NotNil(t, card.RootSessionId, "the helper's pending card must name its root chat")
				require.Equal(t, w.root, *card.RootSessionId, "the helper's card must stand in the main chat")
				cardID = card.RequestId
				return true
			}
		}
		return false
	}, 10*time.Second, 10*time.Millisecond, "helper %s did not raise its pending secret card", sid)
	rec, err := w.al.SecretRequests().Get(cardID, w.owner)
	require.NoError(t, err)
	require.Equal(t, sid, rec.Card.SessionId)
	return rec
}

// startHelperSecret2305 launches a real steered helper under parentID, lets it
// raise its real secret card through request_secret and park, and returns the
// pending card standing in the main chat.
func (w *taskCard2305World) startHelperSecret2305(t *testing.T, parentID, label string) (steer.LaunchResult, secretrequest.Record) {
	t.Helper()
	child := w.launchHelper(t, parentID, label)
	w.provider.setScript(child.SessionID, helperSecretScript2305())
	w.dispatchHelper(t, child)
	rec := w.awaitPendingCardForSession(t, child.SessionID)
	require.NotNil(t, rec.Card.RootSessionId, "the helper's card must name the main chat as its root")
	require.Equal(t, w.root, *rec.Card.RootSessionId, "the helper's card must stand in the main chat")
	require.Equal(t, 1, w.provider.callCount(child.SessionID), "fixture: the helper parks after its request_secret call")
	require.Eventually(t, func() bool { return w.turnStateFor(child.SessionID) == nil },
		10*time.Second, 10*time.Millisecond, "fixture: the helper's turn parks after request_secret")
	return child, rec
}

// restartLoopSameHome2305 builds a second real AgentLoop on the same data
// folder without closing the old one: the old loop's held model call stands
// for the stopped gateway, while the new loop loads every durable record from
// disk (boot recovery + a fresh registry). Config.Clone keeps the loaded agent
// roster, which is not stored in config.json, without sharing it with the old loop.
func (w *taskCard2305World) restartLoopSameHome2305(t *testing.T) *taskCard2305World {
	t.Helper()
	cfg, err := w.al.GetConfig().Clone()
	require.NoError(t, err, "fixture: clone the config and loaded agents for the new start")
	home := os.Getenv("OMNIPUS_HOME")
	require.NotEmpty(t, home, "the restart keeps the same data folder")
	workspaceDir := cfg.Agents.Defaults.Home
	require.NotEmpty(t, workspaceDir)
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))

	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	provider := newParityFireScripted()
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(func() { al.Close() })
	beforeIDs, afterIDs := w.al.GetRegistry().ListAgentIDs(), al.GetRegistry().ListAgentIDs()
	slices.Sort(beforeIDs)
	slices.Sort(afterIDs)
	require.Equal(t, beforeIDs, afterIDs, "fixture: the new loop registers the same agents as the old one")
	installTestSessionLauncher(t, al)
	al.SetSteerSessionLauncher(NewSteerLauncher(al))
	wireSteerCompletionDeps(t, al)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: w.store})

	wB := &taskCard2305World{
		al: al, bus: msgBus, store: w.store, provider: provider, root: w.root, owner: w.owner,
		turnKeys: make(map[string]string),
	}
	wB.trackSession(w.root)
	t.Cleanup(wB.endRowWork)
	return wB
}

// bootRecovery2305 runs the real persisted boot epoch and SteerBootRecovery.Run
// on this loop's stores, as a new gateway start does.
func (w *taskCard2305World) bootRecovery2305(t *testing.T) {
	t.Helper()
	before := w.al.bootEpochFor()
	boot := session.NewBootEpochStore(filepath.Join(w.al.GetConfig().Agents.Defaults.Home, "boot_epoch"))
	epoch, err := boot.Mint()
	require.NoError(t, err)
	require.Greater(t, epoch, before, "a real persisted boot epoch, not a fabricated restart flag")
	w.al.SetBootEpochStore(boot)
	recovery := &SteerBootRecovery{
		Lifecycle:  w.al.GetSessionLifecycleStore(),
		Sessions:   w.al.GetSessionStore(),
		Inbox:      w.al.GetMessageInboxStore(),
		Classifier: NewSteerRecordClassifier(w.al.GetSessionLifecycleStore(), w.al.GetSessionStore()),
		BootEpoch:  boot,
	}
	require.NoError(t, recovery.Run(context.Background()))
}

// recoverNewRegistry2305 asks the fresh loop's own new Registry on the same
// data folder to read the saved pending and submitted records.
func (w *taskCard2305World) recoverNewRegistry2305(t *testing.T) *secretrequest.Registry {
	t.Helper()
	reg := w.al.SecretRequests()
	require.NoError(t, reg.Recover(), "the new start reads the saved cards")
	return reg
}

func (w *taskCard2305World) requireNoWakeFor(t *testing.T, cardID string) {
	t.Helper()
	for {
		select {
		case msg := <-w.bus.InboundChan():
			require.NotEqual(t, cardID, msg.Metadata[secretResumeMetadataKey],
				"no continuation may be dispatched for a stopped run")
		default:
			return
		}
	}
}

func providerPromptsFor2305(p *parityFireScripted, sid string) [][]providers.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([][]providers.Message, len(p.prompts[sid]))
	for i, msgs := range p.prompts[sid] {
		out[i] = append([]providers.Message(nil), msgs...)
	}
	return out
}

func requireCardRootsInMain2305(t *testing.T, root string, cards ...secretrequest.Record) {
	t.Helper()
	for _, rec := range cards {
		require.NotNil(t, rec.Card.RootSessionId, "the card of %s must name its root chat", rec.Card.SessionId)
		require.Equal(t, root, *rec.Card.RootSessionId, "the card of %s must stand in the main chat", rec.Card.SessionId)
	}
}

// Item 1, first Stop in the main chat: a helper inside a task's run has an open
// secret card standing in the main chat. The card stays pending, its answer is
// accepted, and the helper goes on.
//
// Oracle: docs/security.md, "The first Stop in a chat leaves the task's card
// alone": the first Stop stops the chat turn, the task and its helper keep
// waiting, and the answered card lets the task go on.
//
// Fault that must turn it red: dropping the leave list of a first Stop (for
// example stopSecretCards calling StopLeaving(sessionID, nil)) ends the
// helper's card as "stopped" on the first Stop; the pending-card assertion
// fails first.
func TestTaskSecretCard2305_FirstStopInMainKeepsHelperCardAndHelperGoesOn(t *testing.T) {
	w := newTaskCard2305World(t)
	taskSid := w.startTask(t)
	child, rec := w.startHelperSecret2305(t, taskSid, "task-run-secret-helper")
	require.Equal(t, 1, w.provider.callCount(taskSid), "fixture: the task run holds its own model call")

	res := w.stopMain(t, false)
	require.NotContains(t, res.Report.Reached, taskSid, "a first Stop in the main chat must not reach the task's run")
	require.NotContains(t, res.Report.Reached, child.SessionID, "a first Stop in the main chat must not reach the task's helper")
	got, err := w.al.SecretRequests().Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "pending", got.Card.State, "the first Stop in the main chat keeps the helper's secret card pending")
	require.False(t, got.ResumeStopped, "the first Stop must not veto the helper's card")
	require.False(t, w.stopped(t, taskSid), "the task's run is not stopped by a first Stop in the main chat")
	require.False(t, w.stopped(t, child.SessionID), "the helper inside the task's run is not stopped by a first Stop in the main chat")

	w.submitSecret(t, rec.Card.RequestId)
	submitted, err := w.al.SecretRequests().Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "submitted", submitted.Card.State, "the kept helper card must accept the answer")
	require.False(t, submitted.ResumeStopped, "the accepted answer must not be vetoed")

	wake := w.takeWake(t, rec.Card.RequestId)
	require.Equal(t, "system", wake.Channel, "the helper's continuation must be a steered system wake")
	require.Equal(t, child.SessionID, wake.AsyncTranscriptSessionID, "the continuation must be dispatched to the helper")
	require.Equal(t, rec.Card.RequestId, wake.Metadata[secretResumeMetadataKey])
	require.Equal(t, secretrequest.ResumeEntryID(rec.Card.RequestId), wake.Metadata["steer_message_id"])
	require.Equal(t, secretrequest.ResumeMessage(submitted), wake.Content)

	_, _, err = w.al.processMessage(context.Background(), wake)
	require.NoError(t, err, "the answered helper card's continuation must be admitted")
	require.Eventually(t, func() bool { return w.provider.callCount(child.SessionID) >= 2 },
		10*time.Second, 20*time.Millisecond, "the helper inside the task's run must go on after the answer")
	require.Equal(t, 1, secretWakeClaimCount(t, w.al, submitted), "ClaimResume must claim the continuation once")
}

// Item 1, Stop on the task: the helper's open secret card closes with state
// "stopped", an answer is refused, and the helper is not asked again.
//
// Oracle: docs/security.md, "when the run has been stopped, the card closes;
// it never stays open and refuses".
//
// Fault that must turn it red: helpersOfRun returning no helper (or a Stop on
// the task that does not reach the helper's card) leaves the card pending; the
// "stopped" assertion fails first.
func TestTaskSecretCard2305_StopOnTaskEndsHelperCard(t *testing.T) {
	w := newTaskCard2305World(t)
	taskSid := w.startTask(t)
	child, rec := w.startHelperSecret2305(t, taskSid, "task-run-secret-helper")

	w.stopTask(t, taskSid)
	require.True(t, w.stopped(t, taskSid), "Stop on the task must stop the task's run")
	require.Equal(t, "stopped", w.cardState(t, rec.Card.RequestId),
		"Stop on the task must close the secret card of a helper inside its run")
	w.requireClosedCardRefusesAnswer(t, rec.Card.RequestId)
	require.Equal(t, 1, w.provider.callCount(child.SessionID),
		"the helper is not asked again after Stop on the task")
}

// Item 1, Stop all in the main chat: the helper's open secret card closes with
// state "stopped" and an answer is refused.
//
// Oracle: docs/security.md, "Stop all ... stops the task and withdraws the
// card"; the same rule ends the helper's card.
//
// Fault that must turn it red: stopSecretCards passing over StopLeaving (for
// example leaving the helper's card standing in the main chat untouched on Stop
// all) leaves the card pending; the "stopped" assertion fails first.
func TestTaskSecretCard2305_StopAllInMainEndsHelperCard(t *testing.T) {
	w := newTaskCard2305World(t)
	taskSid := w.startTask(t)
	child, rec := w.startHelperSecret2305(t, taskSid, "task-run-secret-helper")

	w.stopMain(t, true)
	require.True(t, w.stopped(t, taskSid), "Stop all in the main chat must stop the task's run")
	require.Equal(t, "stopped", w.cardState(t, rec.Card.RequestId),
		"Stop all in the main chat must close the helper's secret card")
	w.requireClosedCardRefusesAnswer(t, rec.Card.RequestId)
	require.Equal(t, 1, w.provider.callCount(child.SessionID),
		"the helper is not asked again after Stop all in the main chat")
}

// Item 3 (negative row): two tasks in the same main chat, each with an open
// card (its own and its helper's). Stop on task 1 closes only task 1's cards
// and its helper's; task 2's card and its helper's stay pending and answerable.
//
// Oracle: docs/security.md, "Stop on the task withdraws its card" — a Stop on
// one run does not touch another task's card in the same chat.
//
// Fault that must turn it red: helpersOfRun matching every task's helper
// instead of only helpers whose run chat equals the stopped run closes task 2's
// helper card; its pending/answerable assertions fail first.
func TestTaskSecretCard2305_StopOnTaskOneKeepsOtherTaskAndHelperCardsAnswerable(t *testing.T) {
	w := newTaskCard2305World(t)
	task1 := w.startTask(t)
	task2 := w.startTask(t)
	helper1 := w.launchHelper(t, task1, "task1-secret-helper")
	helper2 := w.launchHelper(t, task2, "task2-secret-helper")
	task1Card := w.raiseRootSecretCard(t, task1)
	helper1Card := w.raiseRootSecretCard(t, helper1.SessionID)
	task2Card := w.raiseRootSecretCard(t, task2)
	helper2Card := w.raiseRootSecretCard(t, helper2.SessionID)
	requireCardRootsInMain2305(t, w.root, task1Card, helper1Card, task2Card, helper2Card)

	w.stopTask(t, task1)
	require.Equal(t, "stopped", w.cardState(t, task1Card.Card.RequestId),
		"Stop on task 1 must close task 1's own secret card")
	require.Equal(t, "stopped", w.cardState(t, helper1Card.Card.RequestId),
		"Stop on task 1 must close the secret card of task 1's helper")
	w.requireClosedCardRefusesAnswer(t, task1Card.Card.RequestId)
	w.requireClosedCardRefusesAnswer(t, helper1Card.Card.RequestId)

	require.Equal(t, "pending", w.cardState(t, task2Card.Card.RequestId),
		"Stop on task 1 must leave task 2's secret card pending in the same main chat")
	require.Equal(t, "pending", w.cardState(t, helper2Card.Card.RequestId),
		"Stop on task 1 must leave the secret card of task 2's helper pending")
	require.False(t, w.stopped(t, task2), "Stop on task 1 must not stop task 2's run")
	require.False(t, w.stopped(t, helper2.SessionID), "Stop on task 1 must not stop task 2's helper")

	w.submitSecret(t, task2Card.Card.RequestId)
	answeredTask2, err := w.al.SecretRequests().Get(task2Card.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "submitted", answeredTask2.Card.State, "task 2's kept card must accept its answer")
	require.False(t, answeredTask2.ResumeStopped, "task 2's accepted answer must not be vetoed")
	wakeTask2 := w.takeWake(t, task2Card.Card.RequestId)
	require.Equal(t, task2, wakeTask2.AsyncTranscriptSessionID, "task 2's continuation must go to task 2's run")

	w.submitSecret(t, helper2Card.Card.RequestId)
	answeredHelper2, err := w.al.SecretRequests().Get(helper2Card.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "submitted", answeredHelper2.Card.State, "task 2 helper's kept card must accept its answer")
	require.False(t, answeredHelper2.ResumeStopped, "task 2 helper's accepted answer must not be vetoed")
	wakeHelper2 := w.takeWake(t, helper2Card.Card.RequestId)
	require.Equal(t, helper2.SessionID, wakeHelper2.AsyncTranscriptSessionID,
		"task 2 helper's continuation must go to task 2's helper")
}

// Item 4 (positive): after the first Stop in the main chat the task run's card
// is answered, the gateway stops before the run goes on, and the new start
// (boot recovery + a new registry on the same data folder) lets the run go on
// through the real ClaimResume caller.
//
// Oracle: docs/security.md, "you can still answer the task's card after the
// first Stop and the task goes on"; the main chat's stop mark persists across
// a restart, which must not veto a continuation of the task's run.
//
// Fault that must turn it red: ClaimResume asking the raw root session's stop
// mark instead of stopChat(rec) (the task run's own chat) returns "secret
// continuation root session is stopped or unavailable" after the restart; the
// continuation call and ClaimResume count stay zero, so the red is at the
// rejected processMessage.
func TestTaskSecretCard2305_RestartAfterFirstStopContinuesRun(t *testing.T) {
	w := newTaskCard2305World(t)
	sid := w.startTask(t)
	rec := w.raiseRootSecretCard(t, sid)
	requireCardRootsInMain2305(t, w.root, rec)

	w.stopMain(t, false)
	kept, err := w.al.SecretRequests().Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "pending", kept.Card.State, "the first Stop in the main chat keeps the run's secret card pending")
	require.False(t, w.stopped(t, sid), "the first Stop in the main chat does not stop the run")

	w.submitSecret(t, rec.Card.RequestId)
	submitted, err := w.al.SecretRequests().Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "submitted", submitted.Card.State, "the run's kept card must accept the answer")
	require.False(t, submitted.ResumeStopped, "the first Stop must not veto the answered card's continuation")
	wake := w.takeWake(t, rec.Card.RequestId)
	require.Equal(t, "system", wake.Channel, "the task run's continuation must be a steered system wake")
	require.Equal(t, sid, wake.AsyncTranscriptSessionID, "the continuation must be dispatched to the run")
	require.Equal(t, rec.Card.RequestId, wake.Metadata[secretResumeMetadataKey])

	// The gateway stops before the wake was processed: the new start loads the
	// durable records from the same data folder, runs real boot recovery and a
	// new Registry, and retries delivery.
	wB := w.restartLoopSameHome2305(t)
	wB.bootRecovery2305(t)
	_, agentKnown := wB.al.GetRegistry().GetAgent(rec.Card.ActingAgentId)
	require.True(t, agentKnown, "fixture: the new loop knows the saved card's agent %q", rec.Card.ActingAgentId)
	regB := wB.recoverNewRegistry2305(t)
	require.NoError(t, regB.RetryResumes(), "the new start must retry the saved continuation")
	require.True(t, wB.stopped(t, wB.root), "the main chat's first Stop mark persists across the restart")
	recoveredWake := wB.takeWake(t, rec.Card.RequestId)
	require.Equal(t, "system", recoveredWake.Channel, "the recovered wake must be a steered system wake")
	require.Equal(t, sid, recoveredWake.AsyncTranscriptSessionID, "the recovered wake must go to the run")

	wB.provider.setScript(sid, []providers.LLMResponse{{Content: "secret continuation finished", FinishReason: "stop"}})
	_, _, err = wB.al.processMessage(context.Background(), recoveredWake)
	require.NoError(t, err, "the recovered continuation must be admitted and claim the saved card")
	require.Eventually(t, func() bool { return wB.provider.callCount(sid) >= 1 },
		10*time.Second, 20*time.Millisecond, "the run must go on after the restart")
	require.Equal(t, 1, secretWakeClaimCount(t, wB.al, submitted), "ClaimResume must claim the continuation once after the restart")
	prompts := providerPromptsFor2305(wB.provider, sid)
	require.NotEmpty(t, prompts, "the continued run must call the model")
	requireSecretWakePrompt(t, prompts[0], submitted)
	resumed, err := wB.al.GetSessionLifecycleStore().Load(sid)
	require.NoError(t, err)
	require.False(t, resumed.Stopped(), "the restart revival must clear only the restart interruption on the run")
}

// Item 4 (negative): the run was stopped before the restart. Its answered
// card's continuation is vetoed, RetryResumes dispatches nothing, the real
// ClaimResume refuses, and a stale wake processed by the new caller must not
// start the run.
//
// Oracle: docs/security.md, "when the run has been stopped, the card closes;
// it never stays open and refuses".
//
// Fault that must turn it red: StopLeaving no longer setting ResumeStopped for
// a submitted card on a Stop of its run leaves the answered card's
// continuation unvetoed; the "Stop on the task vetoes the continuation"
// assertion fails first.
func TestTaskSecretCard2305_RestartAfterRunStopDoesNotContinue(t *testing.T) {
	w := newTaskCard2305World(t)
	sid := w.startTask(t)
	rec := w.raiseRootSecretCard(t, sid)
	requireCardRootsInMain2305(t, w.root, rec)

	w.stopMain(t, false)
	kept, err := w.al.SecretRequests().Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "pending", kept.Card.State)
	w.submitSecret(t, rec.Card.RequestId)
	submitted, err := w.al.SecretRequests().Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "submitted", submitted.Card.State)
	staleWake := w.takeWake(t, rec.Card.RequestId) // the answer happened before the run was stopped

	w.stopTask(t, sid)
	require.True(t, w.stopped(t, sid), "Stop on the task must stop the run before the restart")
	stopped, err := w.al.SecretRequests().Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.Equal(t, "submitted", stopped.Card.State, "a submitted card keeps its saved state")
	require.True(t, stopped.ResumeStopped, "Stop on the task must veto the answered card's continuation")

	wB := w.restartLoopSameHome2305(t)
	wB.bootRecovery2305(t)
	_, agentKnown := wB.al.GetRegistry().GetAgent(rec.Card.ActingAgentId)
	require.True(t, agentKnown, "fixture: the new loop knows the saved card's agent %q", rec.Card.ActingAgentId)
	regB := wB.recoverNewRegistry2305(t)
	require.NoError(t, regB.RetryResumes(), "the new start must not fail while skipping the stopped run")
	wB.requireNoWakeFor(t, rec.Card.RequestId)

	_, claimed, claimErr := regB.ClaimResume(rec.Card.RequestId, sid)
	require.EqualError(t, claimErr, "secret continuation was explicitly stopped; saved references are unchanged",
		"ClaimResume must refuse because of the persisted Stop, not missing fixture state")
	require.False(t, claimed)

	_, _, _ = wB.al.processMessage(context.Background(), staleWake)
	require.Equal(t, 0, wB.provider.callCount(sid), "a stopped run must not go on after the restart")
	require.Equal(t, 0, secretWakeClaimCount(t, wB.al, stopped), "a stopped run's continuation must not be claimed after the restart")
	still, err := regB.Get(rec.Card.RequestId, w.owner)
	require.NoError(t, err)
	require.True(t, still.ResumeStopped, "the veto must survive the restart")
}
