package agent

// parity_s051_login_fire_test.go — the fired-run half of FR-051's rows
// (S-051.1, S-051.13, S-051.14, S-051.19, S-051.20), whole program in pkg/agent:
// the real loop, the real browser (Chrome), the real page server, the real
// card store, the real task dispatch, the real delegation; the model is a
// script (parity_login_fire_fixture_test.go).
//
// Oracle: browser-agent-parity-spec.md —
//
//	S-051.1:  "a person ticked the login in the Calendar entry | fires |
//	          Signs in, task Done; no question anywhere."
//	S-051.13: "not approved, but this browser is still signed in | the
//	          schedule starts the run | Does its work without typing a login."
//	S-051.14: "approved; the task runs, login not yet typed | the person
//	          takes the tick away | The fill is refused with M-56."
//	S-051.19: "approved; the task's agent starts a helper | fires; the
//	          helper types saved_login: password | M-76, nothing typed."
//	S-051.20: "approved; the task's agent starts a helper | fires; the
//	          helper reports back; then the task's own agent types
//	          saved_login: password | Typed."
//
// FR-051's table and M-56/M-76 carry the exact texts. The gate that decides
// is pkg/tools/task_logins.go::LoginUseForRun — the one place the spec gives
// the decision (its own unit rows are pkg/tools/task_logins_test.go); these
// rows prove the decision fires on the REAL run paths. The already-written
// halves this file completes: the tool half of S-051.14 (M-56 word for word,
// parity_s023_local_s024_mask_j7_test.go) and S-051.19's tool half.
//
// Per-row password check: every row sweeps the conversation, the requests to
// the model, the program log and the audit log for the pages' password, and
// every leak assertion withholds the haystack (the sweep can never print the
// value into the test log).

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// parityFireSite is the website a main-site page belongs to: scheme, host and
// port exactly (FR-024: "`https://shop.example` does not match … port").
func parityFireSite(pages *browserpages.Server) string {
	return strings.TrimSuffix(pages.MainURL("/login"), "/login")
}

// ---------------------------------------------------------------------------
// S-051.1 — happy: the person ticked the login in the Calendar entry; the
// run fires; it signs in, the task ends Done, and no question appears
// anywhere.
//
// Planted mistake that turns it red: the fill is refused although the task
// carries the approval (M-56/M-75), a question is asked anyway, the typed
// values never reach the page, or the task does not end Done.
// ---------------------------------------------------------------------------

