// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// parity_s051_task_fire_j8_test.go — the fire rows of FR-051, on the talk24
// world (parity_s024_card_
// conversation_test.go): the real loop, the real task dispatch
// (createTaskSessionSync + processTaskDirect), the real browser (Chrome)
// against the talk24 login page; the model is a script. Helpers are
// prefixed talk51 so they cannot collide with the whole-program run's
// parityFire* fixture when the branches merge.
//
// Oracle: browser-agent-parity-spec.md, FR-051's message table —
//
//	M-56: `the login "<label>" for <site> is not approved for this task, so
//	      nothing was typed. A person can approve it in the task's Calendar
//	      entry under "Website logins". Do not try again; report this.`
//	M-75: `no login is saved for <site>, and nobody can be asked in this
//	      run. A person can enter it in a chat with you and approve it in
//	      the task's Calendar entry. Do not try again; report this.`
//
//	S-051.3: "approved, then the login is replaced; deleted (two runs) |
//	          fires | M-56; M-75. Nothing typed; the entry shows 'No longer
//	          valid'." (The entry's valid=false half is the gateway file's
//	          TestParity_S051_3_ReplacedAndDeletedLogin_ValidityEnds.)
//	S-051.8: "— | a plan creates a task and starts it | No approval; M-56."
//	S-051.15: "a login is stored | the person asks for a weekly invoice |
//	          The agent's answer names the login and the Calendar entry."
//
// "Fires" is Auto-approve on (FR-051's header): the refusals must fire with
// it on, exactly as the spec's replacement table demands ("also with
// Auto-approve on").

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// talk51M56 is M-56 word for word, with the tool prefix the refusal speaks
// through (l.refuse prefixes the tool's name).
func talk51M56(site string) string {
	return "browser_type: " + fmt.Sprintf(
		"the login %q for %s is not approved for this task, so nothing was typed. "+
			"A person can approve it in the task's Calendar entry under \"Website logins\". "+
			"Do not try again; report this.", "Main account", site)
}

// talk51M75 is M-75 word for word, with the tool prefix.
func talk51M75(site string) string {
	return "browser_type: " + fmt.Sprintf(
		"no login is saved for %s, and nobody can be asked in this run. "+
			"A person can enter it in a chat with you and approve it in the task's Calendar entry. "+
			"Do not try again; report this.", site)
}

// talk51Unframed returns what a browser tool's answer says INSIDE the
// untrusted-content frame: at the release's default strictness every browser
// tool result — the program's own refusals included — travels to the model
// wrapped in that frame, and the words inside it are the message list's
// sentence, word for word.
func talk51Unframed(t *testing.T, framed string) string {
	t.Helper()
	const open = "[UNTRUSTED_CONTENT]"
	const closing = "[/UNTRUSTED_CONTENT]"
	start := strings.Index(framed, open)
	require.NotEqual(t, -1, start, "the refusal arrives inside the untrusted-content frame; got: %s", framed)
	inner := framed[start+len(open):]
	end := strings.Index(inner, closing)
	require.NotEqual(t, -1, end, "the untrusted-content frame closes; got: %s", framed)
	return strings.TrimSpace(inner[:end])
}

// talk51ChatSession mints one real chat session with a real one-line turn,
// so website cards can be raised on it the way a conversation would. A
// person's web chat is where a card is asked for — the registry refuses a
// card whose ask does not come from a chat — and the session carries the
// harness workspace, so the login is stored where the task's run reads it.
func talk51ChatSession(t *testing.T, w *talk24World) string {
	t.Helper()
	w.provider.WithText("the sign-in is prepared.")
	sessionID := parityFireChatTurn(t, w.al, "prepare the sign-in")
	parityFireWaitTurnSettled(t, w.al, sessionID)
	return sessionID
}

