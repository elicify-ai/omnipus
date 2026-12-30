package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/email"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const askTaskField2305 = "ask_before_approval_steps"
const inheritedApprovalNote2305 = `"Ask me before steps that need approval" is on for this task, because the run that created it has it on. Only a person can turn it off.`

// Only the SMTP edge is substituted; send_email itself remains the real tool.
type taskMailWire2305 struct {
	email.Transport
	mu   sync.Mutex
	sent []email.SendRequest
}

func (s *taskMailWire2305) Send(_ context.Context, req email.SendRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, req)
	return nil
}

func (s *taskMailWire2305) snapshot() []email.SendRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]email.SendRequest(nil), s.sent...)
}

func taskMailCall2305(id, subject string) providers.ToolCall {
	return l11263Call(id, "send_email", map[string]any{"to": []any{"recipient@example.invalid"}, "subject": subject, "body": "Spec mail fixture."})
}

func taskMailHarness2305(t *testing.T, auto bool, scripts map[string]*l11263Provider) (*l11263Harness, *taskMailWire2305) {
	t.Helper()
	h := newL11263Harness(t, auto, config.ToolPolicyAsk, scripts, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["send_email"] = "ask"
		cfg.Sandbox.ToolPolicies["create_task"] = "allow"
		cfg.Sandbox.ToolPolicies["update_task"] = "allow"
		cfg.Sandbox.ToolPolicies["get_task"] = "allow"
		offerToolLevels(cfg, "send_email", "create_task", "update_task", "get_task")
	})
	h.api.approvalReg = h.reg
	wire := &taskMailWire2305{}
	h.api.agentLoop.RegisterTool(tools.NewSendEmailTool(tools.EmailTransports{testHarnessWorkspaceMembershipID: wire}))
	return h, wire
}

// Rows 8/9: vary the real start and installation/main-chat settings separately
// from the task field. The transport observations detect premature delivery.
func TestTaskRun_OnlyItsOwnBoxCounts(t *testing.T) {
	for _, row := range []struct {
		name, start, field string
		protection, main   bool
		attachMain         bool
	}{
		{"main-all-off", "board", "", false, false, true},
		{"isolated-all-off", "board", "", false, false, false},
		{"scheduled-all-off", "scheduled", "", false, false, false},
		{"plan-all-off", "plan-member", "", false, false, false},
		{"protection-only", "board", "false", true, false, true},
		{"main-only", "board", "false", false, true, true},
		{"box-on-protection-on", "board", "true", true, false, true},
		{"box-on-main-on", "board", "true", false, true, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			worker := l11263Script(taskMailCall2305("2305-mail", "Task-only switch"), l11263Claim())
			h, mail := taskMailHarness2305(t, row.protection, map[string]*l11263Provider{l11263Agent: worker})
			var mainID string
			if row.attachMain {
				h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
				var err error
				var eligible bool
				// The resolver materializes the main before setting a persisted Off.
				mainID, eligible, err = (taskMainResolver{api: h.api}).EligibleMain(testHarnessWorkspaceMembershipID, l11263Agent)
				require.NoError(t, err, "main chat must exist for the conflicting switch")
				require.True(t, eligible, "fixture agent is eligible for a real main chat")
				require.NoError(t, h.api.agentLoop.SetSessionAutoApprove(mainID, &row.main))
			}
			var id string
			if row.start == "plan-member" {
				id = h.startPlan(t).Id
			} else {
				id = h.createTask(t, "").Id
				if row.field != "" {
					p := patchTask(t, h.api, id, fmt.Sprintf(`{%q:%s}`, askTaskField2305, row.field))
					require.Equal(t, http.StatusOK, p.Code, "set task field: %s", p.Body.String())
				}
				if row.start == "scheduled" {
					armLoginTask2305(t, h, id, newCalendarScheduler2305(t, h))
				} else {
					h.startBoard(t, gen.Task{Id: id})
				}
			}
			chat := h.awaitTaskRunSession(t, id)
			if row.attachMain {
				meta, err := h.api.agentLoop.GetSessionStore().GetMeta(chat)
				require.NoError(t, err)
				require.Equal(t, mainID, meta.ParentSessionID, "instrument: real main-child run, not an isolated fall-through")
			}
			if row.field == "true" {
				entry := awaitTaskCard2305(t, h, worker, "2305-mail", "send_email")
				h.requireApprovalFrameTargets(t, entry, chat, "task box on overrides both other switches")
				requireRunAutoModifier2305(t, h, chat, false)
				require.Empty(t, mail.snapshot(), "the email cannot leave before Yes")
				answerTaskCard2305(t, h, entry.ApprovalID, "allow_once", http.StatusOK)
				h.awaitTaskAnswered(t, id)
				h.requireOneApprovalEntryTotal(t)
			} else {
				h.awaitTask(t, id)
				requireRunAutoModifier2305(t, h, chat, true)
			}
			require.Equal(t, []email.SendRequest{{To: "recipient@example.invalid", Subject: "Task-only switch", Body: "Spec mail fixture."}}, mail.snapshot(), "one real delivery with the fixture recipient, subject and body")
		})
	}
}

