// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// AgentCleanup is a step a caller adds to the agent delete cascade, for data
// the cascade cannot reach itself. Its error is told to the person and keeps
// the agent's record, so the same delete can be repeated.
type AgentCleanup func(agentID string) error

// WebsiteLoginCleanup deletes the agent's saved website logins from store and
// ends their approvals in its tasks, each with its audit entry. user is the
// person who deletes the agent, actorAgentID the agent when a tool does.
func WebsiteLoginCleanup(store *credentials.Store, omnipusHome string, lg *audit.Logger, user, actorAgentID string) AgentCleanup {
	return func(agentID string) error {
		return errors.Join(
			RemoveWebsiteLogins(store, "", agentID),
			endLoginApprovals(taskStoreFor(omnipusHome), agentID, lg, user, actorAgentID),
		)
	}
}

// endLoginApprovals takes the approved website logins away from every task of
// the agent.
func endLoginApprovals(tasks *task.Store, agentID string, lg *audit.Logger, user, actorAgentID string) error {
	list, err := tasks.List(task.Filter{AgentID: agentID})
	if err != nil {
		return fmt.Errorf("the approved website logins of the agent's tasks could not be read: %w", err)
	}
	var failed []error
	for i := range list {
		if len(list[i].ApprovedLogins) == 0 {
			continue
		}
		none := task.Patch{ApprovedLogins: &task.LoginApprovals{AgentID: agentID}}
		updated, prior, err := tasks.UpdateWithPrior(list[i].ID, none)
		if errors.Is(err, task.ErrLoginNotUsable) {
			continue // the task got another agent meanwhile, which ended them
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("the approved website logins of task %s could not be removed: %w", list[i].ID, err))
			continue
		}
		tools.AuditLoginApprovals(lg, user, actorAgentID, updated.ID, prior.ApprovedLogins, updated.ApprovedLogins)
	}
	return errors.Join(failed...)
}

// RemoveWebsiteLogins deletes the website logins and the saved browser logins
// of a deleted agent or of a deleted workspace; the other argument stays empty.
// No store, no logins.
func RemoveWebsiteLogins(store *credentials.Store, workspaceID, agentID string) error {
	if store == nil {
		return nil
	}
	savedErr := credentials.NewSavedLogins(store).RemoveAll(workspaceID, agentID)
	removed, err := store.RemoveWebsiteLogins(workspaceID, agentID)
	if err = errors.Join(err, savedErr); err != nil {
		return fmt.Errorf("saved website logins could not be deleted: %w", err)
	}
	if len(removed) > 0 {
		slog.Info("deleted the website logins of a deleted agent or workspace",
			"workspace_id", workspaceID, "agent_id", agentID, "references", removed)
	}
	return nil
}