func TestParity_S051_1_ApprovedLoginFires_SignsIn_TaskDone_NoQuestion(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true) // Auto-approve on — part of S-051's "fires"
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click", "browser_get_text", "browser_wait", "goal_claim")
	approver := &autoRecordingApprover{approve: true}
	w.al.SetToolApprover(approver)
	readAudit := parityS022Audit(t, w.al)
	site := parityFireSite(pages)

	const taskID = "s051-1-task"
	w.taskWithGoal(t, taskID,
		[]task.AcceptanceCriterion{behaviorCriterion("the run signed in on the website", "browser_click")},
		[]task.AcceptanceCriterion{behaviorCriterion("the run read the signed-in page", "browser_get_text")})
	ref := w.cardLogin(t, site)
	w.approveLogin(t, taskID, ref, site)

	// The fired run's script: open the login page, fill both fields from the
	// saved login, sign in, read the account page.
	sessionID := w.startTask(t, taskID)
	w.provider.setScript(sessionID, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-1-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-1-fill", "browser_type",
			`{"fields":[{"selector":"#username","saved_login":"username"},{"selector":"#password","saved_login":"password"}]}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-1-send", "browser_click",
			`{"selector":"#signin"}`)}},
		{ToolCalls: []providers.ToolCall{
			autoToolCall("s051-1-account", "browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL("/account"))),
			autoToolCall("s051-1-wait", "browser_wait", `{"text":"Hello Mia","timeout_ms":5000}`),
			autoToolCall("s051-1-read", "browser_get_text", `{"selector":"#greeting"}`),
		}},
		// The fired run claims the work done, the only way a task's goal is
		// adjudicated (ADR-084 D12); the judge checks the behavior criteria
		// against this run's own tool-call log.
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-1-claim", "goal_claim",
			`{"status":"met","evidence":"the account page greeting was read on the signed-in browser"}`)}},
		{Content: "Signed in; the account page says Hello Mia.", FinishReason: "stop"},
	})

	require.Eventually(t, func() bool { return w.provider.resultForCall(sessionID, "s051-1-read") != "" },
		30*time.Second, 50*time.Millisecond, "the executor run read the account page")

	// The fill says "filled", never the value (FR-024 flow table step 4).
	fill := w.provider.resultForCall(sessionID, "s051-1-fill")
	require.Contains(t, fill, "filled", "the fill's result says \"filled\" (FR-024 step 4); got: %s", fill)

	// The work is done: the account page shows the greeting (S-051.1 "signs in").
	read := w.provider.resultForCall(sessionID, "s051-1-read")
	require.Contains(t, read, "Hello Mia", "the fired run read the account page; got: %s", read)

	// The page server counted exactly one sign-in, accepted, with the stored
	// user name and the stored password (the values are withheld on failure).
	signIns := pages.Of("login")
	require.Len(t, signIns, 1, "exactly one sign-in reached the page server; got %d", len(signIns))
	ok, _ := signIns[0].Det["ok"].(bool)
	require.True(t, ok, "the sign-in was accepted")
	user, _ := signIns[0].Det["username"].(string)
	require.Equal(t, browserpages.LoginUser, user, "the stored user name was typed")
	got, _ := signIns[0].Det["password"].(string)
	require.True(t, got == browserpages.LoginPassword, "the stored password was typed (value withheld)")

	// No question anywhere: the approver was never consulted ...
	require.Empty(t, approver.requests(), "an approved login in an unattended run asks nobody (S-051.1)")
	// ... and no refusal text of FR-051 reached the model.
	for _, id := range []string{"s051-1-open", "s051-1-fill", "s051-1-send", "s051-1-account", "s051-1-wait", "s051-1-read"} {
		text := w.provider.resultForCall(sessionID, id)
		require.NotContains(t, text, "is not approved for this task", "%s: no M-56 (S-051.1); got: %s", id, text)
		require.NotContains(t, text, "no login is saved for", "%s: no M-75 (S-051.1); got: %s", id, text)
	}

	// The task ends Done.
	require.Eventually(t, func() bool { return w.taskStatus(t, taskID) == task.StatusDone },
		10*time.Second, 50*time.Millisecond, "the fired task ends Done (S-051.1)")

	// The audit: exactly one password-filled row, naming site and label, no
	// value (FR-045's new kind browser_password_filled).
	rows := readAudit()
	filled := auditRowsFor(rows, audit.EventBrowserPasswordFilled, "")
	require.Len(t, filled, 1, "exactly one browser_password_filled audit row (FR-045); got %d", len(filled))
	filledJSON, err := json.Marshal(filled)
	require.NoError(t, err)
	require.Contains(t, string(filledJSON), site, "the row names the site (FR-045)")
	require.Contains(t, string(filledJSON), "Main account", "the row names the label (FR-045)")
	parityFireNoSecretIn(t, "S-051.1: the audit row", string(filledJSON), browserpages.LoginPassword)

	// The per-row password sweep: conversation, model requests, log, audit.
	w.sweepPassword(t, logBuf, rows, browserpages.LoginPassword, "S-051.1")
}

// ---------------------------------------------------------------------------
// S-051.13 — alternate: not approved, but this browser is still signed in;
// the schedule starts the run and it does its work without typing a login.
//
// The signed-in state comes from a real person-reachable chat run first (the
// gate's own rule: while a person can answer, no approval is needed), and the
// stored login stays deliberately unticked. Planted mistake: the fired run
// types a login anyway (an unapproved fill must refuse, and then the work
// would not happen), or refuses although the site is already signed in.
// ---------------------------------------------------------------------------

func TestParity_S051_13_SignedInBrowser_UnapprovedRunWorksWithoutTyping(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click", "browser_get_text", "browser_wait", "goal_claim")
	readAudit := parityS022Audit(t, w.al)
	site := parityFireSite(pages)

	// The task and its stored-but-never-approved login (the card was saved on
	// the task's own session; nobody ticks it).
	const taskID = "s051-13-task"
	w.taskWithGoal(t, taskID,
		[]task.AcceptanceCriterion{behaviorCriterion("the run read the signed-in page", "browser_get_text")},
		[]task.AcceptanceCriterion{behaviorCriterion("the run waited for the signed-in page", "browser_wait")})
	ref := w.cardLogin(t, site)
	_ = ref // stored; deliberately never approved for this task

	// A person-reachable chat run signs the browser in. Its turn runs on a
	// real chat session the way a chat frame carries a message — transcript,
	// workspace and tabs of its own — so its script rides the provider's
	// default and the fill acts in the session's own tabs.
	w.provider.setDefault([]providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-13-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-13-fill", "browser_type",
			`{"fields":[{"selector":"#username","saved_login":"username"},{"selector":"#password","saved_login":"password"}]}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-13-send", "browser_click",
			`{"selector":"#signin"}`)}},
		{Content: "Signed in.", FinishReason: "stop"},
	})
	chatRun := parityFireChatTurn(t, w.al, "sign in to the shop")
	parityFireWaitTurnSettled(t, w.al, chatRun)
	require.Eventually(t, func() bool { return len(pages.Of("login")) == 1 },
		30*time.Second, 50*time.Millisecond, "the chat run signed the browser in")
	signIns := pages.Of("login")
	ok, _ := signIns[0].Det["ok"].(bool)
	require.True(t, ok, "instrument: the setup run's sign-in was accepted")

	// The fired run: no approval with the task; the site is signed in. Its
	// script reads the account page and nothing else — a login fill would be
	// the row's failure, not part of its script.
	sessionID := w.startTask(t, taskID)
	w.provider.setScript(sessionID, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{
			autoToolCall("s051-13-account", "browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL("/account"))),
			autoToolCall("s051-13-wait", "browser_wait", `{"text":"Hello Mia","timeout_ms":5000}`),
			autoToolCall("s051-13-read", "browser_get_text", `{"selector":"#greeting"}`),
		}},
		// The fired run claims the work done, the only way a task's goal is
		// adjudicated (ADR-084 D12).
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-13-claim", "goal_claim",
			`{"status":"met","evidence":"the account page greeting was read on the already signed-in browser"}`)}},
		{Content: "The account page shows Hello Mia.", FinishReason: "stop"},
	})
	require.Eventually(t, func() bool { return w.provider.resultForCall(sessionID, "s051-13-read") != "" },
		30*time.Second, 50*time.Millisecond, "the executor run read the account page")

	read := w.provider.resultForCall(sessionID, "s051-13-read")
	require.Contains(t, read, "Hello Mia", "the fired run does its work on the signed-in browser (S-051.13); got: %s", read)

	// Nothing was typed by the fired run: still exactly one sign-in at the
	// server, and only the chat run's fill in the audit.
	require.Len(t, pages.Of("login"), 1, "the fired run typed no login (S-051.13)")
	rows := readAudit()
	filled := auditRowsFor(rows, audit.EventBrowserPasswordFilled, "")
	require.Len(t, filled, 1, "only the chat run's fill is audited; the fired run typed nothing; got %d", len(filled))

	// No approval refusal reached the model: an already signed-in browser
	// needs no approval (S-051.13's point against M-56/M-75).
	for _, id := range []string{"s051-13-account", "s051-13-wait", "s051-13-read"} {
		text := w.provider.resultForCall(sessionID, id)
		require.NotContains(t, text, "is not approved for this task", "%s: no M-56 (S-051.13); got: %s", id, text)
		require.NotContains(t, text, "no login is saved for", "%s: no M-75 (S-051.13); got: %s", id, text)
	}

	require.Eventually(t, func() bool { return w.taskStatus(t, taskID) == task.StatusDone },
		10*time.Second, 50*time.Millisecond, "the fired task ends Done (its work happened)")

	w.sweepPassword(t, logBuf, rows, browserpages.LoginPassword, "S-051.13")
}