func requireRunAutoModifier2305(t *testing.T, h *l11263Harness, chat string, want bool) {
	t.Helper()
	var frame map[string]any
	require.NoError(t, json.Unmarshal(h.ws.sessionStateBytes(h.tab, chat), &frame))
	require.Equal(t, want, frame["auto_approve_modifier"], "reload receives the task's effective Auto setting, not Protection fallback")
}

func TestTaskRun_CheckCommandFollowsTaskBox(t *testing.T) {
	const destructive = "git -C judge-fixture reset --hard"
	for _, row := range []struct{ auto, box, runs, destroys bool }{
		{false, false, true, false}, {true, true, true, false}, {false, true, false, false}, {true, false, true, true},
	} {
		t.Run(fmt.Sprintf("protection=%t/box=%t/destructive=%t", row.auto, row.box, row.destroys), func(t *testing.T) {
			pinNoKernelSandboxFor2181(t)
			worker := l11263Script(l11263Call("2305-met", "goal_claim", map[string]any{"status": "met", "evidence": "The declared check verifies the result."}))
			h := newL11263Harness(t, row.auto, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
				cfg.Agents.List = append(cfg.Agents.List, judgeAgentForTaskRunTests(t))
			})
			command := "echo judge-2305 > judge-2305.txt"
			path := filepath.Join(h.workDir, "judge-2305.txt")
			if row.destroys {
				command = destructive
				path = prepareJudgeScratchRepo2305(t, h.workDir)
			}
			criterion := fmt.Sprintf(`[{"kind":"check","text":"run the declared check","check":{"command":%q,"expected_exit_code":0},"author":{"kind":"user","id":"tester"}},{"text":"the result reports the check","author":{"kind":"user","id":"tester"}}]`, command)
			created := postApprovalFieldTask2305(t, h, fmt.Sprintf(`,"%s":%t`, askTaskField2305, row.box), criterion)
			require.Equal(t, http.StatusCreated, created.Code, "mixed check/prose task fixture: %s", created.Body.String())
			id := taskIDFromBody2305(t, created.Body.Bytes())
			bindMetVerdictJudge(t, h.api, func() []string {
				goal, err := tools.GoalStoreForTasks(h.api.taskStore).GetByOwner(gen.GoalOwnerKindTask, id)
				if err != nil {
					return nil
				}
				var ids []string
				for _, c := range goal.Criteria {
					if c.Kind != task.KindCheck {
						ids = append(ids, c.ID)
					}
				}
				for _, c := range goal.DoD {
					ids = append(ids, c.ID)
				}
				return ids
			})
			advanceTaskToNext(t, h.api, id)
			armLoginTask2305(t, h, id, newCalendarScheduler2305(t, h))
			final := h.awaitTask(t, id)
			if row.destroys {
				require.Equal(t, task.StatusFailed, final.Status, "a destructive check cannot satisfy the Judge")
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, "uncommitted fixture change\n", string(data), "the Judge cannot throw away the change")
				records, err := task.NewEvidenceStore(h.api.homePath, nil).List(id)
				require.NoError(t, err)
				require.NotEmpty(t, records, "the real Judge must have reached the check")
				for _, ev := range records {
					require.Equal(t, destructive, ev.Command)
					require.False(t, ev.TimedOut, "a refusal must not be a timeout")
					require.Contains(t, strings.ToLower(ev.Output), "approv", "the evidence reports a refusal for missing approval")
				}
				h.reg.mu.Lock()
				defer h.reg.mu.Unlock()
				require.Empty(t, h.reg.entries, "the Judge never opened a card")
				return
			}
			if !row.runs {
				require.Equal(t, task.StatusFailed, final.Status)
				require.Equal(t, 0, l11263ModelCalls(worker), "refused check ends task before the first worker step")
				require.Contains(t, final.Result, "Checks run with nobody there to approve them, so its 'bash' tool must be set to Allow, and it is set to Ask.")
				require.NoFileExists(t, path)
				return
			}
			require.Equal(t, task.StatusDone, final.Status, "the real Judge must complete, not spend an attempt without the check: %s", final.Result)
			data, err := os.ReadFile(path)
			require.NoError(t, err, "only the real declared check writes this marker")
			require.Equal(t, "judge-2305\n", string(data))
		})
	}
}