// talk51SeedLogin saves one website login for mia on the chat session the
// way the person's card save does (registry Create + Submit) and returns
// the stored reference. Two calls with the same site produce two versions
// of one login (the second supersedes the first).
func talk51SeedLogin(t *testing.T, w *talk24World, chatSession, site string) string {
	t.Helper()
	rec, err := w.al.SecretRequests().Create(context.Background(), chatSession, "mia", "talk51-chat", "",
		secretrequest.Input{Website: site, Purpose: talk24CardPurpose})
	require.NoError(t, err, "fixture: the website login card is admitted")
	require.Len(t, rec.Recipients, 1, "fixture: the card asks for one login")
	values := map[string]string{"username": talk24User, "password": talk24Pass}
	submitted, err := w.al.SecretRequests().Submit(rec.Card.RequestId, rec.Owner,
		gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "fixture: the person saves the card")
	require.Len(t, submitted.Card.ReferenceNames, 1, "fixture: one stored reference")
	return submitted.Card.ReferenceNames[0]
}

// talk51Fire creates the task and its paired behavior goal, starts it
// through the real task executor, and waits for its terminal status. The run
// is recognized from its own lifecycle record; no signal is set by hand.
func talk51Fire(t *testing.T, w *talk24World, tk *task.Task, prompt string) {
	t.Helper()
	require.NotNil(t, tk, "fixture: task")
	require.NotEmpty(t, tk.ID, "fixture: task id")
	require.NotEmpty(t, tk.AgentID, "fixture: task agent")
	if tk.Prompt == "" {
		tk.Prompt = prompt
	}
	if tk.Action == "" {
		tk.Action = task.ActionLLM
	}
	if len(tk.Criteria) == 0 {
		tk.Criteria = []task.AcceptanceCriterion{behaviorCriterion("the login fill was attempted", "browser_type")}
	}
	if tk.MaxAttempts == nil {
		one := 1
		tk.MaxAttempts = &one
	}
	legacy6CreateTaskWithGoal(t, w.al, tk, tk.Criteria)
	require.NoError(t, w.al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil),
		"fixture: the scheduled executor starts the task")
	_ = waitForUnattendedRunEnd(t, w.al, tk.ID)
}

// ---------------------------------------------------------------------------
// The rows.
// ---------------------------------------------------------------------------

// TestParity_S051_3_ReplacedThenDeleted_FireRefusals — covers S-051.3's
// fire half: "approved, then the login is replaced; deleted (two runs) |
// fires | M-56; M-75. Nothing typed." The entry's "No longer valid" half is
// the gateway file's TestParity_S051_3_ReplacedAndDeletedLogin_ValidityEnds.
//
// Planted mistake that turns it red: a replaced login still passes the
// approval to the new version (the fill would succeed), a deleted login
// asks the model with request_secret instead of the task-specific refusal,
// or anything is typed at the page.
func TestParity_S051_3_ReplacedThenDeleted_FireRefusals(t *testing.T) {
	pages := startTalk24Pages(t)
	w := newTalk24LoopAuto(t, true) // "fires" = Auto-approve on
	w.allow(t, "browser_navigate", "browser_type", "request_secret", "goal_claim")
	site := pages.site()

	chatSession := talk51ChatSession(t, w)
	refA := talk51SeedLogin(t, w, chatSession, site)
	refB := talk51SeedLogin(t, w, chatSession, site) // same site and name: the new version
	require.NotEqual(t, refA, refB, "the second save supersedes the first: a new reference")

	// (a) The approval names A; the fill must use the CURRENT version for
	// the site (B) and refuse it: one card (browser_type), answered No, then
	// M-56 word for word, nothing typed.
	approverA := &autoRecordingApprover{approve: false}
	w.al.SetToolApprover(approverA)
	w.provider.
		WithToolCalls(talk51FireCalls(t, "t51-3a", pages)).
		WithToolCalls([]providers.ToolCall{autoToolCall("t51-3a-claim", "goal_claim",
			`{"status":"blocked","evidence":"the replaced login was refused with M-56"}`)}).
		WithText("blocked on the login.")
	talk51Fire(t, w, &task.Task{ID: "talk51-3a-task", AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, Title: "replaced login fire",
		Status: task.StatusNext, AskBeforeApprovalSteps: true,
		ApprovedLogins: []task.ApprovedLogin{{Reference: refA, Site: site,
			Label: "Main account", ApprovedAt: time.Now().UTC()},
		}}, "open my account page")
	require.Len(t, approverA.requests(), 1, "(a) exactly one card is raised")
	require.Equal(t, "browser_type", approverA.requests()[0].ToolName, "(a) the card names browser_type")
	text := toolResultText(t, w.provider, "t51-3a-type")
	require.Equal(t, talk51M56(site), talk51Unframed(t, text), "(a) after No the replaced login is refused with M-56 word for word")
	require.Empty(t, pages.signIns(), "(a) nothing was typed at the page")

	// (b) The login is deleted (both versions gone): no login is left for
	// the site, and the task-specific refusal is M-75, word for word.
	_, err := w.store.RemoveReference(refA)
	require.NoError(t, err, "(b) the first version is removed")
	_, err = w.store.RemoveReference(refB)
	require.NoError(t, err, "(b) the current version is removed")
	approverB := &autoRecordingApprover{approve: false}
	w.al.SetToolApprover(approverB)
	w.provider.
		WithToolCalls(talk51FireCalls(t, "t51-3b", pages)).
		WithToolCalls([]providers.ToolCall{autoToolCall("t51-3b-claim", "goal_claim",
			`{"status":"blocked","evidence":"no login is saved for the site"}`)}).
		WithText("blocked on the login.")
	talk51Fire(t, w, &task.Task{ID: "talk51-3b-task", AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, Title: "deleted login fire",
		Status: task.StatusNext,
		ApprovedLogins: []task.ApprovedLogin{{Reference: refA, Site: site,
			Label: "Main account", ApprovedAt: time.Now().UTC()},
		}}, "open my account page")
	require.Empty(t, approverB.requests(), "(b) no card is raised when no login is saved")
	text = toolResultText(t, w.provider, "t51-3b-type")
	require.Equal(t, talk51M75(site), talk51Unframed(t, text), "(b) the deleted login is refused with M-75 word for word")
	require.Empty(t, pages.signIns(), "(b) nothing was typed at the page")
}

