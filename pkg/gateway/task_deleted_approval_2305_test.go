package gateway

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

func taskApprovalTabs2305(t *testing.T, h *l11263Harness) []*wsConn {
	t.Helper()
	tabs := apprResAttachConns(t, h.ws, 2)
	for _, tab := range tabs {
		tab.userID = "mia"
		tab.sendCh = make(chan []byte, 256)
	}
	h.tab = tabs[0]
	h.api.approvalReg = h.reg
	return tabs
}

func requireTaskApprovalFrames2305(t *testing.T, tabs []*wsConn, card *approvalEntry, kind string, state ApprovalState) {
	t.Helper()
	for i, tab := range tabs {
		frame := receive2305ApprovalFrame(t, tab, kind)
		require.Equal(t, card.ApprovalID, frame["approval_id"], "window %d must see the same card", i+1)
		require.Equal(t, card.SessionID, frame["session_id"], "window %d must see the acting session", i+1)
		if state != "" {
			require.Equal(t, string(state), frame["state"], "window %d must see how the card closed", i+1)
		}
	}
}

func requireTaskApprovalLateYes2305(t *testing.T, h *l11263Harness, card *approvalEntry) {
	t.Helper()
	reply := answerLoginCard2305(h, card.ApprovalID, "allow_once", false)
	require.Equal(t, http.StatusGone, reply.Code)
	require.JSONEq(t, `{"error":"approval already resolved"}`, reply.Body.String())
}

func deleteWaitingTask2305(t *testing.T, h *l11263Harness, id string) {
	t.Helper()
	reply := deleteTask(t, h.api, id)
	require.Equal(t, http.StatusNoContent, reply.Code, "delete the running fixture task: %s", reply.Body.String())
	_, err := h.api.taskStore.Get(id)
	require.ErrorIs(t, err, task.ErrNotFound)
}

func requireTaskApprovalRunEnded2305(t *testing.T, h *l11263Harness, sid string) {
	t.Helper()
	require.Eventually(t, func() bool {
		rec, err := h.api.agentLoop.GetSessionLifecycleStore().Load(sid)
		return err == nil && rec.State == session.LifecycleFailed
	}, 15*time.Second, 20*time.Millisecond, "the waiting run must end as Failed")
}

func requireTaskApprovalNoWrite2305(t *testing.T, h *l11263Harness) {
	t.Helper()
	_, err := os.Stat(filepath.Join(h.workDir, l11263File))
	require.ErrorIs(t, err, fs.ErrNotExist, "the approval's file write did not run")
}

func TestDeletedTaskApproval_ClosesInBothWindows(t *testing.T) {
	h := newL11263Harness(t, false, config.ToolPolicyAsk,
		map[string]*l11263Provider{l11263Agent: l11263Script(l11263Write(), l11263Claim())})
	tabs := taskApprovalTabs2305(t, h)
	created := h.createCheckedTask2305(t)
	h.startBoard(t, created)
	sid := h.awaitTaskRunSession(t, created.Id)
	card := h.awaitPersonApproval(t, sid)
	requireTaskApprovalFrames2305(t, tabs, card, "tool_approval_required", "")
	requireTaskApprovalNoWrite2305(t, h)

	deleteWaitingTask2305(t, h, created.Id)
	requireTaskApprovalFrames2305(t, tabs, card, "tool_approval_resolved", ApprovalStateDeniedCancel)
	requireTaskApprovalLateYes2305(t, h, card)
	requireTaskApprovalRunEnded2305(t, h, sid)
	require.Empty(t, reconnect2305Snapshot(t, h, sid), "reconnecting must not restore the deleted task's card")
	requireTaskApprovalNoWrite2305(t, h)
}

func TestDeletedTaskApproval_QueuedYesDoesNotRun(t *testing.T) {
	const places = 2
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	busy := l11263Script(l11263Claim(), l11263Claim())
	for i := range busy.steps {
		busy.steps[i].wait = gate
	}
	h := newL11263Harness(t, false, config.ToolPolicyAsk,
		map[string]*l11263Provider{l11263Agent: l11263Script(l11263Write(), l11263Claim()), l11263Middle: busy},
		func(cfg *config.Config) { cfg.Performance.MaxParallelAgents = places })
	t.Cleanup(release)
	tabs := taskApprovalTabs2305(t, h)
	created := h.createCheckedTask2305(t)
	h.startBoard(t, created)
	sid := h.awaitTaskRunSession(t, created.Id)
	card := h.awaitPersonApproval(t, sid)
	requireTaskApprovalFrames2305(t, tabs, card, "tool_approval_required", "")
	for i := 0; i < places; i++ {
		other := h.createTask(t, "")
		assignee := l11263Middle
		_, err := h.api.taskStore.Update(other.Id, task.Patch{AgentID: &assignee})
		require.NoError(t, err)
		h.startBoard(t, other)
	}
	require.Eventually(t, func() bool {
		busy.mu.Lock()
		defer busy.mu.Unlock()
		return busy.next == places
	}, 15*time.Second, 20*time.Millisecond, "both execution places must be held by the other tasks")

	reply := answerLoginCard2305(h, card.ApprovalID, "allow_once", false)
	require.Equal(t, http.StatusOK, reply.Code, "the Yes arrives while the task still exists")
	requireTaskApprovalFrames2305(t, tabs, card, "tool_approval_resolved", ApprovalStateApproved)
	const queued = "Approved. The step starts as soon as a place is free."
	require.Eventually(t, func() bool {
		entries, err := h.api.agentLoop.ResolveSessionStore(sid).ReadTranscript(sid)
		if err != nil {
			return false
		}
		for _, entry := range entries {
			if entry.Content == queued {
				return true
			}
		}
		return false
	}, 15*time.Second, 20*time.Millisecond, "delete only after the answered step actually queues")
	requireTaskApprovalNoWrite2305(t, h)
	deleteWaitingTask2305(t, h, created.Id)
	release()
	requireTaskApprovalRunEnded2305(t, h, sid)
	requireTaskApprovalLateYes2305(t, h, card)
	require.Empty(t, reconnect2305Snapshot(t, h, sid))
	requireTaskApprovalNoWrite2305(t, h)
}

