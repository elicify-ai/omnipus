package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/tests/browserpages"
	"github.com/stretchr/testify/require"
)

func TestLoginInScheduledRun_NotApproved_WaitsAndTypesNothing(t *testing.T) {
	t.Setenv("OMNIPUS_BROWSER_TEST_CHROME", heldWireChrome(t))
	for _, answer := range []string{"deny", "allow_once", "replace-before-allow"} {
		t.Run(answer, func(t *testing.T) {
			pages := browserpages.Start(t)
			model := loginBrowserScript2305(pages)
			// Setup: with the task Auto off, browser_type is Allow so that only
			// the website-login check asks.
			h := loginModeHarness2305(t, model, "allow")
			store := h.api.credStore
			site, err := credentials.WebsiteOf(pages.MainURL("/login"))
			require.NoError(t, err)
			ref := seedWaitLogin2305(t, store, l11263Agent, site, "first")
			id := fireLoginTask2305(t, h)
			chat := h.awaitTaskRunSession(t, id)
			if answer == "deny" {
				// Cold Chrome and navigation are fixture setup, not time spent
				// waiting for the approval card. Wait for navigation to return,
				// then verify the exact page and its empty field in the real tab.
				require.Eventually(t, func() bool {
					_, delivered := model.result("2305-login-open")
					return delivered
				}, 45*time.Second, 10*time.Millisecond, "Chrome must finish navigation before the card wait")
				assertPasswordField2305(t, h, chat, pages.MainURL("/login"), false)
			}
			card := awaitTaskCard2305(t, h, model, "2305-login-fill", "browser_type")
			h.requireApprovalFrameTargets(t, card, chat, "login card belongs to the task's chat")
			requireLoginOffer2305(t, h, chat, card.ApprovalID)
			assertPasswordField2305(t, h, chat, pages.MainURL("/login"), false)
			requireTaskNotification2305(t, h, card, chat)
			require.Empty(t, pages.Of("login"), "the page has no submission before approval")
			assertLoginApproval2305(t, h, id, "", task.StatusInProgress)

			if answer != "deny" {
				refusal := answerLoginCard2305(h, card.ApprovalID, "allow_once", true)
				require.Equal(t, http.StatusForbidden, refusal.Code, "%s", refusal.Body.String())
				require.Contains(t, refusal.Body.String(), `"person_session_required"`)
				require.Len(t, h.reg.pendingApprovals(), 1)
				require.Equal(t, card.ApprovalID, h.reg.pendingApprovals()[0].ApprovalID, "the same card stays open")
				assertLoginApproval2305(t, h, id, "", task.StatusInProgress)
			}
			if answer == "replace-before-allow" {
				previous := ref
				ref = seedWaitLogin2305(t, store, l11263Agent, site, "replacement")
				require.NotEqual(t, previous, ref, "replacement is a new stored version")
				old := answerLoginCard2305(h, card.ApprovalID, "allow_once", false)
				require.NotEqual(t, http.StatusForbidden, old.Code, "this is a person answering, not a CLI rejection")
				var next *approvalEntry
				require.Eventually(t, func() bool {
					for _, entry := range h.reg.pendingApprovals() {
						if entry.ApprovalID != card.ApprovalID && entry.ToolCallID == card.ToolCallID {
							next = entry
							return true
						}
					}
					return false
				}, 5*time.Second, 25*time.Millisecond, "the obsolete Yes cannot speak for the replacement; a new card opens")
				card = next
				require.Empty(t, pages.Of("login"), "the replacement must not be typed before its own Yes")
			}
			action := answer
			if answer == "replace-before-allow" {
				action = "allow_once"
			}
			resp := answerLoginCard2305(h, card.ApprovalID, action, false)
			require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body.String())
			result := requireToolReceipt2305(t, model, "2305-login-fill")
			requireToolReceipt2305(t, model, "2305-login-submit")
			requireConsentAudit2305(t, h, card.ApprovalID, action)
			if action == "deny" {
				want := fmt.Sprintf("browser_type: the login %q for %s is not approved for this task, so nothing was typed. A person can approve it in the task's Calendar entry under \"Website logins\". Do not try again; report this.", "Main account", site)
				require.Contains(t, result, want, "S-33: M-56 on No")
				assertLoginApproval2305(t, h, id, "", "")
				assertLoginPageSubmission2305(t, pages, false, 1)
				return
			}
			require.Contains(t, result, "filled", "the real resolver rechecked the persisted approval and typed")
			assertLoginApproval2305(t, h, id, ref, "")
			assertLoginPageSubmission2305(t, pages, true, 1)
			require.Eventually(t, func() bool {
				tk, err := h.api.taskStore.Get(id)
				return err == nil && task.IsTerminal(tk.Status)
			}, 20*time.Second, 25*time.Millisecond, "the first run settled without draining the executor")
			assertLoginApprovalReused2305(t, h, id, pages)
		})
	}
}