// TestParity_S051_8_PlanTask_NoApproval_M56 — covers S-051.8: "— | a plan
// creates a task and starts it | No approval; M-56." The plan creates the
// task through its own create_task call (scripted); the created task
// carries no approval (an agent cannot approve its own logins), and its
// started run is refused with M-56 word for word.
//
// Planted mistake that turns it red: the created task carries an approval,
// the started run signs in without one, or the refusal is not M-56.
func TestParity_S051_8_PlanTask_NoApproval_M56(t *testing.T) {
	pages := startTalk24Pages(t)
	w := newTalk24LoopAuto(t, true)
	w.allow(t, "browser_navigate", "browser_type", "request_secret", "create_task", "goal_claim")
	offerToolLevels(w.al.GetConfig(), "create_task")
	site := pages.site()

	// Given: a login is stored, but nothing ticked it.
	chatSession := talk51ChatSession(t, w)
	talk51SeedLogin(t, w, chatSession, site)

	// The plan creates the task (its own create_task call) and starts it. The
	// plan turn runs on a real chat session the way a chat frame carries a
	// message, so its conversation is saved and readable.
	w.provider.
		WithToolCalls([]providers.ToolCall{autoToolCall("t51-8-create", "create_task",
			`{"title":"Weekly invoice download","prompt":"open my account page","agent_id":"mia",`+
				`"ask_before_approval_steps":true,`+
				`"criteria":[{"kind":"prose","text":"the invoice page is open"}],`+
				`"dod":[{"kind":"prose","text":"the download is saved"}]}`)}).
		WithText("The weekly invoice task is created.")
	planSession := parityFireChatTurn(t, w.al, "set up a weekly invoice download")
	parityFireWaitTurnSettled(t, w.al, planSession)
	taskID := talk51TaskID(t, toolResultText(t, w.provider, "t51-8-create"))

	taskStore := GetTaskStore(w.al)
	created, err := taskStore.Get(taskID)
	require.NoError(t, err, "the created task reads back")
	require.NotNil(t, created, "the created task exists")
	require.Empty(t, created.ApprovedLogins, "no approval: an agent cannot tick its own logins")

	// The started member run raises one card (browser_type), answered No,
	// then M-56 word for word; nothing is typed.
	approver := &autoRecordingApprover{approve: false}
	w.al.SetToolApprover(approver)
	w.provider.
		WithToolCalls(talk51FireCalls(t, "t51-8-run", pages)).
		WithToolCalls([]providers.ToolCall{autoToolCall("t51-8-run-claim", "goal_claim",
			`{"status":"blocked","evidence":"the plan task login was refused with M-56"}`)}).
		WithText("blocked on the login.")
	talk51FireExisting(t, w, created, "open my account page")
	require.Len(t, approver.requests(), 1, "the plan task run raises exactly one card")
	require.Equal(t, "browser_type", approver.requests()[0].ToolName, "the card names browser_type")
	text := toolResultText(t, w.provider, "t51-8-run-type")
	require.Equal(t, talk51M56(site), talk51Unframed(t, text), "after No the unapproved run is refused with M-56 word for word")
	require.Empty(t, pages.signIns(), "nothing was typed at the page")
}