func TestUnreadableTaskApproval_WaitingHelperEndsRunWithOneReason(t *testing.T) {
	var tabs []*wsConn
	r := startHeldRunWith(t, l11263Script(l11263Write()), &holdScriptRoot{awaitHelperOutcome: true}, nil,
		func(h *l11263Harness) { tabs = taskApprovalTabs2305(t, h) })
	r.h.requireParent(t, r.entry.SessionID, r.runSession)
	requireTaskApprovalFrames2305(t, tabs, r.entry, "tool_approval_required", "")
	requireTaskApprovalNoWrite2305(t, r.h)
	makeApprovalTaskUnreadable2305(t, r.h.api.taskStore, r.taskID)

	requireTaskApprovalFrames2305(t, tabs, r.entry, "tool_approval_resolved", ApprovalStateDeniedCancel)
	requireTaskApprovalLateYes2305(t, r.h, r.entry)
	requireTaskApprovalRunEnded2305(t, r.h, r.runSession)
	require.Eventually(t, func() bool { return r.runClosed(t) }, 15*time.Second, 20*time.Millisecond,
		"the parent must close its own run history after the helper's wait ends")
	runs, err := r.h.api.taskStore.ListRuns(r.taskID)
	require.NoError(t, err)
	require.Len(t, runs, 1, "ending the wait must not create another attempt")
	require.Equal(t, r.runSession, runs[0].SessionID)
	require.Equal(t, task.StatusFailed, runs[0].Status)
	require.Contains(t, runs[0].Result, "task record could not be re-read")
	require.NotContains(t, strings.ToLower(runs[0].Result), "deleted")
	entries, err := r.h.api.agentLoop.ResolveSessionStore(r.runSession).ReadTranscript(r.runSession)
	require.NoError(t, err)
	const reason = "I had to end this run: the file that stores this task could not be read. Check the disk, then restart Omnipus and run the task again."
	var notices []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Content, "I had to end this run:") {
			notices = append(notices, entry.Content)
		}
	}
	require.Equal(t, []string{reason}, notices, "the run chat shows exactly one reason for the failure")
	require.Empty(t, reconnect2305Snapshot(t, r.h, r.runSession))
	requireTaskApprovalNoWrite2305(t, r.h)
}

func makeApprovalTaskUnreadable2305(t *testing.T, store *task.Store, id string) {
	t.Helper()
	// Damage only the opening byte of this task in the test's temporary store.
	func() {
		lock := task.TaskFileLock.Get(id)
		lock.Lock()
		defer lock.Unlock()
		path := filepath.Join(store.Dir(), id+".json")
		body, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NotEmpty(t, body)
		require.Equal(t, byte('{'), body[0])
		body[0] = '!'
		require.NoError(t, fileutil.WriteFileAtomic(path, body, 0o600))
	}()
	_, err := store.Get(id)
	require.Error(t, err)
	require.NotErrorIs(t, err, task.ErrNotFound, "the fixture is unreadable, not absent")
}

func TestDeletedTaskApproval_SavedLoginDoesNotFillOrSubmit(t *testing.T) {
	t.Setenv("OMNIPUS_BROWSER_TEST_CHROME", heldWireChrome(t))
	pages := browserpages.Start(t)
	model := loginBrowserScript2305(pages)
	// Setup: with the task Auto off, browser_type is Allow so that only
	// the website-login check asks.
	h := loginModeHarness2305(t, model, "allow")
	tabs := taskApprovalTabs2305(t, h)
	site, err := credentials.WebsiteOf(pages.MainURL("/login"))
	require.NoError(t, err)
	seedWaitLogin2305(t, h.api.credStore, l11263Agent, site, "first")
	id := fireLoginTask2305(t, h)
	sid := h.awaitTaskRunSession(t, id)
	card := h.awaitOneAskApprovalFor(t, "browser_type")
	requireTaskApprovalFrames2305(t, tabs, card, "tool_approval_required", "")
	requireLoginOffer2305(t, h, sid, card.ApprovalID)
	assertPasswordField2305(t, h, sid, pages.MainURL("/login"), false)

	deleteWaitingTask2305(t, h, id)
	requireTaskApprovalFrames2305(t, tabs, card, "tool_approval_resolved", ApprovalStateDeniedCancel)
	requireTaskApprovalLateYes2305(t, h, card)
	requireTaskApprovalRunEnded2305(t, h, sid)
	require.Empty(t, reconnect2305Snapshot(t, h, sid))
	require.Empty(t, pages.Of("login"), "the removed task did not submit the synthetic website form")
	require.Zero(t, countLoginFills2305(t, h, sid), "the saved password was never filled")
	_, filledReturned := model.result("2305-login-fill")
	require.False(t, filledReturned, "the canceled model must not continue after the saved-login step")
}