// Only initialise and commit a single synthetic file under the harness's
// temporary workspace. Never initialise or reset the developer's checkout.
func prepareJudgeScratchRepo2305(t *testing.T, workDir string) string {
	t.Helper()
	repo := filepath.Join(workDir, "judge-fixture")
	require.NoError(t, os.Mkdir(repo, 0o700))
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	run := func(args ...string) {
		cmd := exec.CommandContext(t.Context(), git, args...)
		cmd.Dir = repo
		cmd.Env = []string{"HOME=" + repo, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "isolated Judge fixture setup: %s", out)
	}
	run("init", "-q")
	path := filepath.Join(repo, "evidence.txt")
	require.NoError(t, os.WriteFile(path, []byte("committed fixture\n"), 0o600))
	run("add", "evidence.txt")
	run("-c", "user.name=Judge Fixture", "-c", "user.email=judge@example.invalid", "commit", "-qm", "fixture")
	require.NoError(t, os.WriteFile(path, []byte("uncommitted fixture change\n"), 0o600))
	return path
}

func postApprovalFieldTask2305(t *testing.T, h *l11263Harness, fields, criteria string) *httptest.ResponseRecorder {
	t.Helper()
	return postTask(t, h.api, fmt.Sprintf(`{"title":"#2305 task field","agent_id":%q,"workspace_id":%q,"action":"llm","criteria":%s,"dod":%s%s}`,
		l11263Agent, testHarnessWorkspaceMembershipID, criteria, validDoDJSON, fields))
}

func taskIDFromBody2305(t *testing.T, raw []byte) string {
	t.Helper()
	var body gen.Task
	require.NoError(t, json.Unmarshal(raw, &body))
	require.NotEmpty(t, body.Id)
	return body.Id
}

func readTaskField2305(t *testing.T, h *l11263Harness, id string, want bool) {
	t.Helper()
	w := httptest.NewRecorder()
	h.api.HandleTasks(w, httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+id, nil))
	require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
	var wire map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &wire))
	got, present := wire[askTaskField2305]
	if want && !present {
		t.Fatal("BLOCKED: ask_before_approval_steps on stored tasks and Task wire not implemented — required by #2305 §3, §6, S-22")
	}
	if present || want {
		require.Equal(t, want, got, "task readback must use the exact boolean, not null/string/omission for true")
	}
}