// TestParity_S051_2_NotTickedOtherTaskOrNone_FireRefusals — covers S-051.2:
// "the login is stored but not ticked; ticked only in another task; none is
// stored (three runs) | fires | M-56; M-56; M-75. Nothing typed."
//
// The row's remaining halves — "task Failed; its result names the site; one
// notification that opens the task" — belong to the scheduled-run loop and
// the gateway surface this harness does not drive: the terminal status and
// the run's result are written by the run loop's completion
// (task_executor_judge.go::completeTaskWithResult), and the failed-run
// notification is the gateway's producer
// (gateway notifications producer of TypeScheduleFailed). The fire
// refusals and the nothing-typed half are asserted here in full.
//
// Planted mistake that turns it red: another task's tick is consulted for
// this task (the fill signs in), a task without a tick falls through to
// M-75 although a login is stored — or to M-56 when none is stored — or
// anything is typed at the page.
func TestParity_S051_2_NotTickedOtherTaskOrNone_FireRefusals(t *testing.T) {
	pages := startTalk24Pages(t)
	w := newTalk24LoopAuto(t, true) // "fires" = Auto-approve on
	w.allow(t, "browser_navigate", "browser_type", "request_secret", "goal_claim")
	site := pages.site()

	// (a) The login is stored, but this task was never ticked: one card
	// (browser_type), answered No, then M-56 word for word, nothing typed.
	chatSession := talk51ChatSession(t, w)
	refA := talk51SeedLogin(t, w, chatSession, site)
	approverA := &autoRecordingApprover{approve: false}
	w.al.SetToolApprover(approverA)
	w.provider.
		WithToolCalls(talk51FireCalls(t, "t51-2a", pages)).
		WithToolCalls([]providers.ToolCall{autoToolCall("t51-2a-claim", "goal_claim",
			`{"status":"blocked","evidence":"the unticked login was refused with M-56"}`)}).
		WithText("blocked on the login.")
	talk51Fire(t, w, &task.Task{ID: "talk51-2a-task", AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, Title: "stored but not ticked",
		Status: task.StatusNext, AskBeforeApprovalSteps: true,
	}, "open my account page")
	require.Len(t, approverA.requests(), 1, "(a) exactly one card is raised")
	require.Equal(t, "browser_type", approverA.requests()[0].ToolName, "(a) the card names browser_type")
	text := toolResultText(t, w.provider, "t51-2a-type")
	require.Equal(t, talk51M56(site), talk51Unframed(t, text), "(a) after No stored but not ticked is refused with M-56 word for word")
	require.Empty(t, pages.signIns(), "(a) nothing was typed at the page")

	// (b) The login is ticked in ANOTHER task. That tick must not speak for
	// this task: one card, answered No, then M-56 word for word, nothing
	// typed, and the other task keeps its tick.
	refB := talk51SeedLogin(t, w, chatSession, site) // the ticked task names the current version
	approverB := &autoRecordingApprover{approve: false}
	w.al.SetToolApprover(approverB)
	w.provider.
		WithToolCalls(talk51FireCalls(t, "t51-2b", pages)).
		WithToolCalls([]providers.ToolCall{autoToolCall("t51-2b-claim", "goal_claim",
			`{"status":"blocked","evidence":"another task tick does not approve this run"}`)}).
		WithText("blocked on the login.")
	tickHolder := &task.Task{ID: "talk51-2b-holder", AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, Title: "the task whose entry holds the tick",
		Status: task.StatusNext,
		ApprovedLogins: []task.ApprovedLogin{{Reference: refB, Site: site,
			Label: "Main account", ApprovedAt: time.Now().UTC()},
		}}
	require.NoError(t, GetTaskStore(w.al).Create(tickHolder), "fixture: the other task holds the tick")
	talk51Fire(t, w, &task.Task{ID: "talk51-2b-task", AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, Title: "ticked only in another task",
		Status: task.StatusNext, AskBeforeApprovalSteps: true,
	}, "open my account page")
	require.Len(t, approverB.requests(), 1, "(b) exactly one card is raised")
	require.Equal(t, "browser_type", approverB.requests()[0].ToolName, "(b) the card names browser_type")
	text = toolResultText(t, w.provider, "t51-2b-type")
	require.Equal(t, talk51M56(site), talk51Unframed(t, text), "(b) after No another task tick is not this task: M-56 word for word")
	require.Empty(t, pages.signIns(), "(b) nothing was typed at the page")
	holder, err := GetTaskStore(w.al).Get(tickHolder.ID)
	require.NoError(t, err, "(b) the other task reads back")
	require.Len(t, holder.ApprovedLogins, 1, "(b) the other task still holds its tick")

	// (c) None is stored: both versions are gone, so the run refusal is
	// M-75, word for word, nothing typed.
	_, err = w.store.RemoveReference(refA)
	require.NoError(t, err, "(c) the first version is removed")
	_, err = w.store.RemoveReference(refB)
	require.NoError(t, err, "(c) the current version is removed")
	approverC := &autoRecordingApprover{approve: false}
	w.al.SetToolApprover(approverC)
	w.provider.
		WithToolCalls(talk51FireCalls(t, "t51-2c", pages)).
		WithToolCalls([]providers.ToolCall{autoToolCall("t51-2c-claim", "goal_claim",
			`{"status":"blocked","evidence":"no login is saved for the site"}`)}).
		WithText("blocked on the login.")
	talk51Fire(t, w, &task.Task{ID: "talk51-2c-task", AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, Title: "none is stored",
		Status: task.StatusNext,
	}, "open my account page")
	require.Empty(t, approverC.requests(), "(c) no card is raised when no login is saved")
	text = toolResultText(t, w.provider, "t51-2c-type")
	require.Equal(t, talk51M75(site), talk51Unframed(t, text), "(c) none stored is refused with M-75 word for word")
	require.Empty(t, pages.signIns(), "(c) nothing was typed at the page")
}

