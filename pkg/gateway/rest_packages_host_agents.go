// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_packages_host_agents.go — the gateway's implementation of
// omnpkg.AgentAccess (epic #1094 B8, CA rulings 155 Q3 and 156 H2 to H4) and
// the two team steps of omnpkg.WorkspaceAccess the agent kind uses. Every
// method passes through to the function the gateway already uses: the agent
// store, the agent footprint of the person undo (packageAgentParts), the
// tool permission resolver, the import mapping and the landed join and
// leave. No logic of its own.

import (
	"errors"
	"fmt"
	"sort"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Agents returns the agent services (CA ruling 155 Q3).
func (h *packageHost) Agents() omnpkg.AgentAccess {
	return &packageAgentAccess{d: h.d, h: h}
}

// packageAgentAccess is omnpkg.AgentAccess over the Host's deps. The store
// calls work at boot too (start-up recovery restores records); the steps
// that need the running gateway answer ErrNeedsRunningGateway there.
type packageAgentAccess struct {
	d packageHostDeps
	// h is the Host that handed these services out: a record write marks
	// it (markAgentsWritten, CA ruling 229).
	h *packageHost
}

// wrote marks the Host when a store write may have changed a record.
func (p *packageAgentAccess) wrote(res agentstore.MutationResult, err error) {
	if err != nil || res.PersistenceStatus != agentstore.PersistenceNone {
		p.h.markAgentsWritten()
	}
}

var _ omnpkg.AgentAccess = (*packageAgentAccess)(nil)

func (p *packageAgentAccess) store() *agentstore.Store { return agentstore.New(p.d.home) }

func (p *packageAgentAccess) ReadRaw(id string) (agentstore.RawState, error) {
	return p.store().ReadRaw(id)
}

func (p *packageAgentAccess) MutateStateWithAgentMD(id, expectedRevision string, mutate func(*config.AgentConfig) error, soul, agentMD *string) (agentstore.MutationResult, error) {
	res, err := p.store().MutateStateWithAgentMD(id, expectedRevision, mutate, soul, agentMD)
	p.wrote(res, err)
	return res, err
}

func (p *packageAgentAccess) AddAssignments(id, expectedRevision string, skills map[string]string, mcp []string) (agentstore.MutationResult, error) {
	res, err := p.store().AddAssignments(id, expectedRevision, skills, mcp)
	p.wrote(res, err)
	return res, err
}

func (p *packageAgentAccess) RestoreExact(id, expectedRevision string, img agentstore.RawState, beforeWrite func(file string, live agentstore.RawState) error) (agentstore.MutationResult, error) {
	if hook := packageT5.RestoreExactBeforeWrite; hook != nil {
		guard := beforeWrite
		beforeWrite = func(file string, live agentstore.RawState) error {
			if guard != nil {
				if err := guard(file, live); err != nil {
					return err
				}
			}
			return hook(id, file, live)
		}
	}
	res, err := p.store().RestoreExact(id, expectedRevision, img, beforeWrite)
	p.wrote(res, err)
	return res, err
}

// AgentFootprint is the person undo's agent footprint (packageAgentParts).
func (p *packageAgentAccess) AgentFootprint(id string) (omnpkg.UndoParts, error) {
	if err := p.d.needsRunning(); err != nil {
		return nil, err
	}
	return p.d.api.packageAgentParts(id)
}

// ToolPolicies is the install's real two-layer resolver over the global
// ceiling and god mode (tools.EffectivePolicyForAgentLayer) and every
// builtin tool name the install knows, as the agent tool view builds them.
// Without a running configuration both are nil.
func (p *packageAgentAccess) ToolPolicies() (func(map[string]config.ToolPolicy, string) string, []string) {
	cfg := p.d.runningConfig()
	if cfg == nil {
		return nil, nil
	}
	base := tools.ToolPolicyCfg{GodMode: agent.GodModeActive(cfg)}
	if len(cfg.Sandbox.ToolPolicies) > 0 {
		gp := make(map[string]config.ToolPolicy, len(cfg.Sandbox.ToolPolicies))
		for k, v := range cfg.Sandbox.ToolPolicies {
			gp[k] = config.ToolPolicy(v)
		}
		base.GlobalPolicies = gp
	}
	known := buildKnownBuiltinToolNames()
	names := make([]string, 0, len(known))
	for n := range known {
		names = append(names, n)
	}
	sort.Strings(names)
	return tools.EffectivePolicyForAgentLayer(base), names
}

// MapAgent is the import mapping against this install (MapAgentForImport).
func (p *packageAgentAccess) MapAgent(raw []byte, sourceID string, renames omnpkg.ImportRenames) (*omnpkg.AgentPlan, error) {
	if err := p.d.needsRunning(); err != nil {
		return nil, err
	}
	return omnpkg.MapAgentForImport(raw, sourceID, packageImportTarget{a: p.d.api}, renames)
}

// membership is the landed join and leave's options over the Host's deps.
func (w *packageWorkspaceAccess) membership() systools.WorkspaceMembershipOptions {
	cfg := w.config()
	return systools.WorkspaceMembershipOptions{
		Home: w.deps().home,
		SelfEdgeExcluded: func() map[string]bool {
			if cfg == nil {
				return nil
			}
			return cfg.SelfEdgeExcludeAgentIDSet()
		},
		DepthCeiling: func() int { return delegationDepthCeiling(cfg) },
	}
}

// combinedRevision is the workspace's combined revision after a team step,
// "" when it cannot be read (the step's outcome does not depend on it).
func (w *packageWorkspaceAccess) combinedRevision(id string) string {
	st, err := workspace.ReadImportState(w.deps().home, id)
	if err != nil {
		return ""
	}
	return st.Combined
}

// JoinTeam is the landed join without a publish (CA rulings 156 H4, 159
// Q4). Whether the agent was already a member is decided inside the join's
// workspace lock hold: added only when this call put it on the team.
func (w *packageWorkspaceAccess) JoinTeam(workspaceID, agentID string) (bool, error) {
	added, _, err := w.joinTeamChained(workspaceID, agentID, "")
	return added, err
}

// joinTeamChained is JoinTeam through the chained join core (CA ruling 164
// condition 1): prevRevision "" compares nothing; newRevision is the
// workspace's combined revision after the join. A changed workspace is
// answered as the workspace kind's team step would answer it: target_changed
// with reason team_changed, nothing joined (packageChainRefusal).
func (w *packageWorkspaceAccess) joinTeamChained(workspaceID, agentID, prevRevision string) (added bool, newRevision string, err error) {
	if runErr := w.deps().needsRunning(); runErr != nil {
		return false, "", runErr
	}
	joined, added, newRevision, err := systools.JoinWorkspaceTeamAddedChained(w.membership(), workspaceID, agentID, prevRevision)
	if !joined {
		if err == nil {
			err = errors.New("workspace import: the agent was removed from the team before the join completed")
		}
		return false, "", packageChainRefusal(workspaceID, err)
	}
	return added, newRevision, err
}

// packageWorkspaceChain is the apply's workspace revision chain (CA ruling
// 164), *packageKinds over the import loop.
type packageWorkspaceChain interface {
	lastChainRevision(workspaceID string) (string, bool)
	recordChainRevision(workspaceID, rev string)
}

// packageChainedWorkspaceAccess is the workspace access an apply's import
// loop sees: the agent kind's phase-40 join into the destination workspace
// goes on the same revision chain as the added agents' joins and the
// workspace kind's steps (CA ruling 164 condition 2). It reads the last
// link, passes it to the chained join core and records the new link. The
// destination may be the workspace a bundle workspace replaces or merges:
// that stays a normal choice, never refused at plan time.
type packageChainedWorkspaceAccess struct {
	*packageWorkspaceAccess
	chain packageWorkspaceChain
}

// JoinTeam is packageWorkspaceAccess.JoinTeam on the chain.
func (w *packageChainedWorkspaceAccess) JoinTeam(workspaceID, agentID string) (bool, error) {
	prev, chained := w.chain.lastChainRevision(workspaceID)
	added, rev, err := w.joinTeamChained(workspaceID, agentID, prev)
	if chained && err == nil {
		w.chain.recordChainRevision(workspaceID, rev)
	}
	return added, err
}

// packageChainRefusal turns the chained join core's revision conflict into
// the refusal the workspace kind's team step gives for the same case
// (target_changed, details target and reason team_changed), so the apply
// answers 409 target_changed after its undo (B8R-07). Any other error is
// returned unchanged.
func packageChainRefusal(workspaceID string, err error) error {
	if !errors.Is(err, workspace.ErrRevisionConflict) {
		return err
	}
	return fmt.Errorf("%w: %w", &omnpkg.PackageError{Code: omnpkg.CodeTargetChanged,
		Detail: map[string]string{"target": workspaceID, "reason": "team_changed"}}, err)
}

// LeaveTeam is the landed leave (LeaveWorkspaceTeam): the membership and
// every delegation line with the agent. It runs at boot too. Under person
// undo the guard runs inside the leave's workspace lock hold, before its
// first write (CA ruling 159 Q4, base U2a).
func (w *packageWorkspaceAccess) LeaveTeam(workspaceID, agentID string, guard *omnpkg.UndoGuard) (omnpkg.WriteResult, error) {
	var check func(member bool) error
	var markAfter func() error
	if guard != nil {
		// CA ruling 165 Q2: the same guard also marks the workspace's
		// after-leave parts inside this leave's lock hold.
		var afterLeave func() error
		check = func(member bool) error {
			var gerr error
			afterLeave, gerr = omnpkg.AgentTeamGuardLeave(guard, w.deps().home, agentID, workspaceID, member)
			return gerr
		}
		markAfter = func() error {
			if afterLeave == nil {
				return nil
			}
			return afterLeave()
		}
	}
	res, err := systools.LeaveWorkspaceTeamGuarded(w.membership(), workspaceID, agentID, check, markAfter)
	if res.MembershipRemoved {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone, Revision: w.combinedRevision(workspaceID)}, err
	}
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, err
}