func TestTaskField_AskBeforeApprovalSteps(t *testing.T) {
	for _, row := range []struct {
		input string
		want  bool
		code  int
	}{{"", false, http.StatusCreated}, {"true", true, http.StatusCreated}, {"false", false, http.StatusCreated}, {`"true"`, false, http.StatusBadRequest}, {"null", false, http.StatusBadRequest}} {
		t.Run("create="+row.input, func(t *testing.T) {
			h := newL11263Harness(t, true, config.ToolPolicyAsk, nil)
			var fields string
			if row.input != "" {
				fields = fmt.Sprintf(`,%q:%s`, askTaskField2305, row.input)
			}
			w := postApprovalFieldTask2305(t, h, fields, validCriteriaJSON)
			require.Equal(t, row.code, w.Code, "D3 create %s: %s", row.input, w.Body.String())
			if row.code != http.StatusCreated {
				items, err := h.api.taskStore.List(task.Filter{})
				require.NoError(t, err)
				require.Empty(t, items, "invalid field must not create a task")
				return
			}
			id := taskIDFromBody2305(t, w.Body.Bytes())
			readTaskField2305(t, h, id, row.want)
			for _, value := range []string{"true", "", `"true"`, "null", "false"} {
				body, code := `{"title":"a different title"}`, http.StatusOK
				if value != "" {
					body = fmt.Sprintf(`{%q:%s}`, askTaskField2305, value)
				}
				if value == `"true"` || value == "null" {
					code = http.StatusBadRequest
				}
				r := patchTask(t, h.api, id, body)
				require.Equal(t, code, r.Code, "D3 patch %s: %s", body, r.Body.String())
				readTaskField2305(t, h, id, value != "false")
			}
		})
	}
}

func taskCreateArgs2305(assignee string) map[string]any {
	return map[string]any{
		"agent_id": assignee, "title": "Task from the scripted caller", "prompt": "Send the fixture email and report the result.",
		"criteria": []any{map[string]any{"text": "The fixture email was delivered."}},
		"dod":      []any{map[string]any{"text": "Report the outcome honestly."}},
	}
}

