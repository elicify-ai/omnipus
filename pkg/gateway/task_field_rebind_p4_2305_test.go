package gateway

// Row for the package 4 open point on a task whose chat is already bound: the
// spec (§ "The new field on a task", lines 259-263) says the field is applied
// when a run starts, so a change counts from the next run while a run that is
// still open keeps the choice it started with. The ended run here is real
// (the worker's blocked goal_claim ends it Failed and closes its TaskRun), the
// restart is the real run_task tool called by a real scripted caller turn in a
// real gateway chat, and the question comes from the real agent loop.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// TestTaskField_RerunAfterFailedRun_BoxChangeCounts proves that after a run has
// ended Failed, changing the task's box is applied when the next run starts
// (spec § "The new field on a task"): Run now starts a fresh run in a new chat
// and both directions of the box take effect — ticked asks, cleared runs
// unasked.
func TestTaskField_RerunAfterFailedRun_BoxChangeCounts(t *testing.T) {
	cases := []struct {
		name        string
		firstBoxOn  bool
		secondBoxOn bool
	}{
		{name: "first-on-second-off", firstBoxOn: true, secondBoxOn: false},
		{name: "first-off-second-on", firstBoxOn: false, secondBoxOn: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const firstMail, secondMail = "2305-rerun-mail-1", "2305-rerun-mail-2"
			firstWorker := l11263Script(taskMailCall2305(firstMail, "First run"), l11263Claim())
			secondWorker := l11263Script(taskMailCall2305(secondMail, "Second run"), l11263Claim())
			h, mail := taskMailHarness2305(t, false, map[string]*l11263Provider{l11263Agent: firstWorker})
			id := h.createTask(t, "").Id
			runs := h.api.agentLoop.SubscribeEvents(256)
			t.Cleanup(func() { h.api.agentLoop.UnsubscribeEvents(runs.ID) })
			if tc.firstBoxOn {
				p := patchTask(t, h.api, id, `{"ask_before_approval_steps":true}`)
				require.Equal(t, http.StatusOK, p.Code, "prepare the checked first run: %s", p.Body.String())
			}
			readTaskField2305(t, h, id, tc.firstBoxOn)
			h.startBoard(t, gen.Task{Id: id})
			oldChat := h.awaitTaskRunSession(t, id)

			if tc.firstBoxOn {
				card := awaitTaskCard2305(t, h, firstWorker, firstMail, "send_email")
				h.requireApprovalFrameTargets(t, card, oldChat, "the checked first run asks in its run chat")
				require.Empty(t, mail.snapshot(), "no email before Yes")
				answerTaskCard2305(t, h, card.ApprovalID, "allow_once", http.StatusOK)
			}
			require.Contains(t, requireToolReceipt2305(t, firstWorker, firstMail), `"sent":true`,
				"the first run sends once its card (if any) is answered")
			requireSettledRunEvent2305(t, h, runs.C, id, oldChat)
			final, err := h.api.taskStore.Get(id)
			require.NoError(t, err)
			require.Equal(t, task.StatusFailed, final.Status)
			require.Equal(t, oldChat, final.SessionID, "the ended first run's chat")
			requireRunClosed2305(t, h, id, oldChat)
			require.Len(t, mail.snapshot(), 1, "one send from the first run")

			nextBox := `{"ask_before_approval_steps":false}`
			if tc.secondBoxOn {
				nextBox = `{"ask_before_approval_steps":true}`
			}
			p := patchTask(t, h.api, id, nextBox)
			require.Equal(t, http.StatusOK, p.Code, "change the box after the failed run: %s", p.Body.String())
			readTaskField2305(t, h, id, tc.secondBoxOn)
			inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
			require.True(t, ok)
			inst.Provider = secondWorker

			h.startCalendar(t, id)
			var newChat string
			require.Eventually(t, func() bool {
				tk, err := h.api.taskStore.Get(id)
				if err != nil {
					return false
				}
				if tk.SessionID != "" && tk.SessionID != oldChat {
					newChat = tk.SessionID
					return true
				}
				return false
			}, 15*time.Second, 10*time.Millisecond, "Run now after the failed run must open a fresh run chat")

			if tc.secondBoxOn {
				card := awaitTaskCard2305(t, h, secondWorker, secondMail, "send_email")
				h.requireApprovalFrameTargets(t, card, newChat, "the ticked box applies to the next run started after the failed run")
				require.Len(t, mail.snapshot(), 1, "the checked second run holds its email until Yes")
				answerTaskCard2305(t, h, card.ApprovalID, "allow_once", http.StatusOK)
			}
			require.Contains(t, requireToolReceipt2305(t, secondWorker, secondMail), `"sent":true`,
				"the second run sends once its card (if any) is answered")
			requireSettledRunEvent2305(t, h, runs.C, id, newChat)
			awaitTerminalNoDrain2305(t, h, id, "the second run must settle after its answer")
			require.Len(t, mail.snapshot(), 2, "one send per run")
			requireRunCount2305(t, h, id, oldChat, 1)
			requireRunCount2305(t, h, id, newChat, 1)
			requireRunClosed2305(t, h, id, newChat)
			requireNoNewApproval2305(t, h, 1)
		})
	}
}

