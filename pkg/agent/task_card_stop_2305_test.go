// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// Order-legacy-23 items 5 and 9 (sign-in card): the sign-in card of a task's
// run follows one rule (join-all order-3-after-2306.md; report-4.md, step 4
// "Rows"):
//
//   - first Stop in the main chat leaves the card and the task's turn alone,
//     and signing in still works; the same for a helper of the task's run;
//   - Stop all in the main chat ends both card and turn;
//   - Stop on the task ends both card and turn;
//   - a helper of the chat itself (no task) ends as before;
//   - a continued Stop (req.Continue) is not a first Stop: the card ends.
//
// Expected RED on 825045b508ca: the first Stop stamps the main chat's
// lifecycle record stopped, so Registry.Submit refuses the kept card with
// "root session is stopped or unavailable" (submitSignInCode names the
// finding; the row is not adapted). The rest of the rows are expected green.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	taskCard2305Owner = "qa-task-card-2305-owner"
	taskCard2305Code  = "481516"
)

// taskCard2305World is one real agent loop (scripted model recorded per
// transcript session), a real main session, and real task dispatch: the
// model's script is installed after the run's first call starts, so every
// session's first model edge is held until its script is set.
type taskCard2305World struct {
	al       *AgentLoop
	bus      *bus.MessageBus
	store    *credentials.Store
	provider *parityFireScripted
	root     string
	owner    string
	signIn   *taskCardSignInTool

	turnMu   sync.Mutex
	turnKeys map[string]string
	tracked  []string
}

func newTaskCard2305World(t *testing.T) *taskCard2305World {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OMNIPUS_HOME", home)
	workspaceDir := filepath.Join(home, "workspace")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x39}, 32)))
	t.Cleanup(store.Close)
	provider := newParityFireScripted()
	cfg := &config.Config{Agents: config.AgentsConfig{
		Defaults: config.AgentDefaults{
			Home:              workspaceDir,
			DefaultModel:      config.DefaultModel{Model: "scripted-model"},
			MaxTokens:         4096,
			MaxToolIterations: 8,
		},
		List: []config.AgentConfig{{ID: "omnipus", Name: "Omnipus", Type: config.AgentTypeCore}},
	}}
	cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
	cfg.Sandbox.ToolPolicies["request_secret"] = "allow"
	cfg.Sandbox.ToolPolicies["message_parent"] = "allow"
	cfg.Sandbox.ToolPolicies["AskUserQuestion"] = "allow"
	cfg.Sandbox.ToolVisibility = freshInstallLevels(map[string]string{
		"request_secret":  config.VisibilityFull,
		"AskUserQuestion": config.VisibilityFull,
	})
	cfg.Performance.MaxParallelAgents = 2
	cfg.Gateway.ToolApprovalTimeout = 90
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(al.Close)
	installTestSessionLauncher(t, al)
	al.SetSteerSessionLauncher(NewSteerLauncher(al))
	wireSteerCompletionDeps(t, al)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: store})
	main, err := al.GetSessionStore().GetOrCreateMainSession(testHarnessWorkspaceMembershipID, "omnipus")
	require.NoError(t, err)
	owner := taskCard2305Owner
	require.NoError(t, al.GetSessionStore().SetMeta(main.ID, session.MetaPatch{Owner: &owner}))
	w := &taskCard2305World{
		al: al, bus: msgBus, store: store, provider: provider, root: main.ID, owner: owner,
		turnKeys: make(map[string]string),
	}
	w.trackSession(main.ID)
	t.Cleanup(w.endRowWork)
	return w
}

func (w *taskCard2305World) trackSession(sid string) {
	if sid == "" {
		return
	}
	w.turnMu.Lock()
	defer w.turnMu.Unlock()
	for _, have := range w.tracked {
		if have == sid {
			return
		}
	}
	w.tracked = append(w.tracked, sid)
}

