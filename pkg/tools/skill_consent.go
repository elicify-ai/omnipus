// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// The installed-skill outcome of one agent (C-11) with its standing consent
// (C-12): a timed allowance in the agent-keyed store settles the permission
// part, a person's approval of the current revision settles the trust part.
// File authority (E6/E7) and Full injection (E8) read it from disk and the
// process store only, so the answer is the same for every session of the
// agent. The one thing a session adds is Auto-approve or God Mode in force
// (WithSkillAsksSettled).

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

var skillAllowanceStore atomic.Pointer[security.ApprovalGrantStore]

// SetSkillAllowanceStore registers the process-wide timed allowance store
// (the agent loop's ApprovalGrantStore) so skill decisions made outside a
// session see its skill allowances. nil unregisters it.
func SetSkillAllowanceStore(s *security.ApprovalGrantStore) {
	skillAllowanceStore.Store(s)
}

// SkillAllowanceActive reports a running timed allowance of skillKey for
// agentID in the registered store.
func SkillAllowanceActive(agentID, skillKey string) bool {
	return skillAllowanceStore.Load().IsSkillAllowed(agentID, config.NormalizeSkillKey(skillKey))
}

// InstalledSkillDecision is the C-11 decision for one installed skill and
// one agent, read from home: the stored values, the C-5 verification and
// the trust approval of the current revision.
func InstalledSkillDecision(home string, settings config.PersistedSkillSettings, agentSkills *config.AgentSkillsCfg, slug string, granted bool) (SkillDecision, error) {
	return installedSkillDecision(home, settings, agentSkills, slug, granted, nil)
}

// installedSkillDecision is InstalledSkillDecision with the skill's
// verification taken from shared (nil: read alone).
func installedSkillDecision(
	home string, settings config.PersistedSkillSettings, agentSkills *config.AgentSkillsCfg, slug string, granted bool,
	shared *skills.SharedReads,
) (SkillDecision, error) {
	key := config.NormalizeSkillKey(slug)
	skillsDir := filepath.Join(home, "skills")
	verified, revision, err := shared.SkillVerified(skillsDir, slug)
	if err != nil {
		return SkillDecision{Outcome: SkillOutcomeDeny, Reason: SkillDenyPermission}, err
	}
	approved := false
	if !verified {
		if approved, err = skills.TrustApproved(skillsDir, key, revision); err != nil {
			return SkillDecision{Outcome: SkillOutcomeDeny, Reason: SkillDenyTrust}, err
		}
	}
	in := SkillDecisionInput{
		Key: key, Granted: granted, Global: config.ToolPolicy(settings.Policies[key]),
		Trust: settings.Trust, Verified: verified, TrustApproved: approved,
		GodMode: settings.GodModeInForce, GodModeSaved: settings.GodMode,
	}
	if agentSkills != nil {
		in.Agent = agentSkills.Policies[key]
	}
	d := ResolveSkillDecision(in)
	d.Revision, d.Verified = revision, verified
	return d, nil
}

// SkillLoadDecision is the C-11 decision of one skill load: a project
// skill (folder is its directory) or an installed one.
func SkillLoadDecision(home string, settings config.PersistedSkillSettings, agentSkills *config.AgentSkillsCfg, key, slug, folder string, project bool) (SkillDecision, error) {
	if project {
		return projectSkillDecision(home, settings, agentSkills, key, folder)
	}
	return InstalledSkillDecision(home, settings, agentSkills, slug, true)
}

// SkillAsksSettled says which questions about a skill a run settles without a
// person. A Deny is never settled.
type SkillAsksSettled int

const (
	// SkillAsksNone: every question is open.
	SkillAsksNone SkillAsksSettled = iota
	// SkillAsksPermission: Auto-approve is on. The permission of the skill is
	// settled; a version nobody has approved still asks.
	SkillAsksPermission
	// SkillAsksAll: God Mode is in force.
	SkillAsksAll
)

type skillAsksSettledKey struct{}

// WithSkillAsksSettled puts on the turn's context what this run settles.
// settled is called again for each tool call, so a switch flipped in the
// middle of a turn counts from the next call on.
func WithSkillAsksSettled(ctx context.Context, settled func() SkillAsksSettled) context.Context {
	return context.WithValue(ctx, skillAsksSettledKey{}, settled)
}

// skillAsksSettled reads WithSkillAsksSettled; a context without it settles
// nothing, so the folders of a skill that asks stay closed.
func skillAsksSettled(ctx context.Context) SkillAsksSettled {
	if ctx == nil {
		return SkillAsksNone
	}
	settled, _ := ctx.Value(skillAsksSettledKey{}).(func() SkillAsksSettled)
	if settled == nil {
		return SkillAsksNone
	}
	return settled()
}

// skillUsableWithoutCard reports whether an agent may use the skill now
// without a new answer: the outcome is allow; or God Mode settles every
// question; or the only open check is the permission part and Auto-approve or
// a running timed allowance of the agent settles it. A deny is never settled.
func skillUsableWithoutCard(agentID, key string, d SkillDecision, settled SkillAsksSettled) bool {
	switch {
	case d.Outcome == SkillOutcomeAllow:
		return true
	case d.Outcome != SkillOutcomeAskPending:
		return false
	case settled == SkillAsksAll:
		return true
	case d.TrustOpen:
		return false
	case settled == SkillAsksPermission:
		return true
	default:
		return SkillAllowanceActive(agentID, key)
	}
}

// filterLoadableByOutcome keeps the granted skills whose folders the agent
// may read and run this turn (E6/E7): outcome allowed, or an Ask settled by
// this run (settled) or by standing consent. A home with no skill values on either side (no
// sandbox.skill_policies: not upgraded yet) keeps the grant-only rule. An unreadable decision leaves the folder
// out (fail closed) and is logged. The second result lists the installed
// granted skills left out by their decision (deny, or an Ask not settled),
// for the refusal sentence that names the setting (V-6).
func filterLoadableByOutcome(home, agentID string, settings config.PersistedSkillSettings, agentSkills *config.AgentSkillsCfg, granted []string, settled SkillAsksSettled) ([]string, []refusedSkill) {
	if settings.Policies == nil && (agentSkills == nil || len(agentSkills.Policies) == 0) {
		return granted, nil
	}
	var out []string
	var refused []refusedSkill
	for _, slug := range granted {
		d, err := InstalledSkillDecision(home, settings, agentSkills, slug, true)
		if errors.Is(err, skills.ErrNotFound) {
			continue // not installed: LoadableFolders would skip it too
		}
		if err != nil {
			logger.WarnCF("tools", "skills authority: skill decision unreadable; its folder is not readable this turn",
				map[string]any{"agent_id": agentID, "skill": slug, "error": err.Error()})
			continue
		}
		if skillUsableWithoutCard(agentID, config.NormalizeSkillKey(slug), d, settled) {
			out = append(out, slug)
			continue
		}
		refused = append(refused, refusedSkill{slug: slug, decision: d})
	}
	return out, refused
}

// refusedSkill is one granted installed skill this agent may not use this
// turn, with the decision that refused it.
type refusedSkill struct {
	slug     string
	decision SkillDecision
}
