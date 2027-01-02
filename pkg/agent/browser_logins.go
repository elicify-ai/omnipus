// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"maps"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// browser_logins.go: what the browser tools need to work with website logins.

var (
	_ browser.LoginAccess   = (*agentLoopBrowserResolver)(nil)
	_ browser.LoginApprover = (*agentLoopBrowserResolver)(nil)
	_ browser.LoginMasker   = (*agentLoopBrowserResolver)(nil)
)

// LoginStore returns the encrypted store that the secure cards write to.
func (r *agentLoopBrowserResolver) LoginStore() (*credentials.Store, bool, error) {
	return r.al.CardSecretStore()
}

// LoginUse says whether this run may type the login named reference. A task
// whose Auto is on, or while God Mode is in force, may use the agent's saved
// logins, its helpers too. Everywhere else the approvals of the task decide. A
// turn that refuses approvals at once, such as a finished run that is woken, is
// no running task.
func (r *agentLoopBrowserResolver) LoginUse(ctx context.Context, reference string) tools.LoginUse {
	sessionID := tools.ToolTranscriptSessionID(ctx)
	if !tools.ToolAutoDenyAsk(ctx) && r.al.inTaskRun(sessionID) &&
		(GodModeActive(r.al.GetConfig()) || r.al.SessionAutoApprove(sessionID)) {
		return tools.LoginUsable
	}
	return tools.LoginUseForRun(ctx, r.al.taskStore, r.al.taskOfSession, reference)
}

// AskLoginApproval asks in the chat of the task run whether the task may use the
// login, and waits for the answer. No allowance answers for the person. Where
// approvals are refused at once it doesn't ask.
func (r *agentLoopBrowserResolver) AskLoginApproval(ctx context.Context, ask tools.LoginApprovalAsk) bool {
	if tools.ToolAutoDenyAsk(ctx) {
		return false
	}
	sessionID, turnID := tools.ToolTranscriptSessionID(ctx), tools.ToolTurnID(ctx)
	fields := map[string]any{"session_id": sessionID, "agent_id": tools.ToolAgentID(ctx), "site": ask.Site}
	taskID, err := r.al.taskOfSession(sessionID)
	if err != nil || taskID == "" {
		if err != nil {
			fields["error"] = err.Error()
		}
		logger.WarnCF("agent", "website login: not approved, and the session belongs to no task that could be read; nobody is asked", fields)
		return false
	}
	args := maps.Clone(ask.Args)
	if args == nil {
		args = make(map[string]any, 2)
	}
	args["website"], args["login_label"] = ask.Site, ask.Label
	req := r.al.policyApprovalReq(ctx, sessionID, tools.ToolAgentID(ctx), ask.Tool, tools.ToolCallID(ctx), turnID, args)
	req.Login = &TaskLoginApproval{TaskID: taskID, Reference: ask.Reference}
	approver := r.al.loadToolApprover()
	approved, reason := r.al.askWithPlaceGivenBack(ctx, sessionID, turnID, func(ctx context.Context) (bool, string) {
		ok, why, _ := approver.RequestApproval(ctx, req)
		return ok, why
	})
	if approved || reason == LoginReplacedReason {
		return true
	}
	fields["task_id"], fields["reason"] = taskID, reason
	logger.InfoCF("agent", "website login: not approved for the task; nothing is typed", fields)
	return false
}

// MaskLogin masks a password that is about to be typed.
func (r *agentLoopBrowserResolver) MaskLogin(password string) {
	r.al.GetConfig().EnsureSensitiveValues([]string{password})
}

// MayAskForLogin reports whether the agent may use request_secret, with or
// without a question, and is no helper whose card would be refused.
func (r *agentLoopBrowserResolver) MayAskForLogin(ctx context.Context) bool {
	policy, known := r.al.ResolveRegisteredToolPolicy(tools.ToolAgentID(ctx), "request_secret")
	if !known || policy == string(config.ToolPolicyDeny) {
		return false
	}
	cards := r.al.SecretRequests()
	if cards == nil {
		return false
	}
	parentAsks, err := cards.ParentAsks(tools.ToolTranscriptSessionID(ctx))
	if err != nil {
		logger.WarnCF("agent", "Could not tell whether this agent may ask for a login", map[string]any{
			"agent_id": tools.ToolAgentID(ctx), "session_id": tools.ToolTranscriptSessionID(ctx), "error": err.Error(),
		})
	}
	return err == nil && !parentAsks
}

// taskOfSession names the task that a session runs, "" for none.
func (al *AgentLoop) taskOfSession(sessionID string) (string, error) {
	sessions := al.GetSessionStore()
	if sessions == nil {
		return "", errors.New("no session store")
	}
	meta, err := sessions.GetMeta(sessionID)
	if err != nil {
		return "", err
	}
	return meta.TaskID, nil
}
