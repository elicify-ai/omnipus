package agent

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// D1: the helper ends while the run's own turn is still going (the run's model
// is held, not the Judge); then the run calls a command on Ask. The helper's
// text joins the live turn and is in the next question to the model; the card
// stands in the chat of the run; after a yes the command runs, in the same turn.
func TestTaskHandBack_D1_ApprovalStaysWithTheRun(t *testing.T) {
	const delegateID = "delegate-d1"
	const noteID = "write-d1-note"
	const claimID = "claim-d1"
	scenario := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall(delegateID, "delegate", `{"agent_id":"`+att2181HelperAgent+`","task":"prepare d1 note"}`)}).
		WithToolCalls([]providers.ToolCall{autoToolCall(noteID, "bash", taskNoteArgs2305("d1.txt", "d1"))}).
		WithToolCalls([]providers.ToolCall{autoToolCall(claimID, "goal_claim", `{"status":"blocked","evidence":"d1 done"}`)}).
		WithText("blocked: done")
	f := newAtt2181Fixture(t, scenario)
	work, err := workspace.SafeWorkDir(config.OmnipusHomeDir(), testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	exec, err := tools.NewExecToolWithConfig(work, true, f.al.GetConfig())
	require.NoError(t, err)
	f.al.RegisterTool(exec)
	helperInst, ok := f.al.GetRegistry().GetAgent(att2181HelperAgent)
	require.True(t, ok)
	helper := &att2181ParkedHelper{release: make(chan struct{})}
	helperInst.Provider = helper
	t.Cleanup(helper.release2181)
	parentInst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	hold := &holdChatProvider2305{LLMProvider: f.prov, holdAt: 2, entered: make(chan struct{}), release: make(chan struct{})}
	parentInst.Provider = hold
	t.Cleanup(hold.allow)
	tap := &handbackEventTap2305{steering: make(chan struct{})}
	f.al.SetEventSyncTap(tap.tap)
	t.Cleanup(func() { f.al.SetEventSyncTap(nil) })
	answers := newTaskApprovalAnswers2305(t)
	f.al.SetToolApprover(answers)

	tk := createCheckedAgentTask2305(t, f.al, testDefaultAgentID, att2181Workspace, "Prepare the d1 note")
	require.NoError(t, f.te.ExecuteTask(t.Context(), tk.ID, nil))
	require.Eventually(t, func() bool {
		got, err := f.tasks.Get(tk.ID)
		return err == nil && got.SessionID != ""
	}, 5*time.Second, 20*time.Millisecond, "D1: the run chat was not bound")
	runChat := f.att2181RunSession(t, tk.ID)
	select {
	case <-hold.entered:
	case <-time.After(15 * time.Second):
		t.Fatal("D1: the run did not reach the model question after starting the helper")
	}
	require.Eventually(t, func() bool { return helper.enteredCount() == 1 },
		15*time.Second, 20*time.Millisecond, "D1: the helper did not start")
	helper.release2181()
	select {
	case <-tap.steering:
	case <-time.After(15 * time.Second):
		t.Fatal("D1: the finished helper's text did not join the live turn")
	}
	steering := tap.steeringEvents()
	require.NotEmpty(t, steering, "D1: the helper's wake was not queued as steering into the live turn")
	sp, ok := steering[0].Payload.(InterruptReceivedPayload)
	require.True(t, ok, "D1: steering event payload shape changed")
	require.Equal(t, InterruptKindSteering, sp.Kind)
	require.Greater(t, sp.ContentLen, 0, "D1: the joined steering message carries the helper's text")
	hold.allow()

	req := awaitHandbackApproval2305(t, answers, "D1: the run did not call the command on Ask in the same turn")
	require.Equal(t, testDefaultAgentID, req.AgentID)
	require.Equal(t, runChat, req.SessionID, "D1: the card stands in the chat of the run")
	require.Equal(t, "bash", req.ToolName)
	require.Equal(t, noteID, req.ToolCallID)
	starts, ends := tap.turnEvents(runChat)
	require.Len(t, starts, 1, "D1: the card is raised during the run's first and only turn")
	require.Empty(t, ends, "D1: the turn must still be going when the card is raised")
	firstTurnID := starts[0].Meta.TurnID
	require.NotEmpty(t, firstTurnID)
	require.Equal(t, firstTurnID, req.TurnID, "D1: the card belongs to the same turn that started the helper")
	answerHandbackBash2305(t, req, runChat, noteID, work, "d1.txt", "d1")
	awaitTaskTerminalStatus2305(t, f, tk.ID, task.StatusFailed, "D1: the blocked task did not end Failed")
	joinGoalFixtureRuns(t, f.al)

	requests := f.prov.AllRequests()
	require.GreaterOrEqual(t, len(requests), 3, "D1: the model was not asked again after the command")
	require.False(t, providerRequestHas2305(requests[0], "helper part done"), "D1: helper text cannot precede the hand-back")
	require.False(t, providerRequestHas2305(requests[1], "helper part done"), "D1: the question in flight when the helper ended cannot contain its text")
	require.True(t, providerRequestHas2305(requests[2], "helper part done"), "D1: the helper's text must be in the next question to the model")
	starts, ends = tap.turnEvents(runChat)
	require.Len(t, starts, 1, "D1: the hand-back must not start another turn of the run")
	require.Len(t, ends, 1, "D1: the run ends with one turn")
	require.Equal(t, firstTurnID, starts[0].Meta.TurnID)
	require.Equal(t, firstTurnID, ends[0].Meta.TurnID)
}