// ---------------------------------------------------------------------------
// S-051.14, fire half — alternate: approved; the task runs, the login is not
// yet typed; the person takes the tick away. The fill is refused with M-56.
//
// The removal lands at the one point the row names — the run has started,
// the login is not yet typed — driven through the engine's operator-hook
// seam (the same forcing device S-022.5/.8/.9 use): the hook runs before the
// fill's call and takes the tick away, and the gate reads the task anew on
// every call, so the refusal is the real mid-run decision. The tool half
// (M-56 word for word at the fill switch) and the gate half (a not-current
// reference refuses) are already written; the REST refusals and the audit of
// the person's save are the gateway file's rows.
//
// Planted mistake: the fill still types (an approval captured before the run
// started instead of read at the fill), or the refusal is not M-56.
// ---------------------------------------------------------------------------

// parityS051TickRemover is the person's Calendar save, forced at the fill:
// the first browser_type call of the run takes the tick away before the tool
// runs, then passes the call through unchanged.
type parityS051TickRemover struct {
	al     *AgentLoop
	taskID string
	once   sync.Once
}

func (h *parityS051TickRemover) BeforeTool(_ context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	if call != nil && call.Tool == "browser_type" {
		h.once.Do(func() {
			_, _ = GetTaskStore(h.al).Update(h.taskID, task.Patch{
				ApprovedLogins: &task.LoginApprovals{AgentID: "mia", Logins: nil},
			})
		})
	}
	return nil, HookDecision{Action: HookActionContinue}, nil
}

