// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_packages_host_workspace.go — the gateway's implementation of
// omnpkg.WorkspaceAccess (epic #1094 landing 1, B6 requests R3 and R8): the
// workspace steps a kind of bundle item needs the gateway for.
//
// Owned by the workspace-kinds lane (BE4, Chief Architect base spec check
// point 2), which implements exactly the methods omnpkg.WorkspaceAccess
// declares; a method change is a BE1 base amendment. Every check reuses the
// function the REST workspace handlers use, so an import is judged exactly
// as the Team tab would judge the same edit.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// packageWorkspaceAccess is omnpkg.WorkspaceAccess over the running gateway,
// or at boot over the boot deps (d). actor is the Host's audit actor
// (Host.Actor()); "" at boot. A step that needs the running gateway answers
// omnpkg.ErrNeedsRunningGateway at boot before anything else (CA ruling
// 110); start-up recovery runs it again once the services run.
//
// Transition: a is kept while test fixtures build packageWorkspaceAccess{a:
// ...}; the deps are d when set, else derived from a.
type packageWorkspaceAccess struct {
	a     *restAPI
	d     packageHostDeps
	actor string
}

var _ omnpkg.WorkspaceAccess = (*packageWorkspaceAccess)(nil)

// errWorkspaceAccessNoConfig: the gateway has no running configuration yet,
// so no member or line can be judged. Never answered as "allowed".
var errWorkspaceAccessNoConfig = errors.New("workspace import: the running configuration is not available")

func (w *packageWorkspaceAccess) deps() packageHostDeps {
	if w == nil {
		return packageHostDeps{}
	}
	if w.d.config != nil {
		return w.d
	}
	return runtimeDeps(w.a)
}

// config is the running config (at boot the boot config object, CA ruling
// 115): IsWorkerAgent and DelegationDepthCeiling read it at boot too.
func (w *packageWorkspaceAccess) config() *config.Config { return w.deps().runningConfig() }

// TeamMemberCheck applies the Team tab's roster rule (validateCoreTeamMembers)
// to one agent: registered, not a System Agent, not hidden from teams.
func (w *packageWorkspaceAccess) TeamMemberCheck(agentID string) error {
	if err := w.deps().needsRunning(); err != nil {
		return err
	}
	cfg := w.config()
	if cfg == nil {
		return errWorkspaceAccessNoConfig
	}
	return validateCoreTeamMembers(cfg, []string{agentID})
}

// IsWorkerAgent reports a worker agent of the running configuration (false
// for an unknown ID, as isWorkerAgentID does).
func (w *packageWorkspaceAccess) IsWorkerAgent(agentID string) bool {
	return isWorkerAgentID(w.config(), agentID)
}

// DelegationDepthCeiling is the ceiling the delegation PUT validates against.
func (w *packageWorkspaceAccess) DelegationDepthCeiling() int {
	return delegationDepthCeiling(w.config())
}

// ValidateDelegation judges lines exactly as PUT /workspaces/{id}/delegation
// does (buildWorkspaceDelegationEdges: per-line Validate against team and the
// depth ceiling, mode de-duplication, a repeated pair keeps the last line,
// and a loop over two or more agents is refused). It returns the kept lines,
// or an error carrying the same message the PUT would answer with 400.
func (w *packageWorkspaceAccess) ValidateDelegation(team map[string]bool, edges []workspace.DelegationEdge) ([]workspace.DelegationEdge, error) {
	if err := w.deps().needsRunning(); err != nil {
		return nil, err
	}
	if w.config() == nil {
		return nil, errWorkspaceAccessNoConfig
	}
	wire := make([]gen.WorkspaceDelegationEdge, 0, len(edges))
	for _, e := range edges {
		we := gen.WorkspaceDelegationEdge{FromAgent: e.FromAgent, ToAgent: e.ToAgent}
		if e.Depth != nil {
			d := *e.Depth
			we.Depth = &d
		}
		if e.Modes != nil {
			modes := make([]gen.WorkspaceDelegationEdgeModes, 0, len(e.Modes))
			for _, m := range e.Modes {
				modes = append(modes, gen.WorkspaceDelegationEdgeModes(m))
			}
			we.Modes = &modes
		}
		wire = append(wire, we)
	}
	kept, msg := buildWorkspaceDelegationEdges(wire, team, w.DelegationDepthCeiling())
	if msg != "" {
		return nil, fmt.Errorf("workspace import: delegation lines refused: %s", msg)
	}
	return kept, nil
}

// DeleteWorkspace runs the existing workspace delete stages in place with
// the cleanup manifest and the person-undo guard, then verifies every stage
// by ID (B6 D6-12, B6W-19, RQ2; base U2h, I41). At boot it answers
// ErrNeedsRunningGateway before any stage (CA rulings 108 Q2, 110).
func (w *packageWorkspaceAccess) DeleteWorkspace(ctx context.Context, id, expectedRevision string, manifest []string, guard *omnpkg.UndoGuard) (omnpkg.WorkspaceDeleteOutcome, error) {
	d := w.deps()
	if err := d.needsRunning(); err != nil {
		return omnpkg.WorkspaceDeleteOutcome{}, err
	}
	return w.deleteWorkspace(ctx, d.api, id, expectedRevision, manifest, guard)
}

// WorkspaceFootprint: the person-undo footprint from the delete stages'
// matchers (B6W-19, CA ruling 111) follows with the undo commit; until then
// not_built.
func (w *packageWorkspaceAccess) WorkspaceFootprint(ctx context.Context, id string, manifest []string) (omnpkg.UndoParts, error) {
	if err := w.deps().needsRunning(); err != nil {
		return nil, err
	}
	return nil, errPackageNotBuilt
}

// JoinWorkspaceTeam: the chain-aware join (B6 D6-11, RB-4) follows with the
// import phases; until then not_built.
func (w *packageWorkspaceAccess) JoinWorkspaceTeam(ctx context.Context, workspaceID, agentID, prevRevision string) (omnpkg.WriteResult, error) {
	if err := w.deps().needsRunning(); err != nil {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, err
	}
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, errPackageNotBuilt
}

// WorkspaceCreated runs the after-create steps of POST /workspaces for an
// imported workspace: the knowledge attach sweep, then one main chat per
// eligible team member (ensureMainsForTeamFor, best-effort and idempotent).
// An error is reported to the caller, which turns it into a result warning
// (B6W-16); the chats are re-attempted when opened, as at create.
func (w *packageWorkspaceAccess) WorkspaceCreated(ctx context.Context, id string) error {
	d := w.deps()
	if err := d.needsRunning(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("%w: empty id", workspace.ErrInvalidWorkspaceID)
	}
	st, err := workspace.ReadState(d.api.homePath, id)
	if err != nil {
		return fmt.Errorf("workspace import: after-create steps for %s: %w", id, err)
	}
	d.api.knowledgeLifecycle().AttachWorkspace(id)
	if err := d.api.ensureMainsForTeamFor(st.Workspace, w.actor); err != nil {
		return fmt.Errorf("workspace import: some team main chats of %s were not created (each is re-attempted when its chat is opened): %w", id, err)
	}
	return nil
}
