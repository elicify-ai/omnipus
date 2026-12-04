// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_packages_host_workspace.go — the gateway's implementation of
// omnpkg.WorkspaceAccess (epic #1094 landing 1, B6 requests R3 and R8): the
// two workspace steps a kind of bundle item needs the gateway for.
//
// Interface commit (BE1): the type and its method set, answering not_built.
// From INTERFACE DONE this file belongs to the workspace-kinds lane (BE4,
// Chief Architect base spec check point 2), which implements exactly the
// methods omnpkg.WorkspaceAccess declares; a method change is a BE1 base
// amendment.

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// packageWorkspaceAccess is omnpkg.WorkspaceAccess over the running gateway.
// actor is the Host's audit actor (Host.Actor()); "" at boot.
type packageWorkspaceAccess struct {
	a     *restAPI
	actor string
}

var _ omnpkg.WorkspaceAccess = (*packageWorkspaceAccess)(nil)

func (w *packageWorkspaceAccess) TeamMemberCheck(agentID string) error { return errPackageNotBuilt }

func (w *packageWorkspaceAccess) IsWorkerAgent(agentID string) bool { return false }

func (w *packageWorkspaceAccess) DelegationDepthCeiling() int { return 0 }

func (w *packageWorkspaceAccess) ValidateDelegation(team map[string]bool, edges []workspace.DelegationEdge) ([]workspace.DelegationEdge, error) {
	return nil, errPackageNotBuilt
}

func (w *packageWorkspaceAccess) DeleteWorkspace(ctx context.Context, id, expectedRevision string, manifest []string, guard *omnpkg.UndoGuard) (omnpkg.WorkspaceDeleteOutcome, error) {
	return omnpkg.WorkspaceDeleteOutcome{}, errPackageNotBuilt
}

func (w *packageWorkspaceAccess) JoinWorkspaceTeam(ctx context.Context, workspaceID, agentID, prevRevision string) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, errPackageNotBuilt
}

func (w *packageWorkspaceAccess) WorkspaceCreated(ctx context.Context, id string) error {
	return errPackageNotBuilt
}