// D2: the run's first try ends without the goal being met, the helper ends
// between the tries; the second try calls a command on Ask. The helper's text
// is in the first question of the second try; the card stands in the chat of
// the run; the second try has another turn id; the command runs only after yes.
func TestTaskHandBack_D2_ApprovalStaysWithTheRun(t *testing.T) {
	const beforeID = "write-d2-first-note"
	const delegateID = "delegate-d2"
	const noteID = "write-d2-note"
	const questionID = "question-d2-after-handback"
	const claimID = "claim-d2"
	scenario := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall(beforeID, "bash", taskNoteArgs2305("before-d2.txt", "before"))}).
		WithToolCalls([]providers.ToolCall{autoToolCall(delegateID, "delegate", `{"agent_id":"`+att2181HelperAgent+`","task":"prepare d2 note"}`)}).
		WithText("first try ended without a completion claim").
		WithToolCalls([]providers.ToolCall{autoToolCall(noteID, "bash", taskNoteArgs2305("d2.txt", "d2"))}).
		WithToolCalls([]providers.ToolCall{autoToolCall(questionID, tools.AskUserQuestionToolName, taskAskUserJSON)}).
		WithToolCalls([]providers.ToolCall{autoToolCall(claimID, "goal_claim", `{"status":"blocked","evidence":"d2 done"}`)}).
		WithText("blocked: done")
	f := newAtt2181Fixture(t, scenario)
	root, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	questionTool, ok := root.Tools.Get(tools.AskUserQuestionToolName)
	require.True(t, ok, "D2 must invoke the registered clarification tool")
	require.IsType(t, &tools.AskUserQuestionTool{}, questionTool)
	work, err := workspace.SafeWorkDir(config.OmnipusHomeDir(), testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	exec, err := tools.NewExecToolWithConfig(work, true, f.al.GetConfig())
	require.NoError(t, err)
	f.al.RegisterTool(exec)
	helperInst, ok := f.al.GetRegistry().GetAgent(att2181HelperAgent)
	require.True(t, ok)
	helper := &att2181ParkedHelper{release: make(chan struct{})}
	helperInst.Provider = helper
	t.Cleanup(helper.release2181)
	tap := &handbackEventTap2305{
		blockFirstEnd:   true,
		firstEnded:      make(chan string, 1),
		releaseFirstEnd: make(chan struct{}),
	}
	f.al.SetEventSyncTap(tap.tap)
	t.Cleanup(func() { f.al.SetEventSyncTap(nil) })
	t.Cleanup(tap.releaseFirst)
	answers := newTaskApprovalAnswers2305(t)
	f.al.SetToolApprover(answers)

	tk := createCheckedAgentTask2305(t, f.al, testDefaultAgentID, att2181Workspace, "Prepare the d2 note")
	require.NoError(t, f.te.ExecuteTask(t.Context(), tk.ID, nil))
	firstAsk := awaitHandbackApproval2305(t, answers, "D2: the first try did not raise its approval card")
	require.Equal(t, testDefaultAgentID, firstAsk.AgentID)
	firstChat := f.att2181RunSession(t, tk.ID)
	answerHandbackBash2305(t, firstAsk, firstChat, beforeID, work, "before-d2.txt", "before")
	require.Eventually(t, func() bool { return helper.enteredCount() == 1 },
		15*time.Second, 20*time.Millisecond, "D2: the helper did not start")
	var runChat string
	select {
	case runChat = <-tap.firstEnded:
	case <-time.After(15 * time.Second):
		t.Fatal("D2: the first try did not reach its turn end")
	}
	stored, err := f.tasks.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, stored.Status, "D2: the task must still be active when the helper hands back")
	require.Equal(t, runChat, stored.SessionID)
	require.Equal(t, runChat, firstChat, "D2: both tries use the first card's run chat")
	starts, ends := tap.turnEvents(runChat)
	require.Len(t, starts, 1, "D2: the first try is one turn")
	require.Len(t, ends, 1, "D2: the first try reached its turn end while the helper is parked")
	firstTurnID := starts[0].Meta.TurnID
	require.NotEmpty(t, firstTurnID)
	require.Equal(t, firstTurnID, ends[0].Meta.TurnID)
	require.Equal(t, firstTurnID, firstAsk.TurnID, "D2: the first card belongs to the turn before the hand-back")

	helper.release2181()
	var wake bus.InboundMessage
	select {
	case wake = <-f.al.bus.InboundChan():
	case <-time.After(15 * time.Second):
		t.Fatal("D2: the finished helper did not publish its hand-back between tries")
	}
	require.Equal(t, "system", wake.Channel)
	require.Equal(t, runChat, wake.AsyncTranscriptSessionID)
	require.Equal(t, testDefaultAgentID, wake.AsyncOriginAgentID)
	require.Equal(t, parentWakeSenderPrefix+"handback", wake.Sender.CanonicalID)
	require.Contains(t, wake.Content, "helper part done", "D2: the hand-back body carries the helper's text")
	outcomeID := wake.Metadata["steer_message_id"]
	require.NotEmpty(t, outcomeID, "D2: the hand-back names the retained child's final")

	include, err := f.al.placeSavedWakeInput(context.Background(), runChat, outcomeID, testDefaultAgentID)
	require.NoError(t, err, "D2: placing the saved helper text for the second try failed")
	require.True(t, include, "D2: the saved helper text was newly placed")
	tap.releaseFirst()

	req := awaitHandbackApproval2305(t, answers, "D2: the second try did not raise the command's approval card")
	require.Equal(t, testDefaultAgentID, req.AgentID)
	require.Equal(t, runChat, req.SessionID, "D2: the card stands in the chat of the run")
	require.Equal(t, "bash", req.ToolName)
	require.Equal(t, noteID, req.ToolCallID)
	require.NotEqual(t, firstTurnID, req.TurnID, "D2: the second try is a new turn")
	requests := f.prov.AllRequests()
	const firstTryRequests = 3 // Bash, delegate, then the first try's final text.
	require.Len(t, requests, firstTryRequests+1, "D2: the second try starts with one model request")
	for _, request := range requests[:firstTryRequests] {
		require.False(t, providerRequestHas2305(request, "helper part done"), "D2: helper text cannot be in the first try")
	}
	require.True(t, providerRequestHas2305(requests[firstTryRequests], "helper part done"), "D2: the helper's text must be in the first request of the second try")
	answerHandbackBash2305(t, req, runChat, noteID, work, "d2.txt", "d2")
	awaitTaskTerminalStatus2305(t, f, tk.ID, task.StatusFailed, "D2: the blocked task did not end Failed")
	joinGoalFixtureRuns(t, f.al)
	require.Empty(t, answers.requests, "only the two Bash approvals, not a third card for the clarification")
	question, seen := handbackToolReceipt2305(f.prov, questionID)
	require.True(t, seen, "D2: the resumed model must receive its clarification result")
	require.Contains(t, question, "no_human_surface: this turn runs unattended (scheduled/headless)",
		"D2: asking for a tool approval does not make the resumed turn attended for AskUserQuestion")
	starts, ends = tap.turnEvents(runChat)
	require.Len(t, starts, 2, "D2: the second try starts its own turn")
	require.Len(t, ends, 2, "D2: both tries end their turn")
	require.Equal(t, firstTurnID, starts[0].Meta.TurnID)
	require.Equal(t, req.TurnID, starts[1].Meta.TurnID)
	require.Equal(t, req.TurnID, ends[1].Meta.TurnID)
	require.NotEqual(t, starts[0].Meta.TurnID, starts[1].Meta.TurnID)
}