func (w *taskCard2305World) trackedSessionIDs() []string {
	w.turnMu.Lock()
	defer w.turnMu.Unlock()
	return append([]string(nil), w.tracked...)
}

// rememberTaskTurn records the active-turn key a task's MAIN-mode run uses:
// taskTurnSessionKey(agentID, taskID), not the transcript session id.
func (w *taskCard2305World) rememberTaskTurn(sid, taskID string) {
	key := taskTurnSessionKey("omnipus", taskID)
	w.turnMu.Lock()
	w.turnKeys[sid] = key
	w.turnMu.Unlock()
}

// turnStateFor looks a session's live turn up by the key it is registered
// under: the task-run key for a task's sid, the session id otherwise.
func (w *taskCard2305World) turnStateFor(sid string) *turnState {
	w.turnMu.Lock()
	key := w.turnKeys[sid]
	w.turnMu.Unlock()
	if key != "" {
		return w.al.getActiveTurnState(key)
	}
	return w.al.getActiveTurnState(sid)
}

// endRowWork ends any cards and turns a row left open, so a failed row does
// not make al.Close wait out its drain budgets or disturb the next row. It
// never fails the test.
func (w *taskCard2305World) endRowWork() {
	if sr := w.al.SecretRequests(); sr != nil {
		sr.InterruptSignIns()
		for _, sid := range w.trackedSessionIDs() {
			_ = sr.Stop(sid)
		}
		_ = sr.Stop(w.root)
	}
	for _, sid := range w.trackedSessionIDs() {
		if ts := w.turnStateFor(sid); ts != nil {
			ts.requestHardAbort()
		}
		_, _, _ = w.al.RequestCancelForSession(context.Background(), sid, w.owner, "web")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		live := false
		for _, sid := range w.trackedSessionIDs() {
			if ts := w.turnStateFor(sid); ts != nil && ts.IsAlive() {
				live = true
				break
			}
		}
		if !live {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// taskCardSignInCall is one running sign-in tool call, as the tool sees it.
type taskCardSignInCall struct {
	turn    *turnState
	openErr error
	answer  tools.SignInAnswer
	closed  tools.SignInEnd
	ended   chan tools.SignInEnd
}

// taskCardSignInTool stands in for the browser tool that opens a sign-in card
// (request_secret / sign_in_step): it opens the real card and waits for the
// person's answer, as the real tool does.
type taskCardSignInTool struct {
	interruptibleTool
	cards tools.SignInCards
	mu    sync.Mutex
	calls map[string]*taskCardSignInCall
}

func (t *taskCardSignInTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "additionalProperties": true}
}

func (t *taskCardSignInTool) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	call := &taskCardSignInCall{turn: turnStateFromContext(ctx), ended: make(chan tools.SignInEnd, 1)}
	card, err := t.cards.OpenSignInCard(ctx, tools.SignInAsk{
		Site: "https://shop.example", Words: "The website sent a code.", Field: true,
	})
	call.openErr = err
	sid := tools.ToolTranscriptSessionID(ctx)
	t.mu.Lock()
	t.calls[sid] = call
	t.mu.Unlock()
	if err != nil {
		call.ended <- tools.SignInStopped
		return tools.ErrorResult(err.Error())
	}
	answer := <-card.Answer()
	call.answer = answer
	closed := card.Close(tools.SignInAnswered)
	call.closed = closed
	call.ended <- closed
	if closed != tools.SignInAnswered {
		return tools.ErrorResult("sign-in card ended: " + string(closed))
	}
	return tools.NewToolResult("signed in")
}

func (t *taskCardSignInTool) callFor(sessionID string) *taskCardSignInCall {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.calls[sessionID]
}

func taskCardSignInScript() []providers.LLMResponse {
	return []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("task-card-signin", "request_secret", `{}`)}},
		{Content: "Signed in and finished.", FinishReason: "stop"},
	}
}