// S-52: exercise both real task tools in a real caller turn. A barrier
// feeds the id returned by create_task to run_task, then the same caller
// tries send_email to prove its own Auto Off was not changed.
func TestTaskFromChatWithAutoOff_FollowsItsOwnBox(t *testing.T) {
	for _, row := range []struct{ protection, helper bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		t.Run(fmt.Sprintf("protection=%t/helper=%t", row.protection, row.helper), func(t *testing.T) {
			gate := newL11263Latch()
			startArgs := map[string]any{}
			const runCall = "approval-write" // signal the root after the helper observes run_task's result
			caller := l11263Script(l11263Call("2305-create", "create_task", taskCreateArgs2305(l11263Agent)),
				l11263Call(runCall, "run_task", startArgs))
			caller.steps[1].wait = gate.ch
			worker := l11263Script(taskMailCall2305("2305-task-mail", "Task sends its own mail"), l11263Claim())
			scripts := map[string]*l11263Provider{l11263Agent: worker}
			mailCall := taskMailCall2305("2305-chat-mail", "Chat stays off")
			root := caller
			if row.helper {
				scripts[l11263Leaf] = caller
				root = l11263Script(l11263Delegate(l11263Leaf), mailCall)
				root.steps[1].wait = caller.observed
			} else {
				caller.steps = append(caller.steps, l11263ModelStep{call: mailCall})
			}
			h, mail := taskMailHarness2305(t, row.protection, scripts)
			t.Cleanup(gate.release)
			chat := startChatModel2305(t, h, root, true)
			if row.helper {
				requireToolReceipt2305(t, root, "delegate-"+l11263Leaf)
				h.requireParent(t, l11263DelegateSession(t, root, l11263Leaf), chat)
			}
			created := requireToolReceipt2305(t, caller, "2305-create")
			var reply map[string]any
			require.NoError(t, json.Unmarshal([]byte(created), &reply), "real create_task receipt: %s", created)
			id, _ := reply["task_id"].(string)
			require.NotEmpty(t, id, "create_task must create a real task")
			readTaskField2305(t, h, id, false)
			startArgs["task_id"] = id
			gate.release()
			var started map[string]any
			require.NoError(t, json.Unmarshal([]byte(requireToolReceipt2305(t, caller, runCall)), &started))
			require.Equal(t, h.awaitTaskRunSession(t, id), started["session_id"])
			entry := awaitTaskCard2305(t, h, root, "2305-chat-mail", "send_email")
			h.requireApprovalFrameTargets(t, entry, chat, "the chat's own send still needs a person, unlike the run")
			require.Contains(t, requireToolReceipt2305(t, worker, "2305-task-mail"), `"sent":true`, "the real task's call must already go through")
			require.Equal(t, []email.SendRequest{{To: "recipient@example.invalid", Subject: "Task sends its own mail", Body: "Spec mail fixture."}}, mail.snapshot())
			answerTaskCard2305(t, h, entry.ApprovalID, "deny", http.StatusOK)
			requireUserDenied2305(t, requireToolReceipt2305(t, root, "2305-chat-mail"))
			require.Eventually(t, func() bool {
				current, err := h.api.taskStore.Get(id)
				return err == nil && task.IsTerminal(current.Status)
			}, 20*time.Second, 25*time.Millisecond, "settle the first run without draining the executor")
			h.requireOneApprovalEntryTotal(t)
			p := patchTask(t, h.api, id, `{"ask_before_approval_steps":true}`)
			require.Equal(t, http.StatusOK, p.Code, "the person ticks the box: %s", p.Body.String())
			readTaskField2305(t, h, id, true)
			next := l11263Script(taskMailCall2305("2305-repeat-mail", "Checked task waits"), l11263Claim())
			inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
			require.True(t, ok)
			inst.Provider = next
			require.NoError(t, h.api.taskExecutor.StartOccurrenceRun(t.Context(), id, nil))
			card := awaitTaskCard2305(t, h, next, "2305-repeat-mail", "send_email")
			require.NotEqual(t, entry.ApprovalID, card.ApprovalID)
			require.Len(t, mail.snapshot(), 1, "checking this task holds the next delivery")
			answerTaskCard2305(t, h, card.ApprovalID, "allow_once", http.StatusOK)
			require.Contains(t, requireToolReceipt2305(t, next, "2305-repeat-mail"), `"sent":true`)
			h.awaitTaskAnswered(t, id)
			require.Len(t, mail.snapshot(), 2, "one send per run")
		})
	}
}