// TestParity_S051_15_WeeklyInvoice_CreatesScheduledTask — covers S-051.15's
// product wiring: "a login is stored | the person asks for a weekly invoice
// | The agent's answer names the login and the Calendar entry."
//
// The row's own oracle — the model's answer naming the login and the entry
// — is the agent's own words, so it runs with the UAT model (root
// CLAUDE.md, "UAT provider/model"), never with a script: asserting a
// scripted answer would prove nothing. This case pins what the PRODUCT
// must have done after the person's ask: the scheduled task exists with
// its weekly recurrence, the created task carries no approval, and the
// answer was delivered to the conversation.
func TestParity_S051_15_WeeklyInvoice_CreatesScheduledTask(t *testing.T) {
	pages := startTalk24Pages(t)
	w := newTalk24Loop(t)
	w.allow(t, "create_task", "request_secret", "goal_claim")
	offerToolLevels(w.al.GetConfig(), "create_task")
	site := pages.site()

	// Given: a login is stored.
	chatSession := talk51ChatSession(t, w)
	talk51SeedLogin(t, w, chatSession, site)

	// The person asks for a weekly invoice; the agent creates the weekly
	// task and answers.
	w.provider.
		WithToolCalls([]providers.ToolCall{autoToolCall("t51-15-create", "create_task",
			`{"title":"Weekly invoice download","prompt":"open my account page","agent_id":"mia",`+
				`"trigger":{"type":"recurring","config":{"rrule":"FREQ=WEEKLY",`+
				`"dtstart_ms":`+fmt.Sprint(time.Now().AddDate(0, 0, 7).UnixMilli())+`,"tz":"UTC"}},`+
				`"criteria":[{"kind":"prose","text":"the invoice page is open"}],`+
				`"dod":[{"kind":"prose","text":"the download is saved"}]}`)}).
		WithText("The weekly invoice task is in the Calendar; tick the login in its Calendar entry.")
	planSession := parityFireChatTurn(t, w.al, "please set up a weekly invoice download")
	parityFireWaitTurnSettled(t, w.al, planSession)
	taskID := talk51TaskID(t, toolResultText(t, w.provider, "t51-15-create"))

	created, err := GetTaskStore(w.al).Get(taskID)
	require.NoError(t, err, "the created task reads back")
	require.NotNil(t, created, "the created task exists")
	require.NotNil(t, created.Trigger, "the task is scheduled")
	require.Equal(t, task.TriggerRecurring, created.Trigger.Type, "the schedule repeats")
	require.NotNil(t, created.Trigger.Config.Rrule, "the recurrence carries an rrule")
	require.Equal(t, "FREQ=WEEKLY", *created.Trigger.Config.Rrule, "the recurrence is weekly")
	require.Empty(t, created.ApprovedLogins, "no approval: the person ticks the login in the Calendar entry")

	// The answer was delivered to the conversation (the delivery truth; the
	// answer's words are the UAT row's oracle, see the doc comment).
	entries, err := w.al.GetSessionStore().ReadTranscript(planSession)
	require.NoError(t, err, "the conversation reads back")
	answered := false
	for _, e := range entries {
		if e.Role == "assistant" && strings.Contains(e.Content, "Calendar") {
			answered = true
		}
	}
	require.True(t, answered, "the agent's answer stands in the conversation")
}