func (w *taskCard2305World) useSignInTool(t *testing.T) {
	t.Helper()
	cards, ok := w.al.browserResolver().(tools.SignInCards)
	require.True(t, ok, "fixture: the loop's browser resolver carries the sign-in card surface")
	w.signIn = &taskCardSignInTool{cards: cards, calls: make(map[string]*taskCardSignInCall)}
	w.signIn.name = "request_secret"
	w.al.RegisterTool(w.signIn)
}

func awaitSignInCard2305(t *testing.T, tool *taskCardSignInTool, sid string) *taskCardSignInCall {
	t.Helper()
	var call *taskCardSignInCall
	require.Eventually(t, func() bool {
		call = tool.callFor(sid)
		return call != nil
	}, 15*time.Second, 10*time.Millisecond, "the sign-in tool never opened its card for session %s", sid)
	require.NoError(t, call.openErr, "opening the sign-in card failed")
	return call
}

// startTask starts a real MAIN-mode run of a person-started task under the
// world's main session and waits until its first model call is in flight.
func (w *taskCard2305World) startTask(t *testing.T) string {
	t.Helper()
	w.al.taskExecutor.SetMainSessionResolver(&u6FakeMainResolver{elig: map[[2]string]string{
		{testHarnessWorkspaceMembershipID, "omnipus"}: w.root,
	}})
	store := GetTaskStore(w.al)
	require.NotNil(t, store)
	oneAttempt := 1
	tk := &task.Task{
		Title: "Task card stop 2305", Prompt: "Do the work.", AgentID: "omnipus",
		Action: task.ActionLLM, Priority: 3, WorkspaceID: testHarnessWorkspaceMembershipID,
		Status: task.StatusInProgress, MaxAttempts: &oneAttempt,
	}
	require.NoError(t, store.Create(tk))
	sid, err := w.al.taskExecutor.StartTaskNow(context.Background(), tk.ID)
	require.NoError(t, err, "the task's real MAIN run must start")
	require.NotEmpty(t, sid)
	w.trackSession(sid)
	w.rememberTaskTurn(sid, tk.ID)
	require.Eventually(t, func() bool { return w.provider.callCount(sid) >= 1 }, 15*time.Second, 10*time.Millisecond,
		"the task run's first model call must start")
	return sid
}

func (w *taskCard2305World) launchHelper(t *testing.T, parentID, label string) steer.LaunchResult {
	t.Helper()
	child, err := NewSteerLauncher(w.al).Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: parentID, TargetAgentID: "omnipus", Task: "Help the task run.", Label: label,
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: label},
	})
	require.NoError(t, err, "launching helper %q under %s", label, parentID)
	w.trackSession(child.SessionID)
	return child
}

func (w *taskCard2305World) dispatchHelper(t *testing.T, child steer.LaunchResult) {
	t.Helper()
	dispatch, err := NewSteerLauncher(w.al).Dispatch(context.Background(), child.SessionID, child.Generation)
	require.NoError(t, err)
	require.Equal(t, steer.DispatchRunning, dispatch.State, "the helper must start running")
}

// stopMain is a person's Stop (tree false) or Stop all (tree true) in the
// agent's main chat.
func (w *taskCard2305World) stopMain(t *testing.T, tree bool) StopResult {
	t.Helper()
	res, err := w.al.StopSession(context.Background(), StopRequest{
		SessionID: w.root, Tree: tree, Channel: "web",
		By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: w.owner},
	})
	require.NoError(t, err, "the Stop in the main chat must be accepted")
	require.True(t, res.rootStopAccepted(w.root), "Stop in the main chat was not accepted (RootErr=%v, Unreachable=%v)",
		res.RootErr, res.Report.Unreachable)
	return res
}

// stopTask is Stop on the task: the REST /tasks/{id}/stop path.
func (w *taskCard2305World) stopTask(t *testing.T, sid string) {
	t.Helper()
	fired, armed, err := w.al.RequestCancelForSession(context.Background(), sid, w.owner, "web")
	require.NoError(t, err, "Stop on the task must be accepted")
	require.True(t, fired || armed, "Stop on the task must fire or arm a Stop")
}