type handbackEventTap2305 struct {
	mu              sync.Mutex
	events          []Event
	steering        chan struct{}
	steerOnce       sync.Once
	blockFirstEnd   bool
	firstEnded      chan string
	releaseFirstEnd chan struct{}
	releaseOnce     sync.Once
	endStateMu      sync.Mutex
	endBlocked      bool
}

func (h *handbackEventTap2305) tap(e Event) {
	h.mu.Lock()
	h.events = append(h.events, e)
	h.mu.Unlock()
	if h.steering != nil && e.Kind == EventKindInterruptReceived {
		if p, ok := e.Payload.(InterruptReceivedPayload); ok && p.Kind == InterruptKindSteering {
			h.steerOnce.Do(func() { close(h.steering) })
		}
	}
	if !h.blockFirstEnd || e.Kind != EventKindTurnEnd || e.Meta.AgentID != testDefaultAgentID {
		return
	}
	p, ok := e.Payload.(TurnEndPayload)
	if !ok || p.SessionID == "" {
		return
	}
	h.endStateMu.Lock()
	first := !h.endBlocked
	if first {
		h.endBlocked = true
	}
	h.endStateMu.Unlock()
	if first {
		if h.firstEnded != nil {
			h.firstEnded <- p.SessionID
		}
		if h.releaseFirstEnd != nil {
			<-h.releaseFirstEnd
		}
	}
}