func TestLoginInScheduledRun_ApprovalCannotBeBypassed(t *testing.T) {
	t.Setenv("OMNIPUS_BROWSER_TEST_CHROME", heldWireChrome(t))
	for _, mode := range []string{"allow", "god-mode", "timed-allowance"} {
		t.Run(mode, func(t *testing.T) {
			pages := browserpages.Start(t)
			model := loginBrowserScript2305(pages)
			h := loginModeHarness2305(t, model, mode)
			site, err := credentials.WebsiteOf(pages.MainURL("/login"))
			require.NoError(t, err)
			seedWaitLogin2305(t, h.api.credStore, l11263Agent, site, "first")
			id := fireLoginTask2305(t, h)
			chat := h.awaitTaskRunSession(t, id)
			if mode == "god-mode" {
				// #2305 section 2: God Mode wins over the task Auto off and a
				// website login runs without a card.
				requireToolReceipt2305(t, model, "2305-login-fill")
				requireToolReceipt2305(t, model, "2305-login-submit")
				assertLoginPageSubmission2305(t, pages, true, 1)
				h.awaitTaskAnswered(t, id)
				h.reg.mu.Lock()
				require.Empty(t, h.reg.entries, "God Mode: no login card is created")
				h.reg.mu.Unlock()
				stored, err := h.api.taskStore.Get(id)
				require.NoError(t, err)
				require.Empty(t, stored.ApprovedLogins, "God Mode: no login approval is stored with the task")
				return
			}
			card := awaitTaskCard2305(t, h, model, "2305-login-fill", "browser_type")
			h.requireApprovalFrameTargets(t, card, chat, "login approval is independent of "+mode)
			requireLoginOffer2305(t, h, chat, card.ApprovalID)
			assertPasswordField2305(t, h, chat, pages.MainURL("/login"), false)
			assertLoginApproval2305(t, h, id, "", task.StatusInProgress)
			resp := answerLoginCard2305(h, card.ApprovalID, "deny", false)
			require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body.String())
			requireToolReceipt2305(t, model, "2305-login-submit")
			assertLoginPageSubmission2305(t, pages, false, 1)
		})
	}
}

func requireLoginOffer2305(t *testing.T, h *l11263Harness, chat, approvalID string) {
	t.Helper()
	card := reconnect2305Snapshot(t, h, chat)[approvalID]
	require.Equal(t, "browser_type", card["tool_name"])
	require.ElementsMatch(t, []any{"allow_once", "deny"}, card["offered_actions"], "the login offers only Yes and No")
	require.NotContains(t, card, "expires_in_ms")
	if raw, present := card["allow_durations"]; present && raw != nil {
		durations, ok := raw.([]any)
		require.True(t, ok, "offered durations must be an array")
		require.Empty(t, durations, "a login approval is not a timed allowance")
	}
}

