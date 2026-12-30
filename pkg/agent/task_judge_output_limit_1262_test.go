package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
)

const (
	row2ClaimEvidence = "Verified that report.md lists all three supplier quotes."
	row2InternalCode  = "judge_output_truncated"
)

// #1262 row 2: retry the Judge, not the worker, when its verdict is cut off.
func TestTaskJudgeOutputLimit_RetryCompletesSameClaim(t *testing.T) {
	final, calls := runTaskWithJudgeOutputLimit(t, true)
	if len(calls) != 2 || final.Status != task.StatusDone {
		t.Errorf("Judge calls=%d, task status=%q; want 2 calls and done after the first cut-off", len(calls), final.Status)
	}
	if len(calls) >= 2 && calls[0].task != nil && calls[1].task != nil {
		// The second provider call observes the persisted retry reason before
		// returning the completed verdict that replaces it.
		first, retry := calls[0].task.Result, calls[1].task.Result
		if retry == first || !strings.Contains(strings.ToLower(retry), "judge") {
			t.Errorf("task reason at retry=%q (before cut-off=%q); want a new reason about the Judge", retry, first)
		}
		if strings.Contains(retry, row2InternalCode) {
			t.Errorf("in-flight task reason exposes the internal truncation code: %q", retry)
		}
	}
}

// #1262 row 2: exhaust exactly three Judge calls for one claim and keep the work.
func TestTaskJudgeOutputLimit_RepeatedCutoffFailsWithEvidence(t *testing.T) {
	final, calls := runTaskWithJudgeOutputLimit(t, false)
	if len(calls) != 3 || final.Status != task.StatusFailed {
		t.Errorf("Judge calls=%d, task status=%q; want 3 calls and failed after repeated cut-offs", len(calls), final.Status)
	}
	if !strings.Contains(final.Result, row2ClaimEvidence) {
		t.Errorf("failed task result=%q; want the worker's evidence %q retained", final.Result, row2ClaimEvidence)
	}
	text := strings.ToLower(final.Result)
	if !strings.Contains(text, "raise the judge's max tokens") || !strings.Contains(text, "narrow the criteria") {
		t.Errorf("failed task result=%q; want guidance to raise the Judge's max tokens or narrow the criteria", final.Result)
	}
	if strings.Contains(text, row2InternalCode) {
		t.Errorf("failed task result exposes the internal truncation code: %q", final.Result)
	}
}

type taskJudgeOutputLimitCall struct {
	claim string
	task  *task.Task
	err   error
}

type taskJudgeOutputLimitProvider struct {
	*b6ScriptedJudge // supplies a completed verdict for every criterion in the request
	store            *task.Store
	taskID           string
	completeOnRetry  bool
	mu               sync.Mutex
	calls            []taskJudgeOutputLimitCall
}

func (p *taskJudgeOutputLimitProvider) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	var user string
	for _, msg := range msgs {
		if msg.Role == "user" && !msg.Volatile {
			user = msg.Content
		}
	}
	// Read the actual claim section, not any copy of the evidence elsewhere
	// in the prompt (e.g. the transcript window).
	_, section, _ := strings.Cut(user, "## Worker's own completion claim")
	_, claim, _ := strings.Cut(section, "\n")
	current, err := p.store.Get(p.taskID)
	p.mu.Lock()
	p.calls = append(p.calls, taskJudgeOutputLimitCall{claim: strings.TrimSpace(claim), task: current, err: err})
	call := len(p.calls)
	p.mu.Unlock()

	if p.completeOnRetry && call > 1 {
		return p.b6ScriptedJudge.Chat(ctx, msgs, defs, model, opts)
	}
	return &providers.LLMResponse{Content: e7CutOffVerdict, FinishReason: "length"}, nil
}

func runTaskWithJudgeOutputLimit(t *testing.T, completeOnRetry bool) (*task.Task, []taskJudgeOutputLimitCall) {
	t.Helper()
	worker := newClaimingWorker(turnClaimMet(row2ClaimEvidence))
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	tk := newRunLoopTask(t, al, nil)
	judge := &taskJudgeOutputLimitProvider{
		b6ScriptedJudge: &b6ScriptedJudge{metFromCall: 1},
		store:           al.taskStore, taskID: tk.ID, completeOnRetry: completeOnRetry,
	}
	judgeInst.Provider = judge
	// Disable same-turn auto-continuation so each provider call counts one
	// Judge invocation. The real turn still classifies the length finish.
	judgeInst.MaxIterations = 1

	if err := al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil); err != nil {
		t.Fatalf("ExecuteTask: %v", err)
	}
	// Join the executor, including any redispatch, before counting worker
	// turns. No polling of the task while it is being adjudicated.
	al.taskExecutor.wg.Wait()
	final, err := al.taskStore.Get(tk.ID)
	if err != nil {
		t.Fatalf("read task after execution: %v", err)
	}
	if got := worker.turnsStarted(); got != 1 || final.AttemptCount != tk.AttemptCount {
		t.Errorf("worker turns=%d, attempts=%d; want 1 turn and unchanged attempt count %d", got, final.AttemptCount, tk.AttemptCount)
	}
	for i, call := range judge.calls {
		if call.claim != row2ClaimEvidence {
			t.Errorf("Judge call %d got claim %q; want the worker's original claim %q", i+1, call.claim, row2ClaimEvidence)
		}
		if call.err != nil || call.task == nil {
			t.Errorf("read task at Judge call %d: task=%v err=%v", i+1, call.task, call.err)
			continue
		}
		if call.task.Status != task.StatusInProgress || call.task.AttemptCount != tk.AttemptCount {
			t.Errorf("at Judge call %d: task status=%q, attempts=%d; want in progress and unchanged attempt count %d",
				i+1, call.task.Status, call.task.AttemptCount, tk.AttemptCount)
		}
	}
	return final, judge.calls
}