func (h *handbackEventTap2305) releaseFirst() {
	if h.releaseFirstEnd != nil {
		h.releaseOnce.Do(func() { close(h.releaseFirstEnd) })
	}
}

func (h *handbackEventTap2305) steeringEvents() []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Event
	for _, e := range h.events {
		if e.Kind == EventKindInterruptReceived {
			if p, ok := e.Payload.(InterruptReceivedPayload); ok && p.Kind == InterruptKindSteering {
				out = append(out, e)
			}
		}
	}
	return out
}

func (h *handbackEventTap2305) turnEvents(runChat string) (starts, ends []Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.events {
		if e.Meta.AgentID != testDefaultAgentID {
			continue
		}
		switch p := e.Payload.(type) {
		case TurnStartPayload:
			if e.Kind == EventKindTurnStart && p.SessionID == runChat {
				starts = append(starts, e)
			}
		case TurnEndPayload:
			if e.Kind == EventKindTurnEnd && p.SessionID == runChat {
				ends = append(ends, e)
			}
		}
	}
	return starts, ends
}

type holdChatProvider2305 struct {
	providers.LLMProvider
	mu          sync.Mutex
	calls       int
	holdAt      int
	entered     chan struct{}
	release     chan struct{}
	enteredOnce sync.Once
	releaseOnce sync.Once
}

func (p *holdChatProvider2305) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.mu.Unlock()
	if n == p.holdAt {
		p.enteredOnce.Do(func() { close(p.entered) })
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return p.LLMProvider.Chat(ctx, msgs, defs, model, opts)
}

func (p *holdChatProvider2305) allow() {
	p.releaseOnce.Do(func() { close(p.release) })
}

func awaitHandbackApproval2305(t *testing.T, a *taskApprovalAnswers2305, failure string) taskApprovalRequest2305 {
	t.Helper()
	select {
	case req := <-a.requests:
		return req
	case <-time.After(15 * time.Second):
		t.Fatal(failure)
		return taskApprovalRequest2305{}
	}
}

func awaitTaskTerminalStatus2305(t *testing.T, f *att2181Fixture, id string, want task.Status, failure string) {
	t.Helper()
	require.Eventually(t, func() bool {
		got, err := f.tasks.Get(id)
		return err == nil && got.Status == want
	}, 20*time.Second, 25*time.Millisecond, failure)
}

func providerRequestHas2305(req []providers.Message, needle string) bool {
	for _, msg := range req {
		if strings.Contains(msg.Content, needle) {
			return true
		}
	}
	return false
}

func answerHandbackBash2305(t *testing.T, req taskApprovalRequest2305, runChat, callID, work, file, text string) {
	t.Helper()
	require.Equal(t, runChat, req.SessionID)
	require.Equal(t, "bash", req.ToolName)
	require.Equal(t, callID, req.ToolCallID)
	require.NotEmpty(t, req.TurnID)
	require.Equal(t, taskNoteCommand2305(file, text), req.Args["command"])
	path := filepath.Join(work, file)
	_, err := os.Lstat(path)
	require.ErrorIs(t, err, fs.ErrNotExist, "the command has not run before the answer")
	req.answer <- true
	require.Eventually(t, func() bool {
		got, err := os.ReadFile(path)
		return err == nil && string(got) == text
	}, 5*time.Second, 20*time.Millisecond, "the real command writes the note after approval")
}

func taskNoteArgs2305(file, text string) string {
	encoded, _ := json.Marshal(taskNoteCommand2305(file, text)) // A string always marshals.
	return `{"command":` + string(encoded) + `}`
}

func taskNoteCommand2305(file, text string) string {
	if runtime.GOOS == "windows" {
		return "Set-Content -NoNewline -Encoding ascii -Path " + file + " -Value " + text
	}
	return "printf " + text + " > " + file
}

func handbackToolReceipt2305(p *testutil.ScenarioProvider, callID string) (string, bool) {
	for _, req := range p.AllRequests() {
		for _, msg := range req {
			if msg.Role == "tool" && msg.ToolCallID == callID {
				return msg.Content, true
			}
		}
	}
	return "", false
}

type taskHandbackJudge2305 struct {
	providers.LLMProvider
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (p *taskHandbackJudge2305) allow() { p.once.Do(func() { close(p.release) }) }

func (p *taskHandbackJudge2305) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	select {
	case p.started <- struct{}{}:
	default:
	}
	select {
	case <-p.release:
		return p.LLMProvider.Chat(ctx, msgs, defs, model, opts)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