// continueStopMain lands one queued accepted control on the main chat and
// carries it out with StopSession{Continue: ...}, as a continued Stop does.
func (w *taskCard2305World) continueStopMain(t *testing.T) StopResult {
	t.Helper()
	lifecycle := w.al.GetSessionLifecycleStore()
	outcome, grant, _, err := lifecycle.AcceptStopControl(w.root,
		session.StopControlIntent{Cause: session.StopCauseStop, Actor: "human:" + w.owner}, nil)
	require.NoError(t, err, "fixture: accept one stop control on the main chat")
	require.Equal(t, session.StopAcceptGranted, outcome, "fixture: the stop control must be accepted")
	require.NotEmpty(t, grant.ControlID)
	intents, err := lifecycle.UnfinishedStopIntents(w.root)
	require.NoError(t, err)
	require.Len(t, intents, 1, "fixture: the accepted control must leave one queued intent")
	intent := intents[0]
	res, err := w.al.StopSession(context.Background(), StopRequest{
		SessionID: w.root, Channel: "web", Continue: &intent,
		By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: w.owner},
	})
	require.NoError(t, err, "the continued Stop must be accepted")
	require.True(t, res.rootStopAccepted(w.root), "continued Stop was not accepted (RootErr=%v, Unreachable=%v)",
		res.RootErr, res.Report.Unreachable)
	return res
}

func (w *taskCard2305World) stopped(t *testing.T, sid string) bool {
	t.Helper()
	rec, err := w.al.GetSessionLifecycleStore().Load(sid)
	if err != nil {
		return false
	}
	return rec.Stopped()
}

func (w *taskCard2305World) cardState(t *testing.T, id string) string {
	t.Helper()
	rec, err := w.al.SecretRequests().Get(id, w.owner)
	require.NoError(t, err, "reading card %s", id)
	return rec.Card.State
}

func (w *taskCard2305World) singleCardID(t *testing.T, sid string) string {
	t.Helper()
	cards := w.al.SecretRequests().Snapshot(w.owner, sid)
	require.Len(t, cards, 1, "fixture: one card for session %s", sid)
	return cards[0].RequestId
}

func (w *taskCard2305World) startSignInTask(t *testing.T) (string, *taskCardSignInCall) {
	t.Helper()
	w.useSignInTool(t)
	sid := w.startTask(t)
	w.provider.setScript(sid, taskCardSignInScript())
	call := awaitSignInCard2305(t, w.signIn, sid)
	return sid, call
}

// requireSignInCardStays asserts a first Stop in the main chat left the
// task's sign-in card and turn alone, and that the turn after the Stop is the
// same turn as before.
func (w *taskCard2305World) requireSignInCardStays(t *testing.T, sid string, call *taskCardSignInCall, before *turnState) {
	t.Helper()
	require.Equal(t, []string{sid}, w.al.SecretRequests().SignInWaits(w.root),
		"the task's sign-in card must stay open in the main chat after a first Stop there")
	select {
	case end := <-call.ended:
		t.Fatalf("the first Stop ended the task's sign-in card as %q; the card must stay open so the person can sign in", end)
	case <-time.After(300 * time.Millisecond):
	}
	ts := w.turnStateFor(sid)
	require.NotNil(t, ts, "the task's turn must stay registered after the first Stop")
	require.Same(t, before, ts, "the task's turn after the first Stop must be the same turn as before")
	require.Same(t, call.turn, ts, "the waiting sign-in tool must run in the same turn that stays registered")
	require.True(t, ts.IsAlive(), "the task's turn must stay alive after the first Stop")
	require.False(t, ts.cancelFired.Load(), "the first Stop must not cancel the task's turn")
	require.False(t, ts.hardAbortRequested(), "the first Stop must not hard-abort the task's turn")
	require.Equal(t, 1, w.provider.callCount(sid), "the first Stop must not ask the model again")
}

