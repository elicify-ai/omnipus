// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// browser_logins.go: what the browser tools need to work with website logins.

var (
	_ browser.LoginAccess = (*agentLoopBrowserResolver)(nil)
	_ browser.LoginMasker = (*agentLoopBrowserResolver)(nil)
)

// LoginStore returns the encrypted store that the secure cards write to.
func (r *agentLoopBrowserResolver) LoginStore() (*credentials.Store, bool, error) {
	return r.al.CardSecretStore()
}

// LoginUse says whether this run may type the login named reference.
func (r *agentLoopBrowserResolver) LoginUse(ctx context.Context, reference string) tools.LoginUse {
	return tools.LoginUseForRun(ctx, r.al.taskStore, r.al.taskOfSession, reference)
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