// Read only a boolean from the existing real tab. No secret value enters a
// model request, an assertion diff, or the test log.
func assertPasswordField2305(t *testing.T, h *l11263Harness, sid, url string, filled bool) {
	t.Helper()
	owner, err := browser.TabOwnerSession(sid)
	require.NoError(t, err)
	key := "ws:" + testHarnessWorkspaceMembershipID + "/" + owner.String()
	for _, manager := range h.api.agentLoop.BrowserManagers() {
		_, tabs, active, err := manager.ListTabsState(key)
		if err != nil || active < 0 || active >= len(tabs) || tabs[active].URL != url {
			continue
		}
		lookup, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		tab, err := manager.SessionContext(lookup, key)
		cancel()
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(tab, 5*time.Second)
		defer cancel()
		nonempty, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector('#password').value !== ''`))
		require.NoError(t, err)
		require.Equal(t, filled, nonempty, "the fixture field must change only after a saved Yes")
		return
	}
	t.Fatal("the real login fixture tab was not found for the acting run")
}

func loginBrowserScript2305(pages *browserpages.Server) *l11263Provider {
	return l11263Script(
		l11263Call("2305-login-open", "browser_navigate", map[string]any{"url": pages.MainURL("/login")}),
		l11263Call("2305-login-fill", "browser_type", loginBrowserScriptArgs2305()),
		l11263Call("2305-login-submit", "browser_click", map[string]any{"selector": "#signin"}),
		l11263Claim(),
	)
}

func loginBrowserScriptArgs2305() map[string]any {
	return map[string]any{"selector": "#password", "saved_login": "password"}
}

func loginWaitHarness2305(t *testing.T, model *l11263Provider, children ...*l11263Provider) *l11263Harness {
	t.Helper()
	return loginModeHarness2305(t, model, "auto", children...)
}

func loginModeHarness2305(t *testing.T, model *l11263Provider, mode string, children ...*l11263Provider) *l11263Harness {
	t.Helper()
	scripts := map[string]*l11263Provider{l11263Agent: model}
	if len(children) != 0 {
		scripts[l11263Leaf] = children[0]
	}
	if mode == "god-mode" {
		agent.SetGodModeAvailable(true) // production publishes availability before composing agent policy
		t.Cleanup(func() { agent.SetGodModeAvailable(false) })
	}
	h := newL11263Harness(t, mode == "auto", config.ToolPolicyAsk, scripts, func(cfg *config.Config) {
		cfg.Sandbox.GodMode = mode == "god-mode"
		cfg.Gateway.Users = []config.UserConfig{{Username: "mia"}}
		cfg.Tools.Browser.Enabled, cfg.Tools.Browser.Headless, cfg.Tools.Browser.TrustPathChrome = true, true, true
		cfg.Tools.Browser.ExecPath = os.Getenv("OMNIPUS_BROWSER_TEST_CHROME")
		cfg.Sandbox.SSRF.Enabled = true
		// browserpages listens on 127.0.0.1 and exposes its login as localhost.
		cfg.Sandbox.SSRF.AllowInternal = []string{"127.0.0.1", "localhost"}
		for _, name := range []string{"browser_navigate", "browser_type", "browser_click"} {
			cfg.Sandbox.ToolPolicies[name] = "allow"
			if name == "browser_type" && mode != "allow" {
				cfg.Sandbox.ToolPolicies[name] = "ask"
			}
			offerToolLevels(cfg, name)
		}
	})
	h.api.approvalReg = h.reg
	h.ws.notifStore = notifications.NewStore(t.TempDir())
	store := credentials.NewStore(filepath.Join(h.api.homePath, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x2a}, 32)))
	t.Cleanup(store.Close)
	h.api.credStore = store
	al := h.api.agentLoop
	if mode == "god-mode" {
		al.SetAllowGodMode(true)
		t.Cleanup(func() { al.SetAllowGodMode(false) })
		require.True(t, agent.GodModeActive(al.GetConfig()), "the fixture actually has active God Mode")
	}
	inst, ok := al.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	policy := tools.EffectiveToolPolicy(inst.LoadToolPolicy(), tools.ScopeCore, inst.AgentType, "browser_type")
	if mode == "allow" || mode == "god-mode" {
		require.Equal(t, "allow", policy, "the real policy must allow the tool before the separate login check")
	} else {
		require.Equal(t, "ask", policy)
	}
	if mode == "timed-allowance" {
		args := loginBrowserScriptArgs2305()
		grants := al.ApprovalGrants()
		end, ok := grants.RecordFor(l11263Agent, "browser_type", args, time.Hour)
		require.True(t, ok, "record a real timed grant, not a standing grant")
		require.True(t, end.After(time.Now()) && grants.IsAllowedForAgent(l11263Agent, "browser_type", args))
	}
	al.WireSysagentDeps(&systools.Deps{Home: h.api.homePath, GetCfg: al.GetConfig, CredStore: store})
	return h
}

func seedWaitLogin2305(t *testing.T, store *credentials.Store, agentID, site, version string) string {
	t.Helper()
	const base = "2305-test-login"
	r, err := store.CommitCard("2305-"+version, "2305-person-fixture", []credentials.CardValue{{
		BaseName: base, Recipient: credentials.CardRecipient{Kind: credentials.KindWebsiteLogin, AgentID: agentID,
			WorkspaceID: testHarnessWorkspaceMembershipID, Site: site, Label: "Main account", Field: "password"},
		Value: browserpages.LoginPassword,
	}}, time.Now())
	require.NoError(t, err, "seed the synthetic website login through the real store")
	require.Len(t, r.References, 1)
	return r.References[0]
}

func fireLoginTask2305(t *testing.T, h *l11263Harness) string {
	t.Helper()
	id := h.createTask(t, "").Id
	setting := patchTask(t, h.api, id, `{"ask_before_approval_steps":true}`)
	require.Equal(t, http.StatusOK, setting.Code, "setup: the task has Auto off: %s", setting.Body.String())
	armLoginTask2305(t, h, id, newCalendarScheduler2305(t, h))
	return id
}

func newCalendarScheduler2305(t *testing.T, h *l11263Harness) *agent.TaskTriggerScheduler {
	t.Helper()
	scheduler := agent.NewTaskTriggerScheduler(filepath.Join(t.TempDir(), "jobs.json"), h.api.taskStore, h.api.taskExecutor)
	h.api.agentLoop.SetTaskTriggerScheduler(scheduler)
	require.NoError(t, scheduler.Start())
	t.Cleanup(scheduler.Stop)
	return scheduler
}

func armLoginTask2305(t *testing.T, h *l11263Harness, id string, scheduler *agent.TaskTriggerScheduler) {
	t.Helper()
	require.NotNil(t, scheduler)
	future := time.Now().Add(time.Hour)
	trigger := &task.Trigger{Type: task.TriggerOnce, Config: task.TriggerConfig{AtMs: int64Ptr2305(future.UnixMilli())}}
	tk, err := h.api.taskStore.Update(id, task.Patch{Trigger: &trigger})
	require.NoError(t, err)
	scheduler.OnTaskUpserted(tk)
	scheduler.RunDueJobs(future.Add(time.Second))
	scheduler.WaitForLane()
}

func int64Ptr2305(n int64) *int64 { return &n }

func answerLoginCard2305(h *l11263Harness, id, action string, cli bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tool-approvals/"+id, strings.NewReader(fmt.Sprintf(`{"action":%q}`, action)))
	r = withUser(r, "mia")
	cfg := &config.Config{Gateway: config.GatewayConfig{Users: []config.UserConfig{{Username: "mia"}}}}
	ctx := context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, cfg)
	if cli {
		ctx = context.WithValue(ctx, ctxkey.CLITokenContextKey{}, true)
	}
	rec := httptest.NewRecorder()
	h.api.HandleToolApprovals(rec, r.WithContext(ctx))
	return rec
}

func assertLoginApproval2305(t *testing.T, h *l11263Harness, id, ref string, status task.Status) {
	t.Helper()
	tk, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	if status != "" {
		require.Equal(t, status, tk.Status)
	}
	if ref == "" {
		require.Empty(t, tk.ApprovedLogins, "no approval is persisted")
		return
	}
	require.Len(t, tk.ApprovedLogins, 1, "exactly one login version is approved")
	require.Equal(t, ref, tk.ApprovedLogins[0].Reference, "yes persists the precise approved login version")
}

func assertLoginPageSubmission2305(t *testing.T, pages *browserpages.Server, filled bool, count int) {
	t.Helper()
	require.Eventually(t, func() bool { return len(pages.Of("login")) == count }, 5*time.Second, 25*time.Millisecond, "browser submitted the fixture form")
	value := pages.Of("login")[count-1].Det["password"]
	if filled {
		require.True(t, value == browserpages.LoginPassword, "website received its stored password (value withheld)")
	} else {
		require.True(t, value == "", "the fixture password field stayed empty (value withheld)")
	}
}

func assertLoginApprovalReused2305(t *testing.T, h *l11263Harness, id string, pages *browserpages.Server) {
	t.Helper()
	next := loginBrowserScript2305(pages)
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = next
	h.reg.mu.Lock()
	prior := len(h.reg.entries)
	h.reg.mu.Unlock()
	_, err := h.api.taskStore.SpawnReset(id)
	require.NoError(t, err, "reset the finished task for its second real run")
	armLoginTask2305(t, h, id, agent.GetTaskTriggerScheduler(h.api.agentLoop))
	require.Contains(t, requireToolReceipt2305(t, next, "2305-login-fill"), "filled", "the next run uses its stored approval")
	requireToolReceipt2305(t, next, "2305-login-submit")
	assertLoginPageSubmission2305(t, pages, true, 2)
	require.Len(t, h.reg.pendingApprovals(), 0, "no new card is pending")
	h.reg.mu.Lock()
	defer h.reg.mu.Unlock()
	require.Len(t, h.reg.entries, prior, "no second card even if it resolved before the assertion")
}

// S-34: the failure is at the existing atomic-write boundary, only when
// saving the exact expected approval on the task. Other task writes stay real.
func TestLoginInScheduledRun_SaveFailureKeepsSameCardAndSavedYesTypesOnce(t *testing.T) {
	t.Setenv("OMNIPUS_BROWSER_TEST_CHROME", heldWireChrome(t))
	pages := browserpages.Start(t)
	model := loginBrowserScript2305(pages)
	submit := newL11263Latch()
	model.steps[2].wait = submit.ch
	var mu sync.Mutex
	var taskPath string
	var failed bool
	original := gatewayTaskAtomicWriter
	require.NotNil(t, original, "the existing task filesystem seam must be wired")
	writes := make(chan struct{}, 1)
	const failure = "fixture could not save the website login approval"
	var approvedVersion string
	gatewayTaskAtomicWriter = func(path string, data []byte, mode os.FileMode) error {
		mu.Lock()
		targetPath, version := taskPath, approvedVersion
		mu.Unlock()
		if path == targetPath && path != "" {
			var candidate task.Task
			if err := json.Unmarshal(data, &candidate); err != nil {
				return err
			}
			for _, login := range candidate.ApprovedLogins {
				if login.Reference == version {
					mu.Lock()
					first := !failed
					failed = true
					mu.Unlock()
					if first {
						writes <- struct{}{}
						return errors.New(failure)
					}
				}
			}
		}
		return original(path, data, mode)
	}
	t.Cleanup(func() { gatewayTaskAtomicWriter = original })
	// Setup: with the task Auto off, browser_type is Allow so that only the
	// website-login check asks.
	h := loginModeHarness2305(t, model, "allow")
	site, err := credentials.WebsiteOf(pages.MainURL("/login"))
	require.NoError(t, err)
	version := seedWaitLogin2305(t, h.api.credStore, l11263Agent, site, "fault-control")
	t.Cleanup(submit.release)
	id := fireLoginTask2305(t, h)
	chat := h.awaitTaskRunSession(t, id)
	card := awaitTaskCard2305(t, h, model, "2305-login-fill", "browser_type")
	mu.Lock()
	taskPath = filepath.Join(h.api.taskStore.Dir(), id+".json")
	approvedVersion = version
	mu.Unlock()
	assertPasswordField2305(t, h, chat, pages.MainURL("/login"), false)
	answer := answerLoginCard2305(h, card.ApprovalID, "allow_once", false)
	select {
	case <-writes:
	default:
		t.Fatal("Yes never reached the durable write for the exact task and approved version")
	}
	require.Equal(t, http.StatusInternalServerError, answer.Code)
	var publicError gen.ErrorResponse
	require.NoError(t, json.Unmarshal(answer.Body.Bytes(), &publicError))
	require.Equal(t, "Could not save the approval. Nothing was changed.", publicError.Error)
	pending := h.reg.pendingApprovals()
	require.Len(t, pending, 1)
	require.Equal(t, card.ApprovalID, pending[0].ApprovalID, "same card after the refused write")
	h.requireOneApprovalEntryTotal(t)
	_, completed := model.result("2305-login-fill")
	require.False(t, completed, "the original browser call is still waiting")
	assertPasswordField2305(t, h, chat, pages.MainURL("/login"), false)
	require.Equal(t, 0, countLoginFills2305(t, h, chat))
	require.Empty(t, pages.Of("login"))
	assertLoginApproval2305(t, h, id, "", task.StatusInProgress)

	answer = answerLoginCard2305(h, card.ApprovalID, "allow_once", false)
	require.Equal(t, http.StatusOK, answer.Code, "%s", answer.Body.String())
	require.Contains(t, requireToolReceipt2305(t, model, "2305-login-fill"), "filled")
	assertLoginApproval2305(t, h, id, version, task.StatusInProgress)
	assertPasswordField2305(t, h, chat, pages.MainURL("/login"), true)
	submit.release()
	requireToolReceipt2305(t, model, "2305-login-submit")
	assertLoginPageSubmission2305(t, pages, true, 1)
	h.awaitTaskAnswered(t, id)
	require.Len(t, pages.Of("login"), 1, "exactly one real submission after retrying the same card")
	require.Equal(t, 1, countLoginFills2305(t, h, chat), "one real browser password fill, not merely one form submission")
	h.requireOneApprovalEntryTotal(t)
}

func countLoginFills2305(t *testing.T, h *l11263Harness, chat string) int {
	t.Helper()
	f, err := os.Open(filepath.Join(h.api.homePath, "system", "audit.jsonl"))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	count := 0
	for scanner.Scan() {
		var entry audit.Entry
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &entry), "audit row must decode")
		if entry.SessionID == chat && entry.Event == audit.EventBrowserPasswordFilled {
			count++
		}
	}
	require.NoError(t, scanner.Err())
	return count
}

// S-34: having a login of its own does not let a helper use it while
// doing a scheduled run's work. A separate provider owns each turn.
func TestLoginInScheduledRun_HelperIsRefusedWithoutCard(t *testing.T) {
	t.Setenv("OMNIPUS_BROWSER_TEST_CHROME", heldWireChrome(t))
	pages := browserpages.Start(t)
	const fillID = "approval-write" // closes the existing model receipt latch
	child := l11263Script(
		l11263Call("2305-helper-open", "browser_navigate", map[string]any{"url": pages.MainURL("/login")}),
		l11263Call(fillID, "browser_type", map[string]any{"selector": "#password", "saved_login": "password"}),
	)
	parent := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
	parent.steps[1].wait = child.observed
	// Setup: with the task Auto off, browser_type is Allow so that only
	// the website-login check asks.
	h := loginModeHarness2305(t, parent, "allow", child)
	site, err := credentials.WebsiteOf(pages.MainURL("/login"))
	require.NoError(t, err)
	require.NotEmpty(t, seedWaitLogin2305(t, h.api.credStore, l11263Leaf, site, "helper"))
	id := fireLoginTask2305(t, h)
	root := h.awaitTaskRunSession(t, id)
	want := fmt.Sprintf("the login %q for %s can only be used by the task's own agent, not by a helper, so nothing was typed. Report this to the agent that started you; it can sign in itself.", "Main account", site)
	require.Contains(t, requireToolReceipt2305(t, child, fillID), want, "S-34: M-76, not M-56 or a prompt")
	awaitL11263Receipt2305(t, parent, "delegate-"+l11263Leaf)
	h.requireParent(t, l11263DelegateSession(t, parent, l11263Leaf), root)
	h.awaitTaskAnswered(t, id)
	h.reg.mu.Lock()
	defer h.reg.mu.Unlock()
	require.Empty(t, h.reg.entries, "not even a resolved login card was created for the helper")
}