// The task status becomes terminal before the run-history write. The run
// event, unlike the task status, is emitted only after CloseRun succeeds.
func requireSettledRunEvent2305(t *testing.T, h *l11263Harness, events <-chan agent.Event, id, chat string) {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case event, open := <-events:
			require.True(t, open, "the task event stream closed before run settlement")
			if event.Kind != agent.EventKindTaskRunStatus {
				continue
			}
			status, ok := event.Payload.(agent.TaskRunStatusPayload)
			require.True(t, ok, "the run status event must carry its task and run IDs")
			if status.TaskID != id || !task.IsTerminal(task.Status(status.Status)) {
				continue
			}
			runs, err := h.api.taskStore.ListRuns(id)
			require.NoError(t, err)
			for _, run := range runs {
				if run.RunID == status.RunID && run.SessionID == chat {
					require.False(t, run.IsOpen(), "a terminal run event must follow the durable close")
					require.Equal(t, status.Status, string(run.Status))
					return
				}
			}
			t.Fatal("terminal run event has no durable record for the expected chat")
		case <-deadline.C:
			t.Fatal("the run did not publish its terminal status after closing")
		}
	}
}

// TestTaskField_OpenRunKeepsItsChoice proves the third half: while a run is
// still open, changing the task's box must not change that run's choice.
func TestTaskField_OpenRunKeepsItsChoice(t *testing.T) {
	t.Run("started-asking-cleared-stays-asking", func(t *testing.T) {
		const mailCall = "2305-open-on-mail"
		gate := newL11263Latch()
		worker := l11263Script(taskMailCall2305(mailCall, "Open run keeps asking"), l11263Claim())
		worker.steps[0].wait = gate.ch
		h, mail := taskMailHarness2305(t, false, map[string]*l11263Provider{l11263Agent: worker})
		t.Cleanup(gate.release)
		id := h.createTask(t, "").Id
		p := patchTask(t, h.api, id, `{"ask_before_approval_steps":true}`)
		require.Equal(t, http.StatusOK, p.Code, "%s", p.Body.String())
		readTaskField2305(t, h, id, true)
		h.startBoard(t, gen.Task{Id: id})
		chat := h.awaitTaskRunSession(t, id)
		requireOpenRun2305(t, h, id, chat)

		p = patchTask(t, h.api, id, `{"ask_before_approval_steps":false}`)
		require.Equal(t, http.StatusOK, p.Code, "the person clears the box while the run is open: %s", p.Body.String())
		readTaskField2305(t, h, id, false)
		gate.release()

		card := awaitTaskCard2305(t, h, worker, mailCall, "send_email")
		h.requireApprovalFrameTargets(t, card, chat, "a running run keeps the choice it started with")
		require.Empty(t, mail.snapshot(), "no email before Yes")
		answerTaskCard2305(t, h, card.ApprovalID, "allow_once", http.StatusOK)
		require.Contains(t, requireToolReceipt2305(t, worker, mailCall), `"sent":true`)
		awaitTerminalNoDrain2305(t, h, id, "the run ends after the answer")
		require.Len(t, mail.snapshot(), 1)
	})

	t.Run("started-unasked-ticked-stays-unasked", func(t *testing.T) {
		const mailCall = "2305-open-off-mail"
		gate := newL11263Latch()
		worker := l11263Script(taskMailCall2305(mailCall, "Open run stays unasked"), l11263Claim())
		worker.steps[0].wait = gate.ch
		h, mail := taskMailHarness2305(t, false, map[string]*l11263Provider{l11263Agent: worker})
		t.Cleanup(gate.release)
		id := h.createTask(t, "").Id
		readTaskField2305(t, h, id, false)
		h.startBoard(t, gen.Task{Id: id})
		chat := h.awaitTaskRunSession(t, id)
		requireOpenRun2305(t, h, id, chat)

		p := patchTask(t, h.api, id, `{"ask_before_approval_steps":true}`)
		require.Equal(t, http.StatusOK, p.Code, "the person ticks the box while the run is open: %s", p.Body.String())
		readTaskField2305(t, h, id, true)
		gate.release()

		require.Contains(t, requireToolReceipt2305(t, worker, mailCall), `"sent":true`,
			"a running run keeps the choice it started with")
		awaitTerminalNoDrain2305(t, h, id, "the run ends")
		require.Len(t, mail.snapshot(), 1)
		requireNoNewApproval2305(t, h, 0)
	})
}

