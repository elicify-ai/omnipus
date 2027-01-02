// #2305 specification test 11c / S-89: a saved website login is typed through
// the real browser tool path, once and without a card, in a task with Auto on,
// in its helper in such a task, and in a task with Auto off while God Mode is
// on. Expected values come from the specification, not from the implementation.
package gateway

import (
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/tests/browserpages"
	"github.com/stretchr/testify/require"
)

// awaitLoginPageOpen2305 waits for the result of the script's first browser
// step, "2305-login-open", before a check that depends on the page. On a fresh
// machine the first Chrome start can take more than 15 seconds, so this wait
// allows up to 90 seconds; it only waits for Chrome to start and the page to
// load. The card wait after it keeps its own 15 seconds.
func awaitLoginPageOpen2305(t *testing.T, model *l11263Provider) {
	t.Helper()
	require.Eventually(t, func() bool {
		_, delivered := model.result("2305-login-open")
		return delivered
	}, 90*time.Second, 25*time.Millisecond, "the login page must load before a check that depends on it")
}

// fireAutoOnLoginTask2305 fires a scheduled task that keeps its shipped Auto
// setting (on: ask_before_approval_steps false).
func fireAutoOnLoginTask2305(t *testing.T, h *l11263Harness) string {
	t.Helper()
	id := h.createTask(t, "").Id
	stored, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	require.False(t, stored.AskBeforeApprovalSteps, "setup: the task has Auto on")
	armLoginTask2305(t, h, id, newCalendarScheduler2305(t, h))
	return id
}

func assertLoginTypedOnceWithoutCard2305(t *testing.T, h *l11263Harness, pages *browserpages.Server, model *l11263Provider, chat, fillID, submitID string) {
	t.Helper()
	fill := requireToolReceipt2305(t, model, fillID)
	require.Contains(t, fill, "filled", "the saved login was typed into the page")
	requireToolReceipt2305(t, model, submitID)
	assertLoginPageSubmission2305(t, pages, true, 1)
	require.Equal(t, 1, countLoginFills2305(t, h, chat), "the saved password was typed exactly once")
	h.reg.mu.Lock()
	require.Empty(t, h.reg.entries, "no approval card was raised for the saved login")
	h.reg.mu.Unlock()
}

func TestLoginAutoOnAndGodMode_TypesWithoutCard(t *testing.T) {
	t.Setenv("OMNIPUS_BROWSER_TEST_CHROME", heldWireChrome(t))
	t.Run("task_auto_on", func(t *testing.T) {
		pages := browserpages.Start(t)
		model := loginBrowserScript2305(pages)
		// Setup: browser_type is Allow so the saved login path is reached
		// without a tool card of its own.
		h := loginModeHarness2305(t, model, "allow")
		site, err := credentials.WebsiteOf(pages.MainURL("/login"))
		require.NoError(t, err)
		require.NotEmpty(t, seedWaitLogin2305(t, h.api.credStore, l11263Agent, site, "auto-on"))
		id := fireAutoOnLoginTask2305(t, h)
		chat := h.awaitTaskRunSession(t, id)
		awaitLoginPageOpen2305(t, model)
		assertLoginTypedOnceWithoutCard2305(t, h, pages, model, chat, "2305-login-fill", "2305-login-submit")
		fin := h.awaitTaskAnswered(t, id)
		require.True(t, task.IsTerminal(fin.Status), "the task settled without waiting")
		require.Empty(t, fin.ApprovedLogins, "no login approval was stored: no card was needed")
	})

	t.Run("task_auto_on_helper", func(t *testing.T) {
		pages := browserpages.Start(t)
		child := loginBrowserScript2305(pages)
		// The parent's second step waits for helperDone: the shared script
		// closes "observed" only for approval-write and approval-shell, not for
		// browser calls, so the test signals the helper's login work itself.
		helperDone := make(chan struct{})
		parent := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
		parent.steps[1].wait = helperDone
		// Setup: browser_type is Allow so the saved login path is reached
		// without a tool card of its own.
		h := loginModeHarness2305(t, parent, "allow", child)
		site, err := credentials.WebsiteOf(pages.MainURL("/login"))
		require.NoError(t, err)
		require.NotEmpty(t, seedWaitLogin2305(t, h.api.credStore, l11263Leaf, site, "helper-auto-on"))
		id := fireAutoOnLoginTask2305(t, h)
		root := h.awaitTaskRunSession(t, id)
		awaitL11263Receipt2305(t, parent, "delegate-"+l11263Leaf)
		helper := l11263DelegateSession(t, parent, l11263Leaf)
		awaitLoginPageOpen2305(t, child)
		assertLoginTypedOnceWithoutCard2305(t, h, pages, child, helper, "2305-login-fill", "2305-login-submit")
		close(helperDone)
		h.requireParent(t, helper, root)
		fin := h.awaitTaskAnswered(t, id)
		require.True(t, task.IsTerminal(fin.Status), "the task settled without waiting")
		require.Empty(t, fin.ApprovedLogins, "no login approval was stored: no card was needed")
	})

	t.Run("god_mode_auto_off", func(t *testing.T) {
		pages := browserpages.Start(t)
		model := loginBrowserScript2305(pages)
		h := loginModeHarness2305(t, model, "god-mode")
		site, err := credentials.WebsiteOf(pages.MainURL("/login"))
		require.NoError(t, err)
		require.NotEmpty(t, seedWaitLogin2305(t, h.api.credStore, l11263Agent, site, "god"))
		id := fireLoginTask2305(t, h)
		chat := h.awaitTaskRunSession(t, id)
		awaitLoginPageOpen2305(t, model)
		assertLoginTypedOnceWithoutCard2305(t, h, pages, model, chat, "2305-login-fill", "2305-login-submit")
		fin := h.awaitTaskAnswered(t, id)
		require.True(t, task.IsTerminal(fin.Status), "the task settled without waiting")
		require.Empty(t, fin.ApprovedLogins, "no login approval was stored: no card was needed")
	})
}