// requireClosedCardRefusesAnswer proves a card whose run was stopped is
// closed (state stopped), not left open and refusing answers.
func (w *taskCard2305World) requireClosedCardRefusesAnswer(t *testing.T, cardID string) {
	t.Helper()
	require.Equal(t, "stopped", w.cardState(t, cardID), "a stopped run's card must be closed")
	values := map[string]string{"code": taskCard2305Code, "api_key": taskCard2305SecretValue}
	_, err := w.al.SecretRequests().Submit(cardID, w.owner, gen.SecretSubmitRequest{Values: &values})
	require.Error(t, err, "a closed card of a stopped run must refuse answers, not stay open")
	require.Equal(t, "stopped", w.cardState(t, cardID), "the stopped run's card must stay closed after a refused answer")
}

// submitSignInCode enters the fake code on the kept sign-in card, as the
// person's answer does through Registry.Submit. A refusal is the named
// finding: the first Stop marked the main chat stopped, so Submit refuses
// (and ends) a card that belongs to the task's run.
func (w *taskCard2305World) submitSignInCode(t *testing.T, call *taskCardSignInCall, cardID string) {
	t.Helper()
	values := map[string]string{"code": taskCard2305Code}
	rec, err := w.al.SecretRequests().Submit(cardID, w.owner, gen.SecretSubmitRequest{Values: &values})
	if err != nil {
		state, reason := "unknown", ""
		if got, gerr := w.al.SecretRequests().Get(cardID, w.owner); gerr == nil {
			state, reason = got.Card.State, got.ReasonCode
		}
		mainState := "no lifecycle record"
		if lrec, lerr := w.al.GetSessionLifecycleStore().Load(w.root); lerr == nil {
			mainState = fmt.Sprintf("%v (stopped=%v)", lrec.State, lrec.Stopped())
		}
		t.Fatalf("FINDING (order-legacy-23 #5; join-all order-3-after-2306): the first Stop in the main chat kept the task's sign-in card open, but signing in on it is refused: %v; card state %q reason %q; the main chat's lifecycle record is %s — the first Stop stamped the main chat stopped, so Submit's root-session check refuses (and ends) the task's card as \"root session is stopped or unavailable\". The rule requires that signing in still works after the first Stop.",
			err, state, reason, mainState)
	}
	require.Equal(t, "submitted", rec.Card.State, "the sign-in code must be accepted")
	select {
	case end := <-call.ended:
		require.Equal(t, tools.SignInAnswered, end, "the waiting sign-in call must receive the code and close the card as answered")
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting sign-in call did not receive the code from the card")
	}
	require.Equal(t, tools.SignInAnswered, call.closed)
	require.Equal(t, tools.SignInAnswered, call.answer.End)
	require.Equal(t, taskCard2305Code, call.answer.Code(), "the code entered must reach the waiting call")
}

// Row 1 (order-legacy-23 item 5): sign-in card of a task in the main chat,
// first Stop there: card and turn stay, signing in still works.
//
// Fault that must turn it red: dropping the pass-over of another task's run
// in stopSignInCards (its inOtherTaskRun guard) ends the card as SignInStopped
// and hard-aborts the task's turn on the first Stop; the open-card and live
// turn assertions fail first.
func TestTaskSignInCard2305_FirstStopInMainKeepsCardAndSignInWorks(t *testing.T) {
	w := newTaskCard2305World(t)
	sid, call := w.startSignInTask(t)
	require.NotNil(t, call.turn, "fixture: the sign-in tool ran inside a real turn")
	cardID := w.singleCardID(t, sid)
	require.Equal(t, 1, w.provider.callCount(sid), "fixture: the task run waits in its first model call")
	before := w.turnStateFor(sid)
	require.NotNil(t, before, "the task's turn must be registered before the first Stop")
	require.True(t, before.IsAlive(), "the task's turn must be alive before the first Stop")
	require.Same(t, call.turn, before, "fixture: the sign-in tool ran inside the task's live turn")

	res := w.stopMain(t, false)
	require.NotContains(t, res.Report.Reached, sid, "a first Stop in the main chat must not reach the task's run")
	w.requireSignInCardStays(t, sid, call, before)
	require.False(t, w.stopped(t, sid), "the task's run is not stopped by a first Stop in the main chat")

	w.submitSignInCode(t, call, cardID)
	require.Eventually(t, func() bool { return w.provider.callCount(sid) >= 2 }, 10*time.Second, 20*time.Millisecond,
		"the task run must go on with the code the person entered")
	require.Equal(t, "submitted", w.cardState(t, cardID), "the card must end as submitted after the code is used")
}

