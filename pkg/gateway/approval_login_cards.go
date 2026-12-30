// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// approval_login_cards.go — the card that asks whether a task may use a
// website login. Its yes is saved with the task, in the same way as a tick in
// the task's Calendar entry, and only then is the waiting call released.

import (
	"errors"
	"net/http"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	approvalLoginReplacedText = "This login was replaced or deleted after this request. Nothing was saved."
	approvalLoginAgentText    = "This task got another agent after this request. Nothing was saved."
	approvalLoginSavedText    = "The approval is saved for later runs of this task. This request was already closed."
	// loginTaskAgentChanged ends the waiting call: a login belongs to the agent
	// it was entered for.
	loginTaskAgentChanged = "the task got another agent after this request"
)

// loginAnswerMu serialises the yes to login cards with their saves, so that
// two answers to one card save and release once.
var loginAnswerMu sync.Mutex

// loginCardActions are the answers of a login card: yes and no.
func loginCardActions() []string {
	return []string{
		string(gen.ToolApprovalActionRequestActionAllowOnce),
		string(gen.ToolApprovalActionRequestActionDeny),
	}
}

// answerLoginCard is the yes to a login card. Only a signed-in person can give
// it. A failed save leaves the card open, so it can be answered again. A login
// that was replaced meanwhile ends the card with 409; the waiting call then
// checks again and asks for the new version.
func (a *restAPI) answerLoginCard(w http.ResponseWriter, r *http.Request, entry *approvalEntry) {
	if !middleware.AdmitPersonSession(w, r) {
		return
	}
	loginAnswerMu.Lock()
	defer loginAnswerMu.Unlock()
	id := entry.ApprovalID
	if !a.approvalReg.isPending(id) {
		jsonErr(w, http.StatusGone, "approval already resolved")
		return
	}
	stale, err := a.saveLoginApproval(r, entry)
	switch {
	case stale != "":
		a.approvalReg.refuseStale(id, stale)
		text := approvalLoginReplacedText
		if stale == loginTaskAgentChanged {
			text = approvalLoginAgentText
		}
		jsonErr(w, http.StatusConflict, text)
		return
	case errors.Is(err, task.ErrTooManyLogins):
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		logsafeError("tool-approval: the website login's approval was not saved; the card stays open",
			"approval_id", id, "task_id", entry.Login.TaskID, "error", err)
		jsonErr(w, http.StatusInternalServerError, approvalSaveFailedText)
		return
	}
	resolved, _ := a.approvalReg.resolveAnswer(id, ApprovalActionApprove, false, requestUsername(r), nil, 0)
	if !resolved {
		// The request closed while the task's approval was being saved.
		jsonErr(w, http.StatusGone, approvalLoginSavedText)
		return
	}
	jsonOK(w, gen.ToolApprovalResponse{
		ApprovalId: id,
		Action:     gen.ToolApprovalResponseAction(gen.ToolApprovalActionRequestActionAllowOnce),
		Status:     gen.ToolApprovalResponseStatusOk,
	})
}

// saveLoginApproval adds the card's login to the approved logins of its task.
// stale is why the card's question no longer holds; nothing was saved then.
func (a *restAPI) saveLoginApproval(r *http.Request, entry *approvalEntry) (stale string, err error) {
	t, err := a.taskStore.Get(entry.Login.TaskID)
	if err != nil {
		return "", err
	}
	logins, err := a.checkedLogins([]string{entry.Login.Reference}, entry.AgentID, t.WorkspaceID)
	if errors.Is(err, task.ErrLoginNotUsable) {
		return agent.LoginReplacedReason, nil
	}
	if err != nil {
		return "", err
	}
	out, err := tools.WriteTaskReconciled(a.taskStore, t.ID, tools.TaskWriteRequest{
		Patch:      task.Patch{ApprovedLogins: &task.LoginApprovals{AgentID: entry.AgentID, Logins: logins, Add: true}},
		Prior:      true,
		Provenance: bus.UnresolvedProvenance(),
	})
	if errors.Is(err, task.ErrLoginNotUsable) {
		return loginTaskAgentChanged, nil
	}
	if err != nil {
		return "", err
	}
	a.auditLoginApprovals(r, out.Prior, out.Updated)
	return "", nil
}