func (h *parityS051TickRemover) AfterTool(_ context.Context, result *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	return result, HookDecision{Action: HookActionContinue}, nil
}

// p2305TaskAutoOff sets the task's Auto off. #2305 part one §2/§3: a task run
// with Auto on may use its saved website login, so the rows that test the
// Auto-off login rules state Auto off on the task explicitly.
func p2305TaskAutoOff(t *testing.T, al *AgentLoop, taskID string) {
	t.Helper()
	off := true
	_, err := GetTaskStore(al).Update(taskID, task.Patch{AskBeforeApprovalSteps: &off})
	require.NoError(t, err, "setup: the task has Auto off")
}

func TestParity_S051_14_TickTakenMidRun_FillRefusedM56_NothingTyped(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click", "browser_get_text", "goal_claim")
	approver := &autoRecordingApprover{approve: false}
	w.al.SetToolApprover(approver)
	readAudit := parityS022Audit(t, w.al)
	site := parityFireSite(pages)

	const taskID = "s051-14-task"
	w.taskWithGoal(t, taskID,
		[]task.AcceptanceCriterion{behaviorCriterion("the fill was attempted", "browser_type")},
		[]task.AcceptanceCriterion{behaviorCriterion("the fill was attempted", "browser_type")})
	p2305TaskAutoOff(t, w.al, taskID)
	ref := w.cardLogin(t, site)
	w.approveLogin(t, taskID, ref, site)
	start, err := GetTaskStore(w.al).Get(taskID)
	require.NoError(t, err, "fixture: read the task at the start of the run")
	require.Len(t, start.ApprovedLogins, 1, "instrument: the run starts with the login approved; the tick is removed only after the run begins")
	require.Equal(t, ref, start.ApprovedLogins[0].Reference, "instrument: the start approval names this exact login")

	// The fill is refused with M-56 after one card answered No.
	require.NoError(t, w.al.MountHook(NamedHook("s051-14-tick-taken", &parityS051TickRemover{
		al: w.al, taskID: taskID,
	})), "fixture: mount the forcing hook")

	sessionID := w.startTask(t, taskID)
	w.provider.setScript(sessionID, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-14-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-14-fill", "browser_type",
			`{"selector":"#password","saved_login":"password"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-14-claim", "goal_claim",
			`{"status":"blocked","evidence":"the fill was refused with M-56"}`)}},
		{Content: "blocked: the login is not approved for this task; I stopped.", FinishReason: "stop"},
	})
	_ = waitForUnattendedRunEnd(t, w.al, taskID)

	// Exactly one card (browser_type), answered No by the recording approver.
	reqs := approver.requests()
	require.Len(t, reqs, 1, "exactly one login card is raised (S-051.14)")
	require.Equal(t, "browser_type", reqs[0].ToolName, "the card names browser_type (S-051.14)")

	// The fill is refused with M-56, word for word (FR-051 "Without approval"
	// row's refusal; the message list's M-56).
	fill := w.provider.resultForCall(sessionID, "s051-14-fill")
	require.Contains(t, fill, "browser_type:", "every message starts with the tool's name and a colon; got: %s", fill)
	require.Contains(t, fill, `the login "Main account" for `+site+" is not approved for this task",
		"M-56's fixed part with the label and the site; got: %s", fill)
	require.Contains(t, fill, "so nothing was typed. A person can approve it in the task's Calendar entry under \"Website logins\".",
		"M-56's middle part; got: %s", fill)
	require.Contains(t, fill, "Do not try again; report this.", "M-56's last sentence; got: %s", fill)

	// Nothing was typed: the page server holds no sign-in at all.
	require.Empty(t, pages.Of("login"), "nothing was typed while the tick was away (S-051.14)")
	rows := readAudit()
	require.Empty(t, auditRowsFor(rows, audit.EventBrowserPasswordFilled, ""),
		"no password-filled audit row: nothing was typed")

	// The gate read the task anew: the tick is really gone from the record.
	tk, err := GetTaskStore(w.al).Get(taskID)
	require.NoError(t, err)
	require.Empty(t, tk.ApprovedLogins, "the person's removal is on the record")

	w.sweepPassword(t, logBuf, rows, browserpages.LoginPassword, "S-051.14")
}

// ---------------------------------------------------------------------------
// S-051.19 — error: approved; the task's agent starts a helper; the run
// fires and the helper types saved_login: password. M-76, nothing typed.
//
// The helper is a real delegate launch (the production SteerLauncher path);
// a child of an unattended parent inherits the unattended stamp, and its
// turn carries the delegate marker — the two inputs the one gate reads. The
// helper opens the login page in its own turn (its own tab set) and tries
// the fill there.
//
// Planted mistake: the helper types (the delegate marker or the unattended
// stamp is lost on the child's path), the refusal is not M-76, or the page
// receives values.
// ---------------------------------------------------------------------------

func TestParity_S051_19_HelperTypesNoLogin_M76_NothingTyped(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_get_text", "delegate", "request_secret", "goal_claim")
	approver := &autoRecordingApprover{approve: false}
	w.al.SetToolApprover(approver)
	readAudit := parityS022Audit(t, w.al)
	site := parityFireSite(pages)

	const taskID = "s051-19-task"
	w.taskWithGoal(t, taskID,
		[]task.AcceptanceCriterion{behaviorCriterion("the helper was launched", "delegate")},
		[]task.AcceptanceCriterion{behaviorCriterion("the helper was launched", "delegate")})
	p2305TaskAutoOff(t, w.al, taskID)
	ref := w.cardLogin(t, site)
	w.approveLogin(t, taskID, ref, site)

	// The fired run: the task agent starts a helper for the sign-in and ends
	// its turn. No default script is set: the helper model edge holds until
	// its script is installed, so the child can never consume the parent
	// responses.
	sessionID := w.startTask(t, taskID)
	w.provider.setScript(sessionID, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-19-helper", "delegate",
			`{"action":"run","agent_id":"mia","task":"sign in to the shop page","label":"s051-19-helper"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-19-claim", "goal_claim",
			`{"status":"blocked","evidence":"the helper was launched"}`)}},
		{Content: "I asked a helper to sign in.", FinishReason: "stop"},
	})
	_ = waitForUnattendedRunEnd(t, w.al, taskID)

	// The helper's session id comes from the real launch result.
	raw := w.provider.resultForCall(sessionID, "s051-19-helper")
	var launched gen.DelegateSessionResponse
	require.NoError(t, json.NewDecoder(strings.NewReader(raw)).Decode(&launched),
		"the registered delegate launch must answer its session: %s", raw)
	require.NotEmpty(t, launched.SessionId)
	require.NotEqual(t, sessionID, launched.SessionId, "the helper is its own session")

	// The helper's script: open the login page in its own turn, try the fill,
	// report.
	w.provider.setScript(launched.SessionId, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-19-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-19-fill", "browser_type",
			`{"selector":"#password","saved_login":"password"}`)}},
		{Content: "reported: I may not type the login.", FinishReason: "stop"},
	})

	// The fill ran (the hold released it).
	require.Eventually(t, func() bool {
		return w.provider.resultForCall(launched.SessionId, "s051-19-fill") != ""
	}, 30*time.Second, 50*time.Millisecond, "the helper's fill ran after its script was installed")

	// M-76, word for word (the message list; FR-051's helper rule).
	fill := w.provider.resultForCall(launched.SessionId, "s051-19-fill")
	require.Contains(t, fill, "browser_type:", "every message starts with the tool's name and a colon; got: %s", fill)
	require.Contains(t, fill, `the login "Main account" for `+site+" can only be used by the task's own agent, not by a helper",
		"M-76's fixed part with the label and the site; got: %s", fill)
	require.Contains(t, fill, "so nothing was typed. Report this to the agent that started you; it can sign in itself.",
		"M-76's last part; got: %s", fill)
	require.Empty(t, approver.requests(), "the helper raises no card: the task approval does not pass to it (S-051.19)")

	// Nothing was typed.
	require.Empty(t, pages.Of("login"), "the helper typed nothing (S-051.19)")
	rows := readAudit()
	require.Empty(t, auditRowsFor(rows, audit.EventBrowserPasswordFilled, ""),
		"no password-filled audit row for the helper's refused fill")

	w.sweepPassword(t, logBuf, rows, browserpages.LoginPassword, "S-051.19")
}