func requireRunTaskReceipt2305(t *testing.T, caller *l11263Provider, callID string) map[string]any {
	t.Helper()
	raw := requireToolReceipt2305(t, caller, callID)
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &payload),
		"run_task must succeed for a task restarted in its bound chat; answered: %s", raw)
	sid, _ := payload["session_id"].(string)
	require.NotEmpty(t, sid, "the run_task receipt names the run's chat: %s", raw)
	return payload
}

func awaitTerminalNoDrain2305(t *testing.T, h *l11263Harness, id, why string) *task.Task {
	t.Helper()
	var final task.Task
	require.Eventually(t, func() bool {
		current, err := h.api.taskStore.Get(id)
		if err != nil {
			return false
		}
		final = *current
		return task.IsTerminal(current.Status)
	}, 20*time.Second, 10*time.Millisecond, "%s (status %s)", why, final.Status)
	return &final
}

func requireOpenRun2305(t *testing.T, h *l11263Harness, id, chat string) {
	t.Helper()
	require.Eventually(t, func() bool {
		runs, err := h.api.taskStore.ListRuns(id)
		if err != nil {
			return false
		}
		for i := range runs {
			if runs[i].SessionID == chat && runs[i].IsOpen() {
				return true
			}
		}
		return false
	}, 10*time.Second, 10*time.Millisecond, "the real task store must hold an open run bound to the chat")
}

func requireRunClosed2305(t *testing.T, h *l11263Harness, id, chat string) {
	t.Helper()
	runs, err := h.api.taskStore.ListRuns(id)
	require.NoError(t, err)
	found := false
	for i := range runs {
		if runs[i].SessionID != chat {
			continue
		}
		found = true
		require.False(t, runs[i].IsOpen(), "an ended run must be closed in the real task store")
	}
	require.True(t, found, "the ended run is recorded in the real task store")
}

func requireRunCount2305(t *testing.T, h *l11263Harness, id, chat string, want int) {
	t.Helper()
	require.Eventually(t, func() bool {
		runs, err := h.api.taskStore.ListRuns(id)
		if err != nil {
			return false
		}
		count := 0
		for i := range runs {
			if runs[i].SessionID != chat {
				continue
			}
			if runs[i].IsOpen() {
				return false
			}
			count++
		}
		return count == want
	}, 10*time.Second, 10*time.Millisecond, "the task store records %d ended runs in the same bound chat", want)
}

func requireNoNewApproval2305(t *testing.T, h *l11263Harness, wantEntries int) {
	t.Helper()
	require.Empty(t, h.reg.pendingApprovals(), "no new approval may wait after the run ends")
	h.reg.mu.Lock()
	entries := len(h.reg.entries)
	h.reg.mu.Unlock()
	require.Equal(t, wantEntries, entries, "no new approval may have been raised")
	for {
		select {
		case raw := <-h.tab.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame))
			require.NotEqual(t, "tool_approval_required", frame["type"], "no new approval frame: %s", raw)
		default:
			return
		}
	}
}