// Row 2 (order-legacy-23 item 5): the same for a helper of the task's run.
//
// Fault that must turn it red: inOtherTaskRun counting only the helper's own
// origin instead of walking the parent chain to the task run returns false,
// so the first Stop hard-aborts the helper's turn and ends its card.
func TestTaskSignInCard2305_FirstStopInMainKeepsHelperOfTaskRun(t *testing.T) {
	w := newTaskCard2305World(t)
	w.useSignInTool(t)
	taskSid := w.startTask(t)
	child := w.launchHelper(t, taskSid, "task-run-helper")
	w.provider.setScript(child.SessionID, taskCardSignInScript())
	w.dispatchHelper(t, child)
	call := awaitSignInCard2305(t, w.signIn, child.SessionID)
	cardID := w.singleCardID(t, child.SessionID)
	require.Equal(t, []string{child.SessionID}, w.al.SecretRequests().SignInWaits(w.root))
	require.Equal(t, 1, w.provider.callCount(taskSid), "fixture: the task run holds its own model call")
	require.Equal(t, 1, w.provider.callCount(child.SessionID), "fixture: the helper waits in its sign-in call")
	before := w.turnStateFor(child.SessionID)
	require.NotNil(t, before, "the helper's turn must be registered before the first Stop")
	require.True(t, before.IsAlive(), "the helper's turn must be alive before the first Stop")
	require.Same(t, call.turn, before, "fixture: the sign-in tool ran inside the helper's live turn")

	res := w.stopMain(t, false)
	require.NotContains(t, res.Report.Reached, child.SessionID, "a first Stop in the main chat must not reach the task's helper")
	w.requireSignInCardStays(t, child.SessionID, call, before)
	require.False(t, w.stopped(t, taskSid), "the task's run is not stopped by a first Stop in the main chat")

	w.submitSignInCode(t, call, cardID)
	require.Eventually(t, func() bool { return w.provider.callCount(child.SessionID) >= 2 }, 10*time.Second, 20*time.Millisecond,
		"the helper's turn must go on with the code the person entered")
	require.Equal(t, "submitted", w.cardState(t, cardID), "the helper's card must end as submitted after the code is used")
}