// S-19: every card must be in the run chat and both sessions must retain
// the existing persisted Off bit. No from-implementation fallback is used.
func TestTaskField_ApprovalOffPersistsInRunAndHelper(t *testing.T) {
	const mailID = "approval-write" // signal the scripted parent's wait once the helper receipt exists
	child := l11263Script(taskMailCall2305(mailID, "Helper waits"))
	root := l11263Script(taskMailCall2305("2305-root-mail", "Run waits"), l11263Delegate(l11263Leaf), l11263Claim())
	root.steps[2].wait = child.observed
	h, mail := taskMailHarness2305(t, true, map[string]*l11263Provider{l11263Agent: root, l11263Leaf: child})
	id := h.createTask(t, "").Id
	p := patchTask(t, h.api, id, `{"ask_before_approval_steps":true}`)
	require.Equal(t, http.StatusOK, p.Code, "%s", p.Body.String())
	readTaskField2305(t, h, id, true)
	require.NoError(t, h.api.taskExecutor.ExecuteTask(context.Background(), id, nil))
	chat := h.awaitTaskRunSession(t, id)
	first := awaitTaskCard2305(t, h, root, "2305-root-mail", "send_email")
	meta, err := h.api.agentLoop.GetSessionStore().GetMeta(chat)
	require.NoError(t, err)
	require.True(t, meta.AutoApproveOff, "S-19: run Off choice is stored before the first question")
	h.requireApprovalFrameTargets(t, first, chat, "root question in the run chat")
	require.Empty(t, mail.snapshot())
	answerTaskCard2305(t, h, first.ApprovalID, "allow_once", http.StatusOK)
	second := awaitTaskCard2305(t, h, child, mailID, "send_email")
	require.NotEqual(t, first.ApprovalID, second.ApprovalID)
	h.requireParent(t, second.SessionID, chat)
	h.requireApprovalFrameTargets(t, second, chat, "helper question is also in the run chat")
	helper, err := h.api.agentLoop.GetSessionStore().GetMeta(second.SessionID)
	require.NoError(t, err)
	require.True(t, helper.AutoApproveOff, "S-19: inherited Off survives teardown and restart only if stored")
	require.Equal(t, []email.SendRequest{{To: "recipient@example.invalid", Subject: "Run waits", Body: "Spec mail fixture."}}, mail.snapshot())
	answerTaskCard2305(t, h, second.ApprovalID, "allow_once", http.StatusOK)
	require.Contains(t, requireToolReceipt2305(t, child, mailID), `"sent":true`)
	h.awaitTaskAnswered(t, id)
	require.Len(t, mail.snapshot(), 2)
}

func TestTaskRun_CheckboxOffLivesThroughHelperOfHelper(t *testing.T) {
	gate := newL11263Latch()
	leaf := l11263Script(taskMailCall2305("approval-write", "Grandchild sent"))
	middle := l11263Script(taskMailCall2305("2305-middle-mail", "Child sent"), l11263Delegate(l11263Leaf))
	middle.finalGate = leaf.observed
	leaf.steps[0].wait = gate.ch
	root := l11263Script(l11263Delegate(l11263Middle), l11263Claim())
	root.steps[1].wait = leaf.observed
	h, mail := taskMailHarness2305(t, false, map[string]*l11263Provider{l11263Agent: root, l11263Middle: middle, l11263Leaf: leaf})
	t.Cleanup(gate.release)
	id := startTaskWait2305(t, h, "scheduled")
	chat := h.awaitTaskRunSession(t, id)
	requireToolReceipt2305(t, root, "delegate-"+l11263Middle)
	mid := l11263DelegateSession(t, root, l11263Middle)
	h.requireParent(t, mid, chat)
	require.Contains(t, requireToolReceipt2305(t, middle, "2305-middle-mail"), `"sent":true`)
	requireToolReceipt2305(t, middle, "delegate-"+l11263Leaf)
	grandchild := l11263DelegateSession(t, middle, l11263Leaf)
	h.requireParent(t, grandchild, mid)
	h.api.agentLoop.CloseSession(mid, "idle")
	gate.release()
	require.Contains(t, requireToolReceipt2305(t, leaf, "approval-write"), `"sent":true`)
	h.awaitTask(t, id)
	require.Equal(t, []email.SendRequest{
		{To: "recipient@example.invalid", Subject: "Child sent", Body: "Spec mail fixture."},
		{To: "recipient@example.invalid", Subject: "Grandchild sent", Body: "Spec mail fixture."},
	}, mail.snapshot())
	requireRunAutoModifier2305(t, h, chat, true)
}