// ---------------------------------------------------------------------------
// S-051.20 — alternate: approved; the task's agent starts a helper; the run
// fires; the helper reports back; then the task's own agent types
// saved_login: password. Typed.
//
// The row's order (the helper reports back FIRST, then the task's own agent
// types) is driven by the product path: the parent's script calls the wait
// stand-in between the launch and the fill, and the stand-in returns only
// after the helper's turn has reported. The parent opens the login page in
// its own turn before the fill.
//
// Planted mistake: the task's own agent is refused like a helper (the gate
// cannot tell the task's own session from a delegated one), or the fill is
// not typed.
// ---------------------------------------------------------------------------

func TestParity_S051_20_HelperReportsBack_TaskAgentTypes_LoginTyped(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click", "browser_get_text", "delegate", "request_secret", "goal_claim")
	readAudit := parityS022Audit(t, w.al)
	site := parityFireSite(pages)

	const taskID = "s051-20-task"
	w.taskWithGoal(t, taskID,
		[]task.AcceptanceCriterion{behaviorCriterion("the run typed the saved login", "browser_type")},
		[]task.AcceptanceCriterion{behaviorCriterion("the run signed in on the website", "browser_click")})
	ref := w.cardLogin(t, site)
	w.approveLogin(t, taskID, ref, site)

	// The helper reports back first: the parent waits for it on the stand-in
	// between the launch and its own fill.
	release := make(chan struct{})
	wait := w.mountWaitTool(t, release)

	sessionID := w.startTask(t, taskID)
	w.provider.setScript(sessionID, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-20-helper", "delegate",
			`{"action":"run","agent_id":"mia","task":"look at page A and report","label":"s051-20-helper"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-20-wait", "parity_helper_wait", `{}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-20-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-20-fill", "browser_type",
			`{"fields":[{"selector":"#username","saved_login":"username"},{"selector":"#password","saved_login":"password"}]}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-20-send", "browser_click",
			`{"selector":"#signin"}`)}},
		// The fired run claims the work done, the only way a task's goal is
		// adjudicated (ADR-084 D12).
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-20-claim", "goal_claim",
			`{"status":"met","evidence":"the saved login was typed and the sign-in accepted"}`)}},
		{Content: "Signed in.", FinishReason: "stop"},
	})

	// The executor runs the parent on its own goroutine. Its model script is
	// bound only to the task's persisted session; the helper holds its own
	// model edge until its independent script is installed below.

	// The parent reached the stand-in; the launch result is in.
	require.Eventually(t, func() bool {
		select {
		case <-wait.fired:
			return true
		default:
			return false
		}
	}, 30*time.Second, 50*time.Millisecond, "the parent waits for the helper's report")

	raw := w.provider.resultForCall(sessionID, "s051-20-helper")
	var launched gen.DelegateSessionResponse
	require.NoError(t, json.NewDecoder(strings.NewReader(raw)).Decode(&launched), "got: %s", raw)
	require.NotEmpty(t, launched.SessionId)

	// The helper's script: look at page A, report.
	w.provider.setScript(launched.SessionId, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-20-look", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/a")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s051-20-heading", "browser_get_text",
			`{"selector":"#heading"}`)}},
		{Content: "reported: page A is there.", FinishReason: "stop"},
	})
	require.Eventually(t, func() bool { return w.provider.callCount(launched.SessionId) >= 3 },
		30*time.Second, 50*time.Millisecond, "the helper read the heading and answered")
	require.Eventually(t, func() bool {
		store := w.al.GetSessionLifecycleStore()
		rec, err := store.Load(launched.SessionId)
		if err != nil || rec.FinalDelivery == nil {
			return false
		}
		_, progress, _, _, err := store.CommittedFinalDelivery(launched.SessionId,
			rec.FinalDelivery.Generation, rec.FinalDelivery.CommitID)
		return err == nil && progress.InboxAppended
	}, 30*time.Second, 50*time.Millisecond, "the helper's final report reached the parent")

	// The helper has reported; the task's own agent may type now.
	close(release)

	require.Eventually(t, func() bool {
		return w.provider.resultForCall(sessionID, "s051-20-fill") != ""
	}, 30*time.Second, 50*time.Millisecond, "the task's own agent filled the login after the helper's report")

	// Typed: the fill's result, the accepted sign-in, the audit row.
	fill := w.provider.resultForCall(sessionID, "s051-20-fill")
	require.Contains(t, fill, "filled", "the fill's result says \"filled\"; got: %s", fill)
	require.NotContains(t, fill, "can only be used by the task's own agent",
		"the task's own agent is not refused as a helper (S-051.20); got: %s", fill)

	require.Eventually(t, func() bool { return w.provider.resultForCall(sessionID, "s051-20-send") != "" },
		30*time.Second, 50*time.Millisecond, "the task's own sign-in finished")
	signIns := pages.Of("login")
	require.Len(t, signIns, 1, "exactly one sign-in: the task's own agent's; got %d", len(signIns))
	ok, _ := signIns[0].Det["ok"].(bool)
	require.True(t, ok, "the sign-in was accepted")
	user, _ := signIns[0].Det["username"].(string)
	require.Equal(t, browserpages.LoginUser, user, "the stored user name was typed")
	typed, _ := signIns[0].Det["password"].(string)
	require.True(t, typed == browserpages.LoginPassword, "the stored password was typed (value withheld)")

	// The fired task ends Done.
	require.Eventually(t, func() bool { return w.taskStatus(t, taskID) == task.StatusDone },
		10*time.Second, 50*time.Millisecond, "the fired task ends Done (S-051.20)")

	// No refusal text reached the task's own agent.
	for _, id := range []string{"s051-20-open", "s051-20-fill", "s051-20-send"} {
		text := w.provider.resultForCall(sessionID, id)
		require.NotContains(t, text, "is not approved for this task", "%s: no M-56 (S-051.20); got: %s", id, text)
	}

	rows := readAudit()
	filled := auditRowsFor(rows, audit.EventBrowserPasswordFilled, "")
	require.Len(t, filled, 1, "exactly one password-filled audit row: the task's own agent's; got %d", len(filled))

	// The helper did its own work and typed nothing.
	look := w.provider.resultForCall(launched.SessionId, "s051-20-heading")
	require.Contains(t, look, "Page A", "the helper's look ran; got: %s", look)

	w.sweepPassword(t, logBuf, rows, browserpages.LoginPassword, "S-051.20")
}