// Row 3 (order-legacy-23 item 5): Stop all in the main chat ends both card
// and turn of the task's run and of its helper.
//
// Fault that must turn it red: giving stopSignInCards stopAll=false on Stop
// all (or passing over a task's run whenever the stopped chat differs) leaves
// the cards open and their turns alive.
func TestTaskSignInCard2305_StopAllInMainEndsTaskCardsAndTurns(t *testing.T) {
	w := newTaskCard2305World(t)
	w.useSignInTool(t)
	taskSid := w.startTask(t)
	w.provider.setScript(taskSid, taskCardSignInScript())
	taskCall := awaitSignInCard2305(t, w.signIn, taskSid)
	child := w.launchHelper(t, taskSid, "task-run-helper")
	w.provider.setScript(child.SessionID, taskCardSignInScript())
	w.dispatchHelper(t, child)
	helperCall := awaitSignInCard2305(t, w.signIn, child.SessionID)
	require.ElementsMatch(t, []string{taskSid, child.SessionID}, w.al.SecretRequests().SignInWaits(w.root))
	taskBefore := w.turnStateFor(taskSid)
	require.NotNil(t, taskBefore, "the task's turn must be registered before Stop all")
	require.True(t, taskBefore.IsAlive(), "the task's turn must be alive before Stop all")
	require.Same(t, taskCall.turn, taskBefore, "fixture: the task's sign-in tool ran inside its live turn")
	helperBefore := w.turnStateFor(child.SessionID)
	require.NotNil(t, helperBefore, "the helper's turn must be registered before Stop all")
	require.True(t, helperBefore.IsAlive(), "the helper's turn must be alive before Stop all")
	require.Same(t, helperCall.turn, helperBefore, "fixture: the helper's sign-in tool ran inside its live turn")
	taskCardID := w.singleCardID(t, taskSid)
	helperCardID := w.singleCardID(t, child.SessionID)

	w.stopMain(t, true)
	receiveSignIn(t, taskCall.ended, tools.SignInStopped)
	receiveSignIn(t, helperCall.ended, tools.SignInStopped)
	require.Empty(t, w.al.SecretRequests().SignInWaits(w.root), "Stop all leaves no sign-in card open in the main chat")
	require.Eventually(t, func() bool {
		return w.turnStateFor(taskSid) == nil && w.turnStateFor(child.SessionID) == nil
	}, 15*time.Second, 25*time.Millisecond, "Stop all must end both the task's turn and its helper's turn")
	require.Equal(t, 1, w.provider.callCount(taskSid), "the task run is not asked again after Stop all")
	require.Equal(t, 1, w.provider.callCount(child.SessionID), "the helper is not asked again after Stop all")
	w.requireClosedCardRefusesAnswer(t, taskCardID)
	w.requireClosedCardRefusesAnswer(t, helperCardID)
}

// Row 4 (order-legacy-23 item 5): Stop on the task ends both card and turn of
// the task's run and of its helper.
//
// Fault that must turn it red: skipping the stopped session itself in
// stopSignInCards, or a Stop on the task that does not reach the helper's run
// (plain Stop instead of the tree cascade), leaves a card open and a turn
// alive.
func TestTaskSignInCard2305_StopOnTaskEndsBothCardsAndTurns(t *testing.T) {
	w := newTaskCard2305World(t)
	w.useSignInTool(t)
	taskSid := w.startTask(t)
	w.provider.setScript(taskSid, taskCardSignInScript())
	taskCall := awaitSignInCard2305(t, w.signIn, taskSid)
	child := w.launchHelper(t, taskSid, "task-run-helper")
	w.provider.setScript(child.SessionID, taskCardSignInScript())
	w.dispatchHelper(t, child)
	helperCall := awaitSignInCard2305(t, w.signIn, child.SessionID)
	require.ElementsMatch(t, []string{taskSid, child.SessionID}, w.al.SecretRequests().SignInWaits(w.root))
	taskBefore := w.turnStateFor(taskSid)
	require.NotNil(t, taskBefore, "the task's turn must be registered before Stop on the task")
	require.True(t, taskBefore.IsAlive(), "the task's turn must be alive before Stop on the task")
	require.Same(t, taskCall.turn, taskBefore, "fixture: the task's sign-in tool ran inside its live turn")
	helperBefore := w.turnStateFor(child.SessionID)
	require.NotNil(t, helperBefore, "the helper's turn must be registered before Stop on the task")
	require.True(t, helperBefore.IsAlive(), "the helper's turn must be alive before Stop on the task")
	require.Same(t, helperCall.turn, helperBefore, "fixture: the helper's sign-in tool ran inside its live turn")
	taskCardID := w.singleCardID(t, taskSid)
	helperCardID := w.singleCardID(t, child.SessionID)

	w.stopTask(t, taskSid)
	receiveSignIn(t, taskCall.ended, tools.SignInStopped)
	receiveSignIn(t, helperCall.ended, tools.SignInStopped)
	require.Empty(t, w.al.SecretRequests().SignInWaits(w.root), "Stop on the task ends its sign-in cards")
	require.Eventually(t, func() bool {
		return w.turnStateFor(taskSid) == nil && w.turnStateFor(child.SessionID) == nil
	}, 15*time.Second, 25*time.Millisecond, "Stop on the task must end both the task's turn and its helper's turn")
	require.Equal(t, 1, w.provider.callCount(taskSid), "the task run is not asked again after Stop on the task")
	require.Equal(t, 1, w.provider.callCount(child.SessionID), "the helper is not asked again after Stop on the task")
	w.requireClosedCardRefusesAnswer(t, taskCardID)
	w.requireClosedCardRefusesAnswer(t, helperCardID)
}