// S-22: a newly-created task inherits On; starting an existing record must
// not rewrite its field or borrow the parent's effective approval setting.
func TestTaskField_CheckedRunInheritsOnlyToNewTask(t *testing.T) {
	const newCall, runCall = "2305-new-from-on", "2305-existing-from-on"
	newArgs := taskCreateArgs2305(l11263Leaf)
	newArgs[askTaskField2305] = false
	startArgs := map[string]any{}
	child := l11263Script(taskMailCall2305("approval-write", "Existing unchecked task"), l11263Claim())
	parent := l11263Script(l11263Call(newCall, "create_task", newArgs), l11263Call(runCall, "run_task", startArgs), l11263Claim())
	parent.steps[2].wait = child.observed
	h, mail := taskMailHarness2305(t, true, map[string]*l11263Provider{l11263Agent: parent, l11263Leaf: child})
	existing := h.createTask(t, "").Id
	p := patchTask(t, h.api, existing, fmt.Sprintf(`{"agent_id":%q,"ask_before_approval_steps":false}`, l11263Leaf))
	require.Equal(t, http.StatusOK, p.Code, "prepare the existing task: %s", p.Body.String())
	startArgs["task_id"] = existing
	root := h.createTask(t, "").Id
	p = patchTask(t, h.api, root, `{"ask_before_approval_steps":true}`)
	require.Equal(t, http.StatusOK, p.Code, "prepare the checked parent: %s", p.Body.String())
	readTaskField2305(t, h, root, true)
	require.NoError(t, h.api.taskExecutor.ExecuteTask(t.Context(), root, nil))
	created := requireToolReceipt2305(t, parent, newCall)
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(created), &payload), "real create_task response: %s", created)
	id, _ := payload["task_id"].(string)
	require.NotEmpty(t, id)
	require.NotEqual(t, existing, id)
	readTaskField2305(t, h, id, true)
	require.Equal(t, true, payload[askTaskField2305], "explicit false cannot override the inherited On")
	require.Equal(t, inheritedApprovalNote2305, payload["note"], "the answer explains the inherited field")
	require.NotEmpty(t, requireToolReceipt2305(t, parent, runCall))
	require.Contains(t, requireToolReceipt2305(t, child, "approval-write"), `"sent":true`, "the existing unchecked task executes without asking")
	readTaskField2305(t, h, existing, false)
	h.awaitTask(t, root)
	require.Equal(t, []email.SendRequest{{To: "recipient@example.invalid", Subject: "Existing unchecked task", Body: "Spec mail fixture."}}, mail.snapshot())
}

func TestTaskField_OmittedFieldCreatesCheckedTaskThatWaits(t *testing.T) {
	const createID, mailID = "2305-create-omitted", "2305-inherited-email"
	parent := l11263Script(l11263Call(createID, "create_task", taskCreateArgs2305(l11263Leaf)), l11263Claim())
	child := l11263Script(taskMailCall2305(mailID, "Inherited setting"), l11263Claim())
	h, mail := taskMailHarness2305(t, true, map[string]*l11263Provider{l11263Agent: parent, l11263Leaf: child})
	root := checkedRecoveryTask2305(t, h)
	h.startBoard(t, gen.Task{Id: root})
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(requireToolReceipt2305(t, parent, createID)), &payload))
	id, _ := payload["task_id"].(string)
	require.NotEmpty(t, id)
	require.NotEqual(t, root, id)
	require.Equal(t, true, payload[askTaskField2305])
	require.Equal(t, inheritedApprovalNote2305, payload["note"])
	readTaskField2305(t, h, id, true)
	h.startBoard(t, gen.Task{Id: id})
	chat := h.awaitTaskRunSession(t, id)
	entry := awaitTaskCard2305(t, h, child, mailID, "send_email")
	h.requireApprovalFrameTargets(t, entry, chat, "the newly created checked task waits in its own run")
	require.Empty(t, mail.snapshot(), "no email before approval")
	answerTaskCard2305(t, h, entry.ApprovalID, "allow_once", http.StatusOK)
	h.awaitTaskAnswered(t, id)
	require.Equal(t, []email.SendRequest{{To: "recipient@example.invalid", Subject: "Inherited setting", Body: "Spec mail fixture."}}, mail.snapshot())
}
