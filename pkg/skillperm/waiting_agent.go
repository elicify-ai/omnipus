// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package skillperm

// Skills & Tools C-19 "A file that cannot be written": an agent record that
// still holds a per-agent Skill value (its write failed, or its mounts'
// skill list is incomplete) is read with its converted view, so a turn, the
// API and the agent tab apply the same values. The view is keyed on the
// record's own data only; nothing else is consulted.

import (
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
)

func init() {
	agentstore.RegisterReadOverlay(ApplyPlanToWaitingAgent)
}

// ApplyPlanToWaitingAgent gives a record that still holds a per-agent Skill
// value its converted view, in memory: an old ask or deny becomes the
// agent's value for each granted skill and each project skill of its
// mounts without one; with an incomplete skill list it is instead kept as
// the value of every skill without its own value (W-02). The Skill entry
// leaves the tool policies either way; an old allow is simply dropped. A
// record without a per-agent Skill value is left as it is.
func ApplyPlanToWaitingAgent(home string, agent *config.AgentConfig) error {
	if agent == nil || agent.Tools == nil {
		return nil
	}
	old, ok := agent.Tools.Builtin.Policies["Skill"]
	if !ok {
		return nil
	}
	delete(agent.Tools.Builtin.Policies, "Skill")
	if old != config.ToolPolicyAsk && old != config.ToolPolicyDeny {
		return nil
	}
	projects, complete, _ := agentProjectSkills(home, agent.ID)
	if agent.Tools.Skills == nil {
		agent.Tools.Skills = &config.AgentSkillsCfg{}
	}
	if !complete {
		agent.Tools.Skills.SetKeptSkillPolicy(old)
		return nil
	}
	plan := config.PlanAgentSkillOverrides(config.SkillUpgradeAgent{
		ID: agent.ID, OldSkill: string(old), Granted: agent.Skills, ProjectSkills: projects,
	}, agent.Skills)
	if len(plan) == 0 {
		return nil
	}
	if agent.Tools.Skills.Policies == nil {
		agent.Tools.Skills.Policies = map[string]config.ToolPolicy{}
	}
	for k, v := range plan {
		if _, stored := agent.Tools.Skills.Policies[k]; !stored {
			agent.Tools.Skills.Policies[k] = config.ToolPolicy(v)
		}
	}
	return nil
}