// Row 5 (order-legacy-23 item 5): a helper of the chat itself, with no task,
// ends as before on the first Stop in that chat.
//
// Fault that must turn it red: inOtherTaskRun treating a helper with no task
// run (or an unreadable chain) as another task's run leaves the card open and
// the helper's turn alive on the first Stop.
func TestTaskSignInCard2305_HelperOfChatWithoutTaskEndsOnFirstStop(t *testing.T) {
	w := newTaskCard2305World(t)
	w.useSignInTool(t)
	child := w.launchHelper(t, w.root, "chat-helper")
	w.provider.setScript(child.SessionID, taskCardSignInScript())
	w.dispatchHelper(t, child)
	call := awaitSignInCard2305(t, w.signIn, child.SessionID)
	require.Equal(t, []string{child.SessionID}, w.al.SecretRequests().SignInWaits(w.root))
	before := w.turnStateFor(child.SessionID)
	require.NotNil(t, before, "the chat helper's turn must be registered before the first Stop")
	require.True(t, before.IsAlive(), "the chat helper's turn must be alive before the first Stop")
	require.Same(t, call.turn, before, "fixture: the sign-in tool ran inside the chat helper's live turn")

	w.stopMain(t, false)
	receiveSignIn(t, call.ended, tools.SignInStopped)
	require.Empty(t, w.al.SecretRequests().SignInWaits(w.root), "a helper of the chat itself ends as before")
	require.Eventually(t, func() bool { return w.turnStateFor(child.SessionID) == nil },
		10*time.Second, 25*time.Millisecond, "the chat helper's turn must end on the first Stop")
	require.Equal(t, 1, w.provider.callCount(child.SessionID), "the model is not asked again after the Stop")
}

// Item 9 (order-legacy-23): a continued Stop (req.Continue) counts as NOT a
// first Stop: the task's sign-in card ends and its turn ends.
//
// Fault that must turn it red: StopRequest.firstStop() ignoring req.Continue
// treats the continued Stop as a first Stop, passes over the task's run, and
// leaves the card and turn open.
func TestTaskSignInCard2305_ContinuedStopEndsCard(t *testing.T) {
	w := newTaskCard2305World(t)
	sid, call := w.startSignInTask(t)
	cardID := w.singleCardID(t, sid)
	before := w.turnStateFor(sid)
	require.NotNil(t, before, "the task's turn must be registered before the continued Stop")
	require.True(t, before.IsAlive(), "the task's turn must be alive before the continued Stop")
	require.Same(t, call.turn, before, "fixture: the sign-in tool ran inside the task's live turn")

	res := w.continueStopMain(t)
	require.NotContains(t, res.Report.Reached, sid, "a continued Stop of the main chat does not sweep the task's run")
	receiveSignIn(t, call.ended, tools.SignInStopped)
	require.Empty(t, w.al.SecretRequests().SignInWaits(w.root),
		"a continued Stop is not a first Stop: the task's sign-in card ends")
	require.Eventually(t, func() bool { return w.turnStateFor(sid) == nil },
		15*time.Second, 25*time.Millisecond, "the task's turn must end with its card on a continued Stop")
	w.requireClosedCardRefusesAnswer(t, cardID)
}