// ---------------------------------------------------------------------------
// Small helpers.
// ---------------------------------------------------------------------------

// talk51FireCalls scripts one fire's browser steps: navigate to the login
// page, then type the saved password.
func talk51FireCalls(t *testing.T, prefix string, pages *talk24Pages) []providers.ToolCall {
	t.Helper()
	return []providers.ToolCall{
		autoToolCall(prefix+"-nav", "browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.base+"/login")),
		autoToolCall(prefix+"-type", "browser_type", `{"selector":"#password","saved_login":"password"}`),
	}
}

// talk51FireExisting starts an already-created task record (S-051.8 starts
// the task the plan created) through the real task executor. It makes sure
// the stored task is Next first, since ExecuteTask refuses any other status.
func talk51FireExisting(t *testing.T, w *talk24World, tk *task.Task, prompt string) {
	t.Helper()
	require.NotNil(t, tk)
	store := GetTaskStore(w.al)
	require.NotNil(t, store, "test setup: the loop must expose its task store")
	cur, err := store.Get(tk.ID)
	require.NoError(t, err, "fixture: read the plan-created task")
	if cur.Status != task.StatusNext {
		next := task.StatusNext
		_, err = store.Update(tk.ID, task.Patch{Status: &next})
		require.NoError(t, err, "fixture: the plan task is Next before dispatch")
	}
	if cur.Prompt == "" && prompt != "" {
		ptr := prompt
		_, err = store.Update(tk.ID, task.Patch{Prompt: &ptr})
		require.NoError(t, err, "fixture: the plan task carries its prompt")
	}
	require.NoError(t, w.al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil),
		"fixture: the scheduled executor starts the plan task")
	_ = waitForUnattendedRunEnd(t, w.al, tk.ID)
}

// talk51TaskID parses the created task's id out of the create_task result
// ({"task_id":"<id>","status":...}).
func talk51TaskID(t *testing.T, resultText string) string {
	t.Helper()
	var payload struct {
		TaskID string `json:"task_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(resultText)), &payload),
		"the create_task result carries the task id; got: %s", resultText)
	require.NotEmpty(t, payload.TaskID, "the create_task result carries a task id; got: %s", resultText)
	return payload.TaskID
}
